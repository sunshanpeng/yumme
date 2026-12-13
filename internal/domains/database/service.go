package database

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sunshanpeng/yumme/internal/domains/audit"
	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/infra/store"
	"github.com/sunshanpeng/yumme/internal/infra/store/model"
	"github.com/sunshanpeng/yumme/internal/lib/naming"
	"github.com/sunshanpeng/yumme/internal/lib/security"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrNoReadyNode reports that no execution node currently satisfies the
// runtime readiness criteria, so a new database has nowhere to be placed.
var ErrNoReadyNode = errors.New("当前没有可承载托管数据库的就绪节点")

// databaseNamePattern is the identifier rule for Postgres/MySQL database
// names (unquoted identifier, max 63 characters per PostgreSQL limits).
var databaseNamePattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,62}$`)

// versionPattern constrains the image tag charset: tags end up inside the
// container image reference, so whitespace and shell metacharacters are
// rejected outright.
var versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// nodeFreshWindow mirrors the deployment placement rule: a node counts as
// placed-on-able while its heartbeat is recent and not far in the future.
const (
	nodeFreshWindow     = 90 * time.Second
	nodeFutureSlack     = 30 * time.Second
	passwordAlphabet    = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	defaultPageLimit    = 20
	maxObservedErrRunes = 1024
)

// Service manages workspace-scoped managed databases. Mutations run through
// authorization.Access so role revocation is serialized against business
// writes; the SecretBox encrypts database credentials at rest.
type Service struct {
	DB     *gorm.DB
	Access *authorization.Access
	Box    *security.SecretBox
}

// NewService wires the database domain. box must be the same instance-wide
// master secret box used by the rest of the control plane.
func NewService(db *gorm.DB, access *authorization.Access, box *security.SecretBox) *Service {
	return &Service{DB: db, Access: access, Box: box}
}

// generatePassword returns a cryptographically random alphanumeric password.
// Rejection sampling keeps the alphabet uniform; one lower-case, one
// upper-case and one digit are forced to satisfy engine password policies,
// then the characters are shuffled so the forced positions are not predictable.
func generatePassword() (string, error) {
	charset := passwordAlphabet
	out := make([]byte, passwordLength)
	for i := range out {
		value, err := randomIndex(len(charset))
		if err != nil {
			return "", err
		}
		out[i] = charset[value]
	}
	classes := []byte{'a', 'A', '0'}
	for i, class := range classes {
		low, high := byte(0), byte(0)
		switch i {
		case 0:
			low, high = 'a', 'z'
		case 1:
			low, high = 'A', 'Z'
		default:
			low, high = '0', '9'
		}
		satisfied := false
		for _, c := range out {
			if c >= low && c <= high {
				satisfied = true
				break
			}
		}
		if !satisfied {
			position, err := randomIndex(len(out))
			if err != nil {
				return "", err
			}
			out[position] = class
		}
	}
	for i := len(out) - 1; i > 0; i-- {
		swap, err := randomIndex(i + 1)
		if err != nil {
			return "", err
		}
		out[i], out[swap] = out[swap], out[i]
	}
	return string(out), nil
}

// randomIndex draws a uniform index in [0, bound) using rejection sampling on
// the OS random source. The acceptance limit is computed as int to avoid the
// byte overflow at power-of-two bounds (256 % bound == 0 would wrap to 0 and
// reject forever). Failures are propagated, never degraded to time seeds.
func randomIndex(bound int) (int, error) {
	limit := 256 - (256 % bound)
	for {
		var value [1]byte
		if _, err := rand.Read(value[:]); err != nil {
			return 0, fmt.Errorf("生成随机数失败: %w", err)
		}
		if int(value[0]) < limit {
			return int(value[0]) % bound, nil
		}
	}
}

// validateInput normalizes and validates a create payload, applying engine
// defaults for unspecified fields.
func validateInput(input CreateInput) (CreateInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Engine = strings.ToUpper(strings.TrimSpace(input.Engine))
	input.Version = strings.TrimSpace(input.Version)
	input.DatabaseName = strings.TrimSpace(input.DatabaseName)
	if !naming.ValidName(input.Name) {
		return input, fmt.Errorf("%w: 数据库名为小写字母开头、最长30位的小写字母数字中划线（无连续--、不以-结尾）", authorization.ErrInvalid)
	}
	spec, ok := engineSpec(input.Engine)
	if !ok {
		return input, fmt.Errorf("%w: 引擎只支持 POSTGRES、REDIS、MYSQL", authorization.ErrInvalid)
	}
	if input.Version != "" && !versionPattern.MatchString(input.Version) {
		return input, fmt.Errorf("%w: 版本标签只允许字母数字与 ._-", authorization.ErrInvalid)
	}
	if input.Version == "" {
		input.Version = spec.DefaultVersion
	}
	switch {
	case input.StorageSizeGib == 0:
		input.StorageSizeGib = 2
	case input.StorageSizeGib < storageMinGib || input.StorageSizeGib > storageMaxGib:
		return input, fmt.Errorf("%w: 存储容量须在 %d～%d GiB 之间", authorization.ErrInvalid, storageMinGib, storageMaxGib)
	}
	switch {
	case input.CpuMillis == 0:
		input.CpuMillis = 250
	case input.CpuMillis < cpuMinMillis || input.CpuMillis > cpuMaxMillis:
		return input, fmt.Errorf("%w: CPU 须在 %d～%d m 之间", authorization.ErrInvalid, cpuMinMillis, cpuMaxMillis)
	}
	switch {
	case input.MemoryMib == 0:
		input.MemoryMib = spec.DefaultMemoryMib
	case input.MemoryMib < memMinMib || input.MemoryMib > memMaxMib:
		return input, fmt.Errorf("%w: 内存须在 %d～%d MiB 之间", authorization.ErrInvalid, memMinMib, memMaxMib)
	}
	if input.Engine == EngineRedis {
		// Redis has no SQL database or user concept; a non-empty value would
		// be silently ignored by the provisioner, so it is rejected instead.
		if input.DatabaseName != "" {
			return input, fmt.Errorf("%w: Redis 不使用数据库名", authorization.ErrInvalid)
		}
		return input, nil
	}
	if input.DatabaseName == "" {
		input.DatabaseName = spec.DatabaseName
	}
	if !databaseNamePattern.MatchString(input.DatabaseName) {
		return input, fmt.Errorf("%w: 数据库名须为字母或下划线开头、仅含字母数字下划线、最长63位", authorization.ErrInvalid)
	}
	return input, nil
}

// conflict maps unique-key violations (duplicate database name per workspace)
// to the shared conflict error.
func conflict(err error) error {
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) && pgError.Code == "23505" {
		return fmt.Errorf("%w: 数据库已存在", authorization.ErrConflict)
	}
	return err
}

// nodeReady mirrors the runtime placement rule for databases: the node must
// be ACTIVE, runtime-ready, native linux/amd64 with a frozen cluster identity
// and a fresh heartbeat.
func nodeReady(status string, clusterNodeUID, os, arch string, runtimeReady bool, lastSeen *time.Time) bool {
	if status != "ACTIVE" || !runtimeReady || os != "linux" || arch != "amd64" || clusterNodeUID == "" {
		return false
	}
	if lastSeen == nil {
		return false
	}
	now := time.Now()
	return now.Sub(*lastSeen) <= nodeFreshWindow && !lastSeen.After(now.Add(nodeFutureSlack))
}

// pickNode returns the first ready execution node (lowest id wins for
// deterministic placement) so the database row freezes node_id / worker_id /
// cluster_node_uid at creation time.
func pickNode(tx *gorm.DB) (nodeRow, error) {
	var rows []nodeRow
	err := tx.Model(&nodeRow{}).
		Where("status = ? AND runtime_ready = ? AND os = ? AND arch = ? AND cluster_node_uid <> ''", "ACTIVE", true, "linux", "amd64").
		Order("id ASC").Limit(16).Find(&rows).Error
	if err != nil {
		return nodeRow{}, err
	}
	for _, row := range rows {
		if nodeReady(row.Status, row.ClusterNodeUID, row.OS, row.Arch, row.RuntimeReady, row.LastSeen) {
			return row, nil
		}
	}
	return nodeRow{}, ErrNoReadyNode
}

// nodeRow is the execution_nodes projection used for placement decisions.
type nodeRow struct {
	ID             string     `gorm:"column:id;primaryKey;autoIncrement"`
	WorkerID       string     `gorm:"column:worker_id"`
	Status         string     `gorm:"column:status"`
	ClusterNodeUID string     `gorm:"column:cluster_node_uid"`
	OS             string     `gorm:"column:os"`
	Arch           string     `gorm:"column:arch"`
	RuntimeReady   bool       `gorm:"column:runtime_ready"`
	LastSeen       *time.Time `gorm:"column:last_seen"`
}

func (nodeRow) TableName() string { return "execution_nodes" }

// Create provisions a new managed database. Workspace admins (or the instance
// admin) pick name, engine and sizing; credentials are generated and encrypted
// inside the same transaction that records the audit fact.
func (s *Service) Create(ctx context.Context, p authorization.Principal, workspaceID string, input CreateInput) (Database, error) {
	input, err := validateInput(input)
	if err != nil {
		return Database{}, err
	}
	var result Database
	err = s.Access.Do(ctx, p, true, func(tx *gorm.DB, current authorization.Principal) error {
		if err := s.Access.RequireWorkspaceAdmin(tx, current, workspaceID); err != nil {
			return err
		}
		var workspace model.Workspace
		if err := tx.Select("id", "slug").First(&workspace, "id = ?", workspaceID).Error; err != nil {
			return err
		}
		node, err := pickNode(tx)
		if err != nil {
			return err
		}
		password, err := generatePassword()
		if err != nil {
			return err
		}
		encrypted, err := s.Box.EncryptField([]byte(password), passwordIdentity(workspaceID, input.Name))
		if err != nil {
			return err
		}
		spec := engineSpecs[input.Engine]
		nodeID := node.ID
		row := databaseRecord{
			WorkspaceID:    workspaceID,
			Name:           input.Name,
			Engine:         input.Engine,
			Version:        input.Version,
			DesiredState:   StateRunning,
			ObservedState:  ObservedPending,
			StorageSizeGib: input.StorageSizeGib,
			CpuMillis:      input.CpuMillis,
			MemoryMib:      input.MemoryMib,
			Username:       spec.Username,
			DatabaseName:   input.DatabaseName,
			// service_host is the in-cluster DNS name derived from the shared
			// naming convention: db-<name>.prod-<space_slug>.svc.cluster.local.
			ServiceHost:       fmt.Sprintf("db-%s.prod-%s.svc.cluster.local", input.Name, workspace.Slug),
			ServicePort:       spec.Port,
			NodeID:            &nodeID,
			WorkerID:          node.WorkerID,
			ClusterNodeUID:    node.ClusterNodeUID,
			Generation:        1,
			EncryptedPassword: encrypted,
		}
		if err := tx.Create(&row).Error; err != nil {
			return conflict(err)
		}
		if err := audit.Record(tx, current.UserID, auditCreate, "managed_database", row.ID, &workspaceID, nil); err != nil {
			return err
		}
		result = view(row)
		return nil
	})
	if err != nil {
		return Database{}, err
	}
	return result, nil
}

// loadRow fetches one database scoped to its workspace inside an authorized
// transaction, optionally locking the row for an immediate state update.
func loadRow(tx *gorm.DB, workspaceID, databaseID string, lock bool) (databaseRecord, error) {
	var row databaseRecord
	query := tx
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err := query.First(&row, "id = ? AND workspace_id = ?", databaseID, workspaceID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return databaseRecord{}, authorization.ErrNotFound
	}
	if err != nil {
		return databaseRecord{}, err
	}
	return row, nil
}

// requireWorkspaceMember passes for every workspace role (admin and members);
// instance admins pass through WorkspaceRole as well.
func (s *Service) requireWorkspaceMember(tx *gorm.DB, p authorization.Principal, workspaceID string) error {
	_, err := s.Access.WorkspaceRole(tx, p, workspaceID)
	return err
}

// Get returns the credential-free view of one database. Every workspace role
// may read it; the password never leaves the row.
func (s *Service) Get(ctx context.Context, p authorization.Principal, workspaceID, databaseID string) (Database, error) {
	if !store.ValidID(workspaceID) || !store.ValidID(databaseID) {
		return Database{}, authorization.ErrNotFound
	}
	var result Database
	err := s.Access.Do(ctx, p, false, func(tx *gorm.DB, _ authorization.Principal) error {
		if err := s.requireWorkspaceMember(tx, p, workspaceID); err != nil {
			return err
		}
		row, err := loadRow(tx, workspaceID, databaseID, false)
		if err != nil {
			return err
		}
		result = view(row)
		return nil
	})
	if err != nil {
		return Database{}, err
	}
	return result, nil
}

// listRow is one page item plus the workspace slug kept for future joins;
// pagination follows (created_at DESC, id DESC) to use the table index.
type listRow = databaseRecord

// List returns the workspace's databases, newest first, with an opaque
// next-page cursor. Membership (any role) is required.
func (s *Service) List(ctx context.Context, p authorization.Principal, workspaceID string, limit int, cursor string) ([]Database, string, error) {
	if !store.ValidID(workspaceID) {
		return nil, "", authorization.ErrNotFound
	}
	scope := "managed-databases:" + workspaceID
	limit, after, err := store.ParsePage(limit, cursor, scope)
	if err != nil {
		return nil, "", authorization.ErrInvalid
	}
	var rows []databaseRecord
	err = s.Access.Do(ctx, p, false, func(tx *gorm.DB, _ authorization.Principal) error {
		if err := s.requireWorkspaceMember(tx, p, workspaceID); err != nil {
			return err
		}
		query := tx.Model(&databaseRecord{}).Where("workspace_id = ?", workspaceID)
		if after != "" {
			createdAt, id, err := decodeCursor(after)
			if err != nil {
				return err
			}
			// Keyset condition for (created_at DESC, id DESC): next-page rows
			// sort strictly after the last returned tuple in descending order.
			query = query.Where("(created_at, id) < (?, ?)", createdAt, id)
		}
		return query.Order("created_at DESC, id DESC").Limit(limit + 1).Find(&rows).Error
	})
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = store.NextCursor(scope, encodeCursor(rows[len(rows)-1]))
	}
	result := make([]Database, 0, len(rows))
	for _, row := range rows {
		result = append(result, view(row))
	}
	return result, next, nil
}

// encodeCursor renders the composite pagination cursor value.
func encodeCursor(row databaseRecord) string {
	return fmt.Sprintf("%d|%d", row.CreatedAt.UnixNano(), parseID(row.ID))
}

// decodeCursor parses a composite cursor value; anything malformed is a
// client error surfaced as authorization.ErrInvalid.
func decodeCursor(value string) (time.Time, int64, error) {
	stamp, id, found := strings.Cut(value, "|")
	if !found {
		return time.Time{}, 0, authorization.ErrInvalid
	}
	nanos, err := parseInt64(stamp)
	if err != nil {
		return time.Time{}, 0, authorization.ErrInvalid
	}
	rowID, err := parseInt64(id)
	if err != nil || rowID < 1 {
		return time.Time{}, 0, authorization.ErrInvalid
	}
	return time.Unix(0, nanos).UTC(), rowID, nil
}

func parseID(value string) int64 {
	parsed, _ := parseInt64(value)
	return parsed
}

func parseInt64(value string) (int64, error) {
	var parsed int64
	_, err := fmt.Sscanf(value, "%d", &parsed)
	return parsed, err
}

// RevealCredentials decrypts and returns the connection credentials. This is
// the only read that exposes the password; it requires workspace admin and is
// always audited (without plaintext material).
func (s *Service) RevealCredentials(ctx context.Context, p authorization.Principal, workspaceID, databaseID string) (Credentials, error) {
	if !store.ValidID(workspaceID) || !store.ValidID(databaseID) {
		return Credentials{}, authorization.ErrNotFound
	}
	var result Credentials
	err := s.Access.Do(ctx, p, false, func(tx *gorm.DB, current authorization.Principal) error {
		if err := s.Access.RequireWorkspaceAdmin(tx, current, workspaceID); err != nil {
			return err
		}
		row, err := loadRow(tx, workspaceID, databaseID, false)
		if err != nil {
			return err
		}
		password, err := s.Box.DecryptField(row.EncryptedPassword, passwordIdentity(workspaceID, row.Name))
		if err != nil {
			return err
		}
		if err := audit.Record(tx, current.UserID, auditRevealCredential, "managed_database", row.ID, &workspaceID, nil); err != nil {
			return err
		}
		result = Credentials{
			Username:      row.Username,
			Password:      string(password),
			DatabaseName:  row.DatabaseName,
			Host:          row.ServiceHost,
			Port:          row.ServicePort,
			ConnectionURL: connectionURL(row.Engine, row.Username, string(password), row.ServiceHost, row.ServicePort, row.DatabaseName),
		}
		return nil
	})
	if err != nil {
		return Credentials{}, err
	}
	return result, nil
}

// connectionURL formats the engine-specific connection string. The generated
// password is alphanumeric, so no percent-encoding is required.
func connectionURL(engine, username, password, host string, port int32, databaseName string) string {
	switch engine {
	case EnginePostgres:
		return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", username, password, host, port, databaseName)
	case EngineRedis:
		// Redis authenticates with the default user only; the username slot
		// stays empty by convention (redis://:<password>@host:port/0).
		return fmt.Sprintf("redis://:%s@%s:%d/0", password, host, port)
	case EngineMySQL:
		return fmt.Sprintf("mysql://%s:%s@tcp(%s:%d)/%s", username, password, host, port, databaseName)
	}
	return ""
}

// ChangeState records a START / STOP / RESTART request by bumping the
// generation and moving the desired state; the worker converges the stack.
func (s *Service) ChangeState(ctx context.Context, p authorization.Principal, workspaceID, databaseID, action string) (Database, error) {
	if !store.ValidID(workspaceID) || !store.ValidID(databaseID) {
		return Database{}, authorization.ErrNotFound
	}
	var auditAction string
	switch action {
	case ActionStart:
		auditAction = auditStart
	case ActionStop:
		auditAction = auditStop
	case ActionRestart:
		auditAction = auditRestart
	default:
		return Database{}, fmt.Errorf("%w: 动作只支持 START、STOP、RESTART", authorization.ErrInvalid)
	}
	var result Database
	err := s.Access.Do(ctx, p, true, func(tx *gorm.DB, current authorization.Principal) error {
		if err := s.Access.RequireWorkspaceAdmin(tx, current, workspaceID); err != nil {
			return err
		}
		row, err := loadRow(tx, workspaceID, databaseID, true)
		if err != nil {
			return err
		}
		if row.DesiredState == StateDeleting {
			return fmt.Errorf("%w: 数据库正在删除", authorization.ErrConflict)
		}
		updates := map[string]any{"generation": gorm.Expr("generation + 1")}
		if action == ActionStop {
			// Stop only flips the desired state; the observed state keeps
			// reporting its current value until the worker confirms STOPPED.
			updates["desired_state"] = StateStopped
		} else {
			// Start/restart drive the stack toward RUNNING; PROVISIONING marks
			// the row as converging so PendingCommands keeps emitting commands.
			updates["desired_state"] = StateRunning
			updates["observed_state"] = ObservedProvisioning
		}
		if err := tx.Model(&databaseRecord{}).Where("id = ? AND workspace_id = ?", row.ID, workspaceID).Updates(updates).Error; err != nil {
			return err
		}
		if err := audit.Record(tx, current.UserID, auditAction, "managed_database", row.ID, &workspaceID, nil); err != nil {
			return err
		}
		updated, err := loadRow(tx, workspaceID, databaseID, false)
		if err != nil {
			return err
		}
		result = view(updated)
		return nil
	})
	if err != nil {
		return Database{}, err
	}
	return result, nil
}

// Delete marks the database for deletion. The caller must confirm the exact
// database name; delete_volume decides whether the worker also removes the
// data volume. The row itself is removed by ApplyObservation once the worker
// reports the stack deleted.
func (s *Service) Delete(ctx context.Context, p authorization.Principal, workspaceID, databaseID string, deleteVolume bool, confirmName string) (Database, error) {
	if !store.ValidID(workspaceID) || !store.ValidID(databaseID) {
		return Database{}, authorization.ErrNotFound
	}
	var result Database
	err := s.Access.Do(ctx, p, true, func(tx *gorm.DB, current authorization.Principal) error {
		if err := s.Access.RequireWorkspaceAdmin(tx, current, workspaceID); err != nil {
			return err
		}
		row, err := loadRow(tx, workspaceID, databaseID, true)
		if err != nil {
			return err
		}
		if confirmName != row.Name {
			return fmt.Errorf("%w: 确认名称与数据库不匹配", authorization.ErrInvalid)
		}
		updates := map[string]any{
			"desired_state":  StateDeleting,
			"observed_state": ObservedDeleting,
			"delete_volume":  deleteVolume,
			"generation":     gorm.Expr("generation + 1"),
		}
		if err := tx.Model(&databaseRecord{}).Where("id = ? AND workspace_id = ?", row.ID, workspaceID).Updates(updates).Error; err != nil {
			return err
		}
		if err := audit.Record(tx, current.UserID, auditDelete, "managed_database", row.ID, &workspaceID, nil); err != nil {
			return err
		}
		updated, err := loadRow(tx, workspaceID, databaseID, false)
		if err != nil {
			return err
		}
		result = view(updated)
		return nil
	})
	if err != nil {
		return Database{}, err
	}
	return result, nil
}
