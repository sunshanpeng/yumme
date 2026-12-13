package database_test

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/domains/database"
	"github.com/sunshanpeng/yumme/internal/infra/store/model"
	"github.com/sunshanpeng/yumme/internal/infra/testkit"
	"github.com/sunshanpeng/yumme/internal/lib/security"
	"gorm.io/gorm"
)

const (
	rootUserID   = "101"
	aliceUserID  = "102"
	bobUserID    = "103"
	carolUserID  = "104"
	workspaceID  = "201"
	execNodeID   = "301"
	testNodeUID  = "cluster-uid-1"
	testWorkerID = "worker-1"
)

// fixture seeds an instance admin, a workspace admin, a workspace member, a
// non-member, the workspace with slug demo, and a ready execution node. It
// returns the db handle and principals for each persona.
func fixture(t *testing.T) (*gorm.DB, *database.Service, authorization.Principal, authorization.Principal, authorization.Principal, authorization.Principal) {
	t.Helper()
	db := testkit.OpenDatabase(t)
	for _, user := range []model.User{
		{ID: rootUserID, Username: "root", PasswordHash: "hash", Status: model.UserActive, AuthVersion: 1, InstanceAdmin: true},
		{ID: aliceUserID, Username: "alice", PasswordHash: "hash", Status: model.UserActive, AuthVersion: 1},
		{ID: bobUserID, Username: "bob", PasswordHash: "hash", Status: model.UserActive, AuthVersion: 1},
		{ID: carolUserID, Username: "carol", PasswordHash: "hash", Status: model.UserActive, AuthVersion: 1},
	} {
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
	}
	workspace := model.Workspace{Name: "演示空间", Slug: "demo", Status: model.ResourceActive, Revision: 1}
	if err := db.Create(&workspace).Error; err != nil {
		t.Fatal(err)
	}
	// Force the deterministic workspace id used by the tests.
	if err := db.Model(&model.Workspace{}).Where("id = ?", workspace.ID).Update("id", workspaceID).Error; err != nil {
		t.Fatal(err)
	}
	for _, member := range []model.WorkspaceMember{
		{WorkspaceID: workspaceID, UserID: aliceUserID, Role: model.WorkspaceAdmin},
		{WorkspaceID: workspaceID, UserID: bobUserID, Role: "member"},
	} {
		if err := db.Create(&member).Error; err != nil {
			t.Fatal(err)
		}
	}
	access, err := authorization.NewAccess(db)
	if err != nil {
		t.Fatal(err)
	}
	box, err := security.NewSecretBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return db, database.NewService(db, access, box),
		authorization.Principal{UserID: rootUserID, AuthVersion: 1},
		authorization.Principal{UserID: aliceUserID, AuthVersion: 1},
		authorization.Principal{UserID: bobUserID, AuthVersion: 1},
		authorization.Principal{UserID: carolUserID, AuthVersion: 1}
}

// seedReadyNode inserts one runtime-ready linux/amd64 execution node with a
// fresh heartbeat, satisfying the execution_nodes CHECK constraints.
func seedReadyNode(t *testing.T, db *gorm.DB, lastSeen time.Time) {
	t.Helper()
	node := map[string]any{
		"id": execNodeID, "instance_id": "1", "name": "node-1", "worker_id": testWorkerID,
		"status": "ACTIVE", "cluster_node_uid": testNodeUID, "os": "linux", "arch": "amd64",
		"runtime_ready": true, "last_seen": lastSeen.UTC(),
	}
	if err := db.Table("execution_nodes").Create(node).Error; err != nil {
		t.Fatal(err)
	}
}

func nodeHeartbeat() time.Time { return time.Now().Add(-10 * time.Second) }

