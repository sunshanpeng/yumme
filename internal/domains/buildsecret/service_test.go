package buildsecret

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sunshanpeng/yummy/internal/domains/authorization"
	"github.com/sunshanpeng/yummy/internal/infra/store/model"
	"github.com/sunshanpeng/yummy/internal/infra/testkit"
	"github.com/sunshanpeng/yummy/internal/lib/security"
	"gorm.io/gorm"
)

type environment struct {
	db                                  *gorm.DB
	service                             *Service
	root, maintainer, developer, viewer authorization.Principal
}

func TestLegacyBuildSecretRemainsReadableAfterMigration(t *testing.T) {
	env := setup(t)
	secret := secretRecord{ID: "601", WorkspaceID: "201", ApplicationID: "301", Name: "OLD_TOKEN", Status: "ACTIVE", CurrentVersion: 1}
	legacyValue := strings.Repeat("旧密钥", 20)
	ciphertext, err := env.service.box.Encrypt([]byte(legacyValue), "workspace/201/application/301/build-secret/601/version/1")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.db.Transaction(func(tx *gorm.DB) error {
		// 在空的隔离 schema 中恢复 028 的列定义，再写入符合旧版约束的记录。
		if err := tx.Exec(`ALTER TABLE application_build_secret_versions
            DROP CONSTRAINT application_build_secret_versions_encrypted_value_check,
            ALTER COLUMN encrypted_value TYPE BYTEA USING CONVERT_TO(encrypted_value, 'UTF8'),
            ADD CONSTRAINT application_build_secret_versions_encrypted_value_check
                CHECK (OCTET_LENGTH(encrypted_value) BETWEEN 28 AND 65564)`).Error; err != nil {
			return err
		}
		if err := tx.Create(&secret).Error; err != nil {
			return err
		}
		return tx.Exec(`INSERT INTO application_build_secret_versions
            (id, secret_id, version, workspace_id, application_id, encrypted_value)
			VALUES (?, ?, ?, ?, ?, ?)`, "602", secret.ID, 1, secret.WorkspaceID, secret.ApplicationID, ciphertext).Error
	}); err != nil {
		t.Fatal(err)
	}
	// 在当前隔离库上单独验证 029 的密文转换。
	script, err := os.ReadFile("../../../migrations/029_build_secret_encrypted_field.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.db.Exec(string(script)).Error; err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := env.db.Raw(`SELECT encrypted_value FROM application_build_secret_versions WHERE id = ?`, "602").Row().Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if want := "ENC(v1.master." + base64.StdEncoding.EncodeToString(ciphertext) + ")"; stored != want {
		t.Fatal("迁移必须保留已有密文字节并去掉 Base64 换行")
	}
	material, err := env.service.ReadVersion(env.db, secret.WorkspaceID, secret.ApplicationID, Ref{SecretID: secret.ID, Version: 1})
	defer material.Clear()
	if err != nil || string(material.Value) != legacyValue {
		t.Fatalf("旧构建密钥无法通过执行路径读取: %v", err)
	}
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
	if !strings.HasPrefix(encrypted, "ENC(v1.master.") || !strings.HasSuffix(encrypted, ")") || strings.Contains(encrypted, "never-print-me") {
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
func TestApplicationScopedPATNeverGainsSecretManagement(t *testing.T) {
	env := setup(t)
	ctx := context.Background()
	token := model.AccessToken{ID: "501", UserID: "101", Name: "限定凭证", TokenHash: "digest", AuthVersion: 1, Scopes: []string{"application:read", "config:write"}, ExpiresAt: time.Now().Add(time.Hour)}
	if err := env.db.Create(&token).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.db.Create(&model.AccessTokenApplication{TokenID: token.ID, WorkspaceID: "201", ApplicationID: "301"}).Error; err != nil {
		t.Fatal(err)
	}
	bearer := authorization.Principal{UserID: "101", AuthVersion: 1, TokenID: token.ID}
	if _, err := env.service.Create(ctx, bearer, "201", "301", CreateInput{Name: "TOKEN", Value: "secret"}); !errors.Is(err, authorization.ErrDenied) {
		t.Fatalf("PAT管理密钥=%v", err)
	}
	if _, err := env.service.List(ctx, bearer, "201", "301", 20, ""); !errors.Is(err, authorization.ErrDenied) {
		t.Fatalf("PAT列出密钥管理=%v", err)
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
