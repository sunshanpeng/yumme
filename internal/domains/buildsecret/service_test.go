package buildsecret

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/infra/store/model"
	"github.com/sunshanpeng/yumme/internal/infra/testkit"
	"github.com/sunshanpeng/yumme/internal/lib/security"
	"gorm.io/gorm"
)

type environment struct {
	db                                  *gorm.DB
	service                             *Service
	root, maintainer, developer, viewer authorization.Principal
}

func setup(t *testing.T) environment {
	t.Helper()
	db := testkit.OpenDatabase(t)
	values := []any{&model.User{ID: "101", Username: "root", PasswordHash: "hash", InstanceAdmin: true}, &model.User{ID: "102", Username: "maintainer", PasswordHash: "hash"}, &model.User{ID: "103", Username: "developer", PasswordHash: "hash"}, &model.User{ID: "104", Username: "viewer", PasswordHash: "hash"}, &model.Workspace{ID: "201", Name: "空间", Slug: "space"}, &model.WorkspaceMember{WorkspaceID: "201", UserID: "101", Role: "admin"}, &model.WorkspaceMember{WorkspaceID: "201", UserID: "102", Role: "member"}, &model.WorkspaceMember{WorkspaceID: "201", UserID: "103", Role: "member"}, &model.WorkspaceMember{WorkspaceID: "201", UserID: "104", Role: "member"}, &model.Application{ID: "301", WorkspaceID: "201", Name: "one"}, &model.Application{ID: "302", WorkspaceID: "201", Name: "two"}, &model.ApplicationMember{WorkspaceID: "201", ApplicationID: "301", UserID: "102", Role: "maintainer"}, &model.ApplicationMember{WorkspaceID: "201", ApplicationID: "301", UserID: "103", Role: "developer"}, &model.ApplicationMember{WorkspaceID: "201", ApplicationID: "301", UserID: "104", Role: "viewer"}}
	for _, value := range values {
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	access, err := authorization.NewAccess(db)
	if err != nil {
		t.Fatal(err)
	}
	box, err := security.NewSecretBox(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{12}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return environment{db: db, service: NewService(db, access, box), root: authorization.Principal{UserID: "101", AuthVersion: 1}, maintainer: authorization.Principal{UserID: "102", AuthVersion: 1}, developer: authorization.Principal{UserID: "103", AuthVersion: 1}, viewer: authorization.Principal{UserID: "104", AuthVersion: 1}}
}
func TestMetadataPermissionsValueBoundsAndEncryption(t *testing.T) {
	env := setup(t)
	ctx := context.Background()
	for _, principal := range []authorization.Principal{env.developer, env.viewer} {
		if _, err := env.service.Create(ctx, principal, "201", "301", CreateInput{Name: "TOKEN", Value: "secret"}); !errors.Is(err, authorization.ErrNotFound) {
			t.Fatalf("非maintainer管理=%v", err)
		}
	}
	for _, input := range []CreateInput{{Name: "bad/name", Value: "secret"}, {Name: "TOKEN", Value: ""}, {Name: "TOKEN", Value: strings.Repeat("x", MaxValueBytes+1)}} {
		if _, err := env.service.Create(ctx, env.root, "201", "301", input); !errors.Is(err, authorization.ErrInvalid) {
			t.Fatalf("非法输入=%v", err)
		}
	}
	value, err := env.service.Create(ctx, env.maintainer, "201", "301", CreateInput{Name: "NPM_TOKEN", Purpose: "私有依赖", Value: "never-print-me"})
	if err != nil {
		t.Fatal(err)
	}
	if value.CurrentVersion != 1 || !value.Configured {
		t.Fatal(value)
	}
	if _, err := env.service.Create(ctx, env.root, "201", "301", CreateInput{Name: "NPM_TOKEN", Value: "duplicate"}); !errors.Is(err, authorization.ErrConflict) {
		t.Fatalf("同应用重名=%v", err)
	}
	if _, err := env.service.Create(ctx, env.root, "201", "302", CreateInput{Name: "NPM_TOKEN", Value: "different-app"}); err != nil {
		t.Fatal(err)
	}
	page, err := env.service.List(ctx, env.maintainer, "201", "301", 20, "")
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("元数据列表=%#v,%v", page, err)
	}
	data, _ := json.Marshal(page)
	if strings.Contains(string(data), "never-print-me") || strings.Contains(string(data), "encrypted") {
		t.Fatal("元数据泄漏秘密")
	}
	var encrypted string
	if err := env.db.Raw(`SELECT encrypted_value FROM application_build_secret_versions WHERE secret_id = ? AND version = ?`, value.ID, 1).Row().Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(encrypted, "ENC(v1.") || !strings.HasSuffix(encrypted, ")") || strings.Contains(encrypted, ".master.") || strings.Contains(encrypted, "never-print-me") {
		t.Fatal("数据库必须保存带版本的 ENC 文本")
	}
	var events []model.AuditEvent
	if err := env.db.Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	data, _ = json.Marshal(events)
	if strings.Contains(string(data), "never-print-me") {
		t.Fatal("审计明文")
	}
	material, err := env.service.ReadVersion(env.db, "201", "301", Ref{SecretID: value.ID, Version: 1})
	if err != nil || string(material.Value) != "never-print-me" {
		t.Fatal(err)
	}
	material.Clear()
	if material.Value != nil {
		t.Fatal("秘密未清理")
	}
	if _, err := env.service.Get(ctx, env.viewer, "201", "301", value.ID); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("viewer读管理元数据=%v", err)
	}
}
func TestResolveIsApplicationBoundAndOldVersionSurvivesRotationAndDisable(t *testing.T) {
	env := setup(t)
	ctx := context.Background()
	one, err := env.service.Create(ctx, env.root, "201", "301", CreateInput{Name: "TOKEN", Value: "version-one"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := env.service.Create(ctx, env.root, "201", "302", CreateInput{Name: "TOKEN", Value: "other-secret"})
	if err != nil {
		t.Fatal(err)
	}
	var frozen []Ref
	if err := env.db.Transaction(func(tx *gorm.DB) error {
		var err error
		frozen, err = env.service.Resolve(tx, "201", "301", []Ref{{SecretID: one.ID}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(frozen) != 1 || frozen[0].Version != 1 || frozen[0].Name != "TOKEN" {
		t.Fatal(frozen)
	}
	if _, err := env.service.Resolve(env.db, "201", "301", []Ref{{SecretID: other.ID, Version: 1}}); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("跨应用引用=%v", err)
	}
	if _, err := env.service.Resolve(env.db, "201", "301", []Ref{{SecretID: one.ID, Name: "evil"}}); !errors.Is(err, authorization.ErrInvalid) {
		t.Fatalf("伪造挂载名=%v", err)
	}
	if _, err := env.service.Replace(ctx, env.root, "201", "301", one.ID, ReplaceInput{ExpectedVersion: 1, Value: "version-two"}); err != nil {
		t.Fatal(err)
	}
	material, err := env.service.ReadVersion(env.db, "201", "301", frozen[0])
	if err != nil || string(material.Value) != "version-one" {
		t.Fatalf("旧输入变化=%q,%v", material.Value, err)
	}
	material.Clear()
	if _, err := env.service.Replace(ctx, env.root, "201", "301", one.ID, ReplaceInput{ExpectedVersion: 1, Value: "stale"}); !errors.Is(err, authorization.ErrConflict) {
		t.Fatalf("旧CAS=%v", err)
	}
	if err := env.service.Deactivate(ctx, env.root, "201", "301", one.ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Resolve(env.db, "201", "301", []Ref{{SecretID: one.ID, Version: 1}}); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("禁用密钥新构建引用=%v", err)
	}
	material, err = env.service.ReadVersion(env.db, "201", "301", frozen[0])
	if err != nil || string(material.Value) != "version-one" {
		t.Fatalf("禁用抹除已冻结旧任务=%v", err)
	}
	material.Clear()
	if _, err := env.service.ReadVersion(env.db, "201", "302", frozen[0]); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("跨应用解密=%v", err)
	}
	var versions int64
	if err := env.db.Model(&versionRecord{}).Where("secret_id = ?", one.ID).Count(&versions).Error; err != nil || versions != 2 {
		t.Fatalf("停用后应保留两个密钥版本: %d, %v", versions, err)
	}
}
func TestPATMatchesUserRoleForSecretManagement(t *testing.T) {
	env := setup(t)
	ctx := context.Background()
	adminToken := model.AccessToken{ID: "501", UserID: "101", Name: "管理员凭证", TokenHash: "digest", AuthVersion: 1, ExpiresAt: time.Now().Add(time.Hour)}
	if err := env.db.Create(&adminToken).Error; err != nil {
		t.Fatal(err)
	}
	adminBearer := authorization.Principal{UserID: "101", AuthVersion: 1, TokenID: adminToken.ID}
	if _, err := env.service.Create(ctx, adminBearer, "201", "301", CreateInput{Name: "TOKEN", Value: "secret"}); err != nil {
		t.Fatalf("管理员 PAT 创建密钥失败=%v", err)
	}
	if page, err := env.service.List(ctx, adminBearer, "201", "301", 20, ""); err != nil || len(page.Items) != 1 {
		t.Fatalf("管理员 PAT 列出密钥失败=%#v,%v", page, err)
	}
	devToken := model.AccessToken{ID: "502", UserID: env.developer.UserID, Name: "开发者凭证", TokenHash: "dev-digest", AuthVersion: 1, ExpiresAt: time.Now().Add(time.Hour)}
	if err := env.db.Create(&devToken).Error; err != nil {
		t.Fatal(err)
	}
	devBearer := authorization.Principal{UserID: env.developer.UserID, AuthVersion: 1, TokenID: devToken.ID}
	if _, err := env.service.Create(ctx, devBearer, "201", "301", CreateInput{Name: "BLOCKED", Value: "secret"}); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("开发者 PAT 不应有密钥管理权=%v", err)
	}
}

func TestConcurrentReplacementHasSingleCASWinner(t *testing.T) {
	env := setup(t)
	ctx := context.Background()
	value, err := env.service.Create(ctx, env.root, "201", "301", CreateInput{Name: "TOKEN", Value: "one"})
	if err != nil {
		t.Fatal(err)
	}
	access, err := authorization.NewAccess(env.db)
	if err != nil {
		t.Fatal(err)
	}
	other := NewService(env.db, access, env.service.box)
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for _, service := range []*Service{env.service, other} {
		workers.Add(1)
		go func(service *Service) {
			defer workers.Done()
			<-start
			_, err := service.Replace(ctx, env.root, "201", "301", value.ID, ReplaceInput{ExpectedVersion: 1, Value: "replacement"})
			results <- err
		}(service)
	}
	close(start)
	workers.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, authorization.ErrConflict) {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatalf("成功替换次数=%d", success)
	}
	var count int64
	env.db.Model(&versionRecord{}).Where("secret_id = ?", value.ID).Count(&count)
	if count != 2 {
		t.Fatalf("版本数=%d", count)
	}
}
func TestAuditFailureRollsBackReplacementAndVersion(t *testing.T) {
	env := setup(t)
	ctx := context.Background()
	value, err := env.service.Create(ctx, env.root, "201", "301", CreateInput{Name: "TOKEN", Value: "one"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.db.Exec(`ALTER TABLE audit_events ADD CONSTRAINT test_reject_secret_replace CHECK (action <> 'application.build-secret.replace')`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := env.service.Replace(ctx, env.root, "201", "301", value.ID, ReplaceInput{ExpectedVersion: 1, Value: "uncommitted"}); err == nil {
		t.Fatal("审计失败未回滚")
	}
	current, err := env.service.Get(ctx, env.root, "201", "301", value.ID)
	if err != nil || current.CurrentVersion != 1 {
		t.Fatalf("当前版本=%#v,%v", current, err)
	}
	var count int64
	if err := env.db.Model(&versionRecord{}).Where("secret_id = ?", value.ID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("不应保留孤儿版本=%d,%v", count, err)
	}
}