func TestCreateLifecycleDefaultsAndRBAC(t *testing.T) {
	db, service, root, alice, bob, carol := fixture(t)
	ctx := context.Background()

	// No ready node yet: creation must fail closed and write nothing.
	if _, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"}); !errors.Is(err, database.ErrNoReadyNode) {
		t.Fatalf("no node create = %v", err)
	}
	var count int64
	if err := db.Table("managed_databases").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("failed create must not insert rows: %d %v", count, err)
	}
	seedReadyNode(t, db, nodeHeartbeat())

	// RBAC: members are denied, non-members get NotFound, instance admin passes.
	if _, err := service.Create(ctx, bob, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"}); !errors.Is(err, authorization.ErrDenied) {
		t.Fatalf("member create = %v", err)
	}
	if _, err := service.Create(ctx, carol, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"}); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("non-member create = %v", err)
	}
	// Validation errors.
	for name, input := range map[string]database.CreateInput{
		"bad name":       {Name: "Main_1", Engine: "POSTGRES"},
		"bad engine":     {Name: "main", Engine: "ORACLE"},
		"bad storage":    {Name: "main", Engine: "POSTGRES", StorageSizeGib: 999},
		"bad cpu":        {Name: "main", Engine: "POSTGRES", CpuMillis: 50},
		"bad memory":     {Name: "main", Engine: "POSTGRES", MemoryMib: 100},
		"bad db name":    {Name: "main", Engine: "MYSQL", DatabaseName: "1app"},
		"redis with db":  {Name: "main", Engine: "REDIS", DatabaseName: "app"},
		"bad version":    {Name: "main", Engine: "POSTGRES", Version: "18 alpine"},
		"dangling dash":  {Name: "main-", Engine: "POSTGRES"},
		"double dash":    {Name: "ma--in", Engine: "POSTGRES"},
		"overlong name":  {Name: strings.Repeat("a", 31), Engine: "POSTGRES"},
		"upper db name2": {Name: "main", Engine: "MYSQL", DatabaseName: "app-name"},
	} {
		if _, err := service.Create(ctx, alice, workspaceID, input); !errors.Is(err, authorization.ErrInvalid) {
			t.Fatalf("%s: want ErrInvalid, got %v", name, err)
		}
	}

	created, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Engine != "POSTGRES" || created.Version != "18-alpine" || created.DesiredState != "RUNNING" || created.ObservedState != "PENDING" {
		t.Fatalf("created = %+v", created)
	}
	if created.StorageSize != 2 || created.CPUMillis != 250 || created.MemoryMib != 256 {
		t.Fatalf("defaults = %+v", created)
	}
	if created.Username != "yumme" || created.DatabaseName != "app" || created.ServicePort != 5432 {
		t.Fatalf("postgres defaults = %+v", created)
	}
	if created.ServiceHost != "db-main.prod-demo.svc.cluster.local" {
		t.Fatalf("service host = %s", created.ServiceHost)
	}
	if created.Generation != 1 || created.WorkspaceID != workspaceID {
		t.Fatalf("identity = %+v", created)
	}

	// The stored row carries an ENC(v1.…) password decryptable only with the
	// workspace+name identity, and freezes the placement columns.
	var row struct {
		EncryptedPassword string
		NodeID            *string
		WorkerID          string
		ClusterNodeUID    string
	}
	if err := db.Table("managed_databases").
		Select("encrypted_password, node_id, worker_id, cluster_node_uid").
		Where("id = ?", created.ID).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^ENC\(v1\.[A-Za-z0-9+/]+={0,2}\)$`).MatchString(row.EncryptedPassword) {
		t.Fatalf("encrypted password format = %s", row.EncryptedPassword)
	}
	if row.NodeID == nil || *row.NodeID != execNodeID || row.WorkerID != testWorkerID || row.ClusterNodeUID != testNodeUID {
		t.Fatalf("placement = %+v", row)
	}
	box, err := security.NewSecretBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := box.DecryptField(row.EncryptedPassword, "managed-database:"+workspaceID+":other"); err == nil {
		t.Fatal("AAD must bind ciphertext to workspace+name")
	}
	plain, err := box.DecryptField(row.EncryptedPassword, "managed-database:"+workspaceID+":main")
	if err != nil {
		t.Fatal(err)
	}
	password := string(plain)
	if len(password) != 24 || !regexp.MustCompile(`^[A-Za-z0-9]{24}$`).MatchString(password) {
		t.Fatalf("password = %q", password)
	}

	// Duplicate names are rejected with ErrConflict.
	if _, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "main", Engine: "REDIS"}); !errors.Is(err, authorization.ErrConflict) {
		t.Fatalf("duplicate name = %v", err)
	}

	// Audit fact recorded in the same transaction.
	var audits int64
	if err := db.Table("audit_events").Where("workspace_id = ? AND action = ?", workspaceID, "database.create").Count(&audits).Error; err != nil || audits != 1 {
		t.Fatalf("audit rows = %d %v", audits, err)
	}

	// Instance admin can create without membership; MySQL gets its 512 MiB floor.
	mysql, err := service.Create(ctx, root, workspaceID, database.CreateInput{Name: "billing", Engine: "MYSQL"})
	if err != nil {
		t.Fatal(err)
	}
	if mysql.Username != "yumme" || mysql.DatabaseName != "app" || mysql.ServicePort != 3306 || mysql.Version != "8.4" || mysql.MemoryMib != 512 {
		t.Fatalf("mysql defaults = %+v", mysql)
	}
	redis, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "cache", Engine: "REDIS"})
	if err != nil {
		t.Fatal(err)
	}
	if redis.Username != "" || redis.DatabaseName != "" || redis.ServicePort != 6379 || redis.Version != "8-alpine" || redis.MemoryMib != 256 {
		t.Fatalf("redis defaults = %+v", redis)
	}
}

func TestGetListRBACAndPagination(t *testing.T) {
	db, service, _, alice, bob, carol := fixture(t)
	ctx := context.Background()
	seedReadyNode(t, db, nodeHeartbeat())

	first, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "cache", Engine: "REDIS"})
	if err != nil {
		t.Fatal(err)
	}
	third, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "billing", Engine: "MYSQL"})
	if err != nil {
		t.Fatal(err)
	}

	// Members (any role) may read; non-members get NotFound.
	for _, principal := range []authorization.Principal{alice, bob} {
		got, err := service.Get(ctx, principal, workspaceID, first.ID)
		if err != nil || got.Name != "main" {
			t.Fatalf("member get = %+v %v", got, err)
		}
	}
	if _, err := service.Get(ctx, carol, workspaceID, first.ID); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("non-member get = %v", err)
	}
	if _, err := service.Get(ctx, alice, workspaceID, "999999"); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("missing get = %v", err)
	}
	if _, err := service.Get(ctx, alice, "999", first.ID); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("bad workspace get = %v", err)
	}

	// List is newest first with a working opaque cursor.
	items, cursor, err := service.List(ctx, bob, workspaceID, 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != third.ID || items[1].ID != second.ID {
		t.Fatalf("page one = %+v", items)
	}
	if cursor == "" {
		t.Fatal("cursor expected")
	}
	rest, next, err := service.List(ctx, bob, workspaceID, 2, cursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(rest) != 1 || rest[0].ID != first.ID || next != "" {
		t.Fatalf("page two = %+v cursor=%q", rest, next)
	}
	if _, _, err := service.List(ctx, bob, workspaceID, 0, "broken-cursor"); !errors.Is(err, authorization.ErrInvalid) {
		t.Fatalf("bad cursor = %v", err)
	}
	if _, _, err := service.List(ctx, bob, workspaceID, 500, ""); !errors.Is(err, authorization.ErrInvalid) {
		t.Fatalf("bad limit = %v", err)
	}
	if _, _, err := service.List(ctx, carol, workspaceID, 2, ""); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("non-member list = %v", err)
	}
}

var (
	hasLower = regexp.MustCompile(`[a-z]`)
	hasUpper = regexp.MustCompile(`[A-Z]`)
	hasDigit = regexp.MustCompile(`[0-9]`)
)

func TestRevealCredentialsURLsAndAudit(t *testing.T) {
	db, service, _, alice, bob, _ := fixture(t)
	ctx := context.Background()
	seedReadyNode(t, db, nodeHeartbeat())
	main, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"})
	if err != nil {
		t.Fatal(err)
	}
	cache, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "cache", Engine: "REDIS"})
	if err != nil {
		t.Fatal(err)
	}
	billing, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "billing", Engine: "MYSQL"})
	if err != nil {
		t.Fatal(err)
	}

	// Only workspace admins may reveal.
	if _, err := service.RevealCredentials(ctx, bob, workspaceID, main.ID); !errors.Is(err, authorization.ErrDenied) {
		t.Fatalf("member reveal = %v", err)
	}
	if _, err := service.RevealCredentials(ctx, alice, workspaceID, "999999"); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("missing reveal = %v", err)
	}

	credentials, err := service.RevealCredentials(ctx, alice, workspaceID, main.ID)
	if err != nil {
		t.Fatal(err)
	}
	if credentials.Username != "yumme" || credentials.DatabaseName != "app" || credentials.Port != 5432 ||
		credentials.Host != "db-main.prod-demo.svc.cluster.local" {
		t.Fatalf("credentials = %+v", credentials)
	}
	if len(credentials.Password) != 24 || !regexp.MustCompile(`^[A-Za-z0-9]{24}$`).MatchString(credentials.Password) {
		t.Fatalf("password = %q", credentials.Password)
	}
	// The generator guarantees at least one character of each class.
	if !hasLower.MatchString(credentials.Password) || !hasUpper.MatchString(credentials.Password) || !hasDigit.MatchString(credentials.Password) {
		t.Fatalf("password misses character classes: %q", credentials.Password)
	}
	want := "postgres://yumme:" + credentials.Password + "@db-main.prod-demo.svc.cluster.local:5432/app?sslmode=disable"
	if credentials.ConnectionURL != want {
		t.Fatalf("postgres url = %s", credentials.ConnectionURL)
	}

	redisCredentials, err := service.RevealCredentials(ctx, alice, workspaceID, cache.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := "redis://:" + redisCredentials.Password + "@db-cache.prod-demo.svc.cluster.local:6379/0"; redisCredentials.ConnectionURL != want {
		t.Fatalf("redis url = %s", redisCredentials.ConnectionURL)
	}

	mysqlCredentials, err := service.RevealCredentials(ctx, alice, workspaceID, billing.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := "mysql://yumme:" + mysqlCredentials.Password + "@tcp(db-billing.prod-demo.svc.cluster.local:3306)/app"; mysqlCredentials.ConnectionURL != want {
		t.Fatalf("mysql url = %s", mysqlCredentials.ConnectionURL)
	}

	// Each reveal is audited; audit rows never carry the plaintext.
	var auditBodies int64
	if err := db.Table("audit_events").Where("workspace_id = ? AND action = ?", workspaceID, "database.reveal_credentials").Count(&auditBodies).Error; err != nil || auditBodies != 3 {
		t.Fatalf("reveal audits = %d %v", auditBodies, err)
	}
	var leaked int64
	if err := db.Table("audit_events").Where("action = ? AND object_id::text LIKE ?", "database.reveal_credentials", "%"+credentials.Password+"%").Count(&leaked).Error; err != nil || leaked != 0 {
		t.Fatalf("plaintext leak checks = %d %v", leaked, err)
	}
}

func TestChangeStateTransitionsAndGuards(t *testing.T) {
	db, service, _, alice, bob, _ := fixture(t)
	ctx := context.Background()
	seedReadyNode(t, db, nodeHeartbeat())
	created, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := service.ChangeState(ctx, bob, workspaceID, created.ID, "STOP"); !errors.Is(err, authorization.ErrDenied) {
		t.Fatalf("member stop = %v", err)
	}
	if _, err := service.ChangeState(ctx, alice, workspaceID, created.ID, "PAUSE"); !errors.Is(err, authorization.ErrInvalid) {
		t.Fatalf("invalid action = %v", err)
	}

	// STOP flips desired only; the observed state keeps reporting reality.
	stopped, err := service.ChangeState(ctx, alice, workspaceID, created.ID, "STOP")
	if err != nil {
		t.Fatal(err)
	}
	if stopped.DesiredState != "STOPPED" || stopped.ObservedState != "PENDING" || stopped.Generation != 2 {
		t.Fatalf("stop = %+v", stopped)
	}
	// START and RESTART drive the row back toward RUNNING via PROVISIONING.
	started, err := service.ChangeState(ctx, alice, workspaceID, created.ID, "START")
	if err != nil {
		t.Fatal(err)
	}
	if started.DesiredState != "RUNNING" || started.ObservedState != "PROVISIONING" || started.Generation != 3 {
		t.Fatalf("start = %+v", started)
	}
	restarted, err := service.ChangeState(ctx, alice, workspaceID, created.ID, "RESTART")
	if err != nil {
		t.Fatal(err)
	}
	if restarted.DesiredState != "RUNNING" || restarted.ObservedState != "PROVISIONING" || restarted.Generation != 4 {
		t.Fatalf("restart = %+v", restarted)
	}
	var audits int64
	if err := db.Table("audit_events").Where("workspace_id = ? AND action IN ('database.stop','database.start','database.restart')", workspaceID).Count(&audits).Error; err != nil || audits != 3 {
		t.Fatalf("state audits = %d %v", audits, err)
	}

	// Once DELETING, no further state changes are accepted.
	if _, err := service.Delete(ctx, alice, workspaceID, created.ID, false, "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ChangeState(ctx, alice, workspaceID, created.ID, "START"); !errors.Is(err, authorization.ErrConflict) {
		t.Fatalf("change while deleting = %v", err)
	}
}

func TestDeleteRequiresConfirmNameAndAudits(t *testing.T) {
	db, service, _, alice, bob, _ := fixture(t)
	ctx := context.Background()
	seedReadyNode(t, db, nodeHeartbeat())
	created, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := service.Delete(ctx, bob, workspaceID, created.ID, false, "main"); !errors.Is(err, authorization.ErrDenied) {
		t.Fatalf("member delete = %v", err)
	}
	if _, err := service.Delete(ctx, alice, workspaceID, created.ID, true, "wrong"); !errors.Is(err, authorization.ErrInvalid) {
		t.Fatalf("wrong confirm name = %v", err)
	}
	deleted, err := service.Delete(ctx, alice, workspaceID, created.ID, true, "main")
	if err != nil {
		t.Fatal(err)
	}
	if deleted.DesiredState != "DELETING" || deleted.ObservedState != "DELETING" || deleted.Generation != 2 {
		t.Fatalf("delete = %+v", deleted)
	}
	var row struct {
		DeleteVolume bool
	}
	if err := db.Table("managed_databases").Select("delete_volume").Where("id = ?", created.ID).Take(&row).Error; err != nil || !row.DeleteVolume {
		t.Fatalf("delete_volume flag = %+v %v", row, err)
	}
	var audits int64
	if err := db.Table("audit_events").Where("workspace_id = ? AND action = ?", workspaceID, "database.delete").Count(&audits).Error; err != nil || audits != 1 {
		t.Fatalf("delete audits = %d %v", audits, err)
	}
}

func TestPendingCommandsDeriveActions(t *testing.T) {
	db, service, _, alice, _, _ := fixture(t)
	ctx := context.Background()
	seedReadyNode(t, db, nodeHeartbeat())

	if _, err := service.PendingCommands(ctx, "0", 10); !errors.Is(err, authorization.ErrInvalid) {
		t.Fatalf("invalid node id = %v", err)
	}
	created, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"})
	if err != nil {
		t.Fatal(err)
	}

	// Fresh create: APPLY carries the decrypted password and placement data.
	commands, err := service.PendingCommands(ctx, execNodeID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(commands) != 1 {
		t.Fatalf("commands = %+v", commands)
	}
	apply := commands[0]
	if apply.Action != "APPLY" || apply.Generation != 1 || apply.RestartMarker != "g1" {
		t.Fatalf("apply = %+v", apply)
	}
	if apply.SpaceSlug != "demo" || apply.Name != "main" || apply.Engine != "POSTGRES" || apply.Version != "18-alpine" {
		t.Fatalf("apply identity = %+v", apply)
	}
	if apply.Username != "yumme" || apply.DatabaseName != "app" || apply.StorageSizeGib != 2 || apply.CpuMillis != 250 || apply.MemoryMib != 256 {
		t.Fatalf("apply spec = %+v", apply)
	}
	if apply.ClusterNodeUID != testNodeUID || apply.WorkspaceID != workspaceID || apply.DatabaseID != created.ID {
		t.Fatalf("apply placement = %+v", apply)
	}
	credentials, err := service.RevealCredentials(ctx, alice, workspaceID, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(apply.Password) != credentials.Password {
		t.Fatalf("command password mismatch: %q vs %q", apply.Password, credentials.Password)
	}

	// Converged rows are not re-emitted.
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 1,
		State: "RUNNING", ServiceHost: created.ServiceHost, ServicePort: 5432,
	}); err != nil {
		t.Fatal(err)
	}
	if commands, err = service.PendingCommands(ctx, execNodeID, 10); err != nil || len(commands) != 0 {
		t.Fatalf("converged commands = %+v %v", commands, err)
	}

	// STOP desired: STOP command without credential material.
	if _, err := service.ChangeState(ctx, alice, workspaceID, created.ID, "STOP"); err != nil {
		t.Fatal(err)
	}
	commands, err = service.PendingCommands(ctx, execNodeID, 10)
	if err != nil || len(commands) != 1 {
		t.Fatalf("stop commands = %+v %v", commands, err)
	}
	if commands[0].Action != "STOP" || commands[0].Password != nil || commands[0].RestartMarker != "" || commands[0].Generation != 2 {
		t.Fatalf("stop command = %+v", commands[0])
	}
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 2, State: "STOPPED",
	}); err != nil {
		t.Fatal(err)
	}

	// START after observation re-converges; the marker rolls the pod once.
	if _, err := service.ChangeState(ctx, alice, workspaceID, created.ID, "START"); err != nil {
		t.Fatal(err)
	}
	commands, err = service.PendingCommands(ctx, execNodeID, 10)
	if err != nil || len(commands) != 1 {
		t.Fatalf("start commands = %+v %v", commands, err)
	}
	if commands[0].Generation != 3 || commands[0].RestartMarker != "g3" || commands[0].Password == nil {
		t.Fatalf("start command = %+v", commands[0])
	}
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 3, State: "RUNNING",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ChangeState(ctx, alice, workspaceID, created.ID, "RESTART"); err != nil {
		t.Fatal(err)
	}
	commands, err = service.PendingCommands(ctx, execNodeID, 10)
	if err != nil || len(commands) != 1 || commands[0].Action != "RESTART" || commands[0].RestartMarker != "g4" {
		t.Fatalf("restart commands = %+v %v", commands, err)
	}

	// DELETE desired: delete_volume flag travels, no password.
	if _, err := service.Delete(ctx, alice, workspaceID, created.ID, true, "main"); err != nil {
		t.Fatal(err)
	}
	commands, err = service.PendingCommands(ctx, execNodeID, 10)
	if err != nil || len(commands) != 1 {
		t.Fatalf("delete commands = %+v %v", commands, err)
	}
	if commands[0].Action != "DELETE" || !commands[0].DeleteVolume || commands[0].Password != nil || commands[0].Generation != 5 {
		t.Fatalf("delete command = %+v", commands[0])
	}

	// Another node gets nothing for this database.
	if commands, err = service.PendingCommands(ctx, "999", 10); err != nil || len(commands) != 0 {
		t.Fatalf("foreign node commands = %+v %v", commands, err)
	}
	// Limit bounds the page.
	if _, err := service.PendingCommands(ctx, execNodeID, 500); !errors.Is(err, authorization.ErrInvalid) {
		t.Fatalf("bad limit = %v", err)
	}
}

func TestPendingCommandsIncludeUnassignedRows(t *testing.T) {
	db, service, _, alice, _, _ := fixture(t)
	ctx := context.Background()
	seedReadyNode(t, db, nodeHeartbeat())
	created, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"})
	if err != nil {
		t.Fatal(err)
	}
	// An unassigned row (node_id IS NULL) is served to any requesting node.
	if err := db.Table("managed_databases").Where("id = ?", created.ID).Update("node_id", nil).Error; err != nil {
		t.Fatal(err)
	}
	commands, err := service.PendingCommands(ctx, execNodeID, 10)
	if err != nil || len(commands) != 1 {
		t.Fatalf("unassigned commands = %+v %v", commands, err)
	}
}

func TestApplyObservationLifecycle(t *testing.T) {
	db, service, _, alice, _, _ := fixture(t)
	ctx := context.Background()
	seedReadyNode(t, db, nodeHeartbeat())
	created, err := service.Create(ctx, alice, workspaceID, database.CreateInput{Name: "main", Engine: "POSTGRES"})
	if err != nil {
		t.Fatal(err)
	}

	// Unknown states are rejected fail-closed.
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 1, State: "WAT",
	}); !errors.Is(err, authorization.ErrInvalid) {
		t.Fatalf("bad state = %v", err)
	}
	// Malformed identities are rejected.
	if err := service.ApplyObservation(ctx, "0", database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 1, State: "RUNNING",
	}); !errors.Is(err, authorization.ErrInvalid) {
		t.Fatalf("bad node = %v", err)
	}
	// Reporting from a different node cannot touch the row.
	if err := service.ApplyObservation(ctx, "999", database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 1, State: "RUNNING",
	}); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("foreign node observation = %v", err)
	}

	// A converged observation persists state, endpoint and timestamp.
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 1,
		State: "RUNNING", ServiceHost: "db-main.prod-demo.svc.cluster.local", ServicePort: 5432,
	}); err != nil {
		t.Fatal(err)
	}
	var row struct {
		ObservedState  string
		LastError      string
		LastObservedAt *time.Time
	}
	if err := db.Table("managed_databases").
		Select("observed_state, last_error, last_observed_at").
		Where("id = ?", created.ID).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.ObservedState != "RUNNING" || row.LastError != "" || row.LastObservedAt == nil {
		t.Fatalf("row = %+v", row)
	}

	// Stale observations (generation older than the row) are ignored without error.
	if err := db.Table("managed_databases").Where("id = ?", created.ID).Update("generation", 7).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 1, State: "FAILED", ErrorCode: "late",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("managed_databases").Select("observed_state, last_error").
		Where("id = ?", created.ID).Take(&row).Error; err != nil || row.ObservedState != "RUNNING" || row.LastError != "" {
		t.Fatalf("stale observation applied: %+v %v", row, err)
	}

	// A current FAILED observation records the bounded error text.
	longError := strings.Repeat("字", 2000)
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 7, State: "FAILED", ErrorCode: longError,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("managed_databases").Select("observed_state, last_error").
		Where("id = ?", created.ID).Take(&row).Error; err != nil || row.ObservedState != "FAILED" {
		t.Fatalf("failed observation = %+v %v", row, err)
	}
	runes := []rune(row.LastError)
	if len(runes) != 1024 {
		t.Fatalf("last_error length = %d", len(runes))
	}

	// Deleted=true while still desired RUNNING must not remove the row.
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 1, Deleted: true,
	}); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Table("managed_databases").Where("id = ?", created.ID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("row must survive premature deleted report: %d %v", count, err)
	}

	// Interim observations during deletion are ignored; the Deleted report at
	// the delete generation (7 pre-delete → 8) removes the row.
	if _, err := service.Delete(ctx, alice, workspaceID, created.ID, true, "main"); err != nil {
		t.Fatal(err)
	}
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 2, State: "RUNNING",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("managed_databases").Where("id = ?", created.ID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("interim observation resurrected row: %d %v", count, err)
	}
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: created.ID, Generation: 8, Deleted: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("managed_databases").Where("id = ?", created.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("deleted report must remove row: %d %v", count, err)
	}

	// Observations for unknown databases are NotFound.
	if err := service.ApplyObservation(ctx, execNodeID, database.Observation{
		WorkspaceID: workspaceID, DatabaseID: "424242", Generation: 1, State: "RUNNING",
	}); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("unknown observation = %v", err)
	}
}
