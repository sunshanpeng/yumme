package identity

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/infra/store/model"
	"github.com/sunshanpeng/yumme/internal/infra/testkit"
	"gorm.io/gorm"
)

type fixture struct {
	db      *gorm.DB
	service *Service
	access  *authorization.Access
	admin   authorization.Principal
	viewer  authorization.Principal
}

func setup(t *testing.T) fixture {
	t.Helper()
	db := testkit.OpenDatabase(t)
	access, err := authorization.NewAccess(db)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(db, access)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := service.InitializeAdmin(context.Background(), "root-admin", "a-secure-initial-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{
		&model.User{ID: "103", Username: "viewer", PasswordHash: "unused", Status: model.UserActive, AuthVersion: 1},
		&model.Workspace{ID: "201", Name: "测试空间", Slug: "space", Status: model.ResourceActive, Revision: 1},
		&model.WorkspaceMember{WorkspaceID: "201", UserID: admin.ID, Role: model.WorkspaceAdmin},
		&model.WorkspaceMember{WorkspaceID: "201", UserID: "103", Role: model.WorkspaceMemberRole},
		&model.Application{ID: "301", WorkspaceID: "201", Name: "gateway", Status: model.ResourceActive, Revision: 1},
		&model.ApplicationMember{WorkspaceID: "201", ApplicationID: "301", UserID: "103", Role: model.ApplicationViewer},
	} {
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	return fixture{db: db, service: service, access: access, admin: authorization.Principal{UserID: admin.ID, AuthVersion: 1, InstanceAdmin: true}, viewer: authorization.Principal{UserID: "103", AuthVersion: 1}}
}

func TestInitializeAndAuthenticate(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.service.InitializeAdmin(ctx, "other-admin", "another-secure-password"); !errors.Is(err, authorization.ErrConflict) {
		t.Fatalf("重复初始化: %v", err)
	}
	user, p, err := f.service.Authenticate(ctx, "ROOT-ADMIN", "a-secure-initial-password")
	if err != nil || user.ID != f.admin.UserID || !p.InstanceAdmin {
		t.Fatalf("登录失败: %#v %v", user, err)
	}
	if _, _, err := f.service.Authenticate(ctx, "root-admin", "wrong-password"); !errors.Is(err, ErrCredentials) {
		t.Fatal(err)
	}
	if _, _, err := f.service.Authenticate(ctx, "unknown", "wrong-password"); !errors.Is(err, ErrCredentials) {
		t.Fatal(err)
	}
	if err := f.service.SetUserStatus(ctx, f.admin, f.admin.UserID, model.UserDisabled); !errors.Is(err, authorization.ErrConflict) {
		t.Fatalf("最后全局管理员被停用: %v", err)
	}
}

func TestTokenLifecycleRevocationAndOwner(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.service.CreateToken(ctx, f.admin, CreateTokenInput{Name: "   "}); !errors.Is(err, authorization.ErrInvalid) {
		t.Fatalf("空名称未被拒绝: %v", err)
	}
	created, err := f.service.CreateToken(ctx, f.viewer, CreateTokenInput{Name: "viewer-pat"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.service.AuthenticatePAT(ctx, created.Plaintext, "https://example.test/api")
	if err != nil {
		t.Fatal(err)
	}
	// Bearer 凭证不能再创建/查看/撤销 PAT 或修改密码。
	if _, err := f.service.CreateToken(ctx, p, CreateTokenInput{Name: "nested"}); !errors.Is(err, authorization.ErrDenied) {
		t.Fatalf("Bearer 创建 PAT 未被拒绝: %v", err)
	}
	if err := f.access.Do(ctx, p, false, func(tx *gorm.DB, current authorization.Principal) error {
		_, _, err := f.access.Application(tx, current, "201", "301", authorization.BuildRead)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.access.Do(ctx, p, false, func(tx *gorm.DB, current authorization.Principal) error {
		_, _, err := f.access.Application(tx, current, "201", "301", authorization.BuildWrite)
		return err
	}); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("查看者 PAT 越权写构建: %v", err)
	}
	if err := f.service.RevokeToken(ctx, f.admin, created.Token.ID); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("全局管理员能撤销他人凭证: %v", err)
	}
	if err := f.db.Where("application_id = ? AND user_id = ?", "301", f.viewer.UserID).Delete(&model.ApplicationMember{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.access.Do(ctx, p, false, func(tx *gorm.DB, current authorization.Principal) error {
		_, _, err := f.access.Application(tx, current, "201", "301", authorization.BuildRead)
		return err
	}); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("撤权后仍可读: %v", err)
	}
	if err := f.service.RevokeToken(ctx, f.viewer, created.Token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.AuthenticatePAT(ctx, created.Plaintext, "https://example.test/api"); !errors.Is(err, authorization.ErrUnauthenticated) {
		t.Fatalf("撤销凭证仍可用: %v", err)
	}
}

func TestUserDisableAndPasswordChangeInvalidateCredentials(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	created, err := f.service.CreateToken(ctx, f.viewer, CreateTokenInput{Name: "read-only", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.SetUserStatus(ctx, f.admin, f.viewer.UserID, model.UserDisabled); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Current(ctx, f.viewer); !errors.Is(err, authorization.ErrUnauthenticated) {
		t.Fatalf("停用会话未失效: %v", err)
	}
	if _, err := f.service.AuthenticatePAT(ctx, created.Plaintext, "https://example.test/api"); !errors.Is(err, authorization.ErrUnauthenticated) {
		t.Fatalf("停用令牌未失效: %v", err)
	}
	if err := f.service.ChangePassword(ctx, f.admin, "a-secure-initial-password", "the-new-secure-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Current(ctx, f.admin); !errors.Is(err, authorization.ErrUnauthenticated) {
		t.Fatalf("旧身份版本未失效: %v", err)
	}
	if _, _, err := f.service.Authenticate(ctx, "root-admin", "the-new-secure-password"); err != nil {
		t.Fatal(err)
	}
}

func TestInvitationIsSingleUseAndDoesNotTakeOverExistingAccount(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	created, err := f.service.CreateInvitation(ctx, f.admin, "201", "new-person", model.WorkspaceMemberRole)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.service.AcceptInvitation(ctx, created.Plaintext, "new-person-secure-password")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("邀请消费成功%d次", winners)
	}
	var count int64
	if err := f.db.Model(&model.User{}).Where("username = ?", "new-person").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("用户数量%d %v", count, err)
	}
	other := model.Workspace{ID: "202", Name: "其他空间", Slug: "other"}
	if err := f.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	invite, err := f.service.CreateInvitation(ctx, f.admin, other.ID, "root-admin", model.WorkspaceAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.AcceptInvitation(ctx, invite.Plaintext, "wrong-password"); !errors.Is(err, ErrCredentials) {
		t.Fatalf("邀请可接管已有账号: %v", err)
	}
	if _, err := f.service.AcceptInvitation(ctx, invite.Plaintext, "a-secure-initial-password"); err != nil {
		t.Fatal(err)
	}
}

func TestPasswordResetSingleUseAndImmediateInvalidation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	plain, err := f.service.CreatePasswordReset(ctx, f.admin, f.admin.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Current(ctx, f.admin); !errors.Is(err, authorization.ErrUnauthenticated) {
		t.Fatalf("发起重设未即时失效: %v", err)
	}
	if err := f.service.CompletePasswordReset(ctx, plain, "reset-secure-password"); err != nil {
		t.Fatal(err)
	}
	if err := f.service.CompletePasswordReset(ctx, plain, "another-secure-password"); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("重设重复消费: %v", err)
	}
	if _, _, err := f.service.Authenticate(ctx, "root-admin", "reset-secure-password"); err != nil {
		t.Fatal(err)
	}
}

func TestSetUserInstanceAdminAndRealtimePermissions(t *testing.T) {
	f := setup(t)
	ctx := context.Background()

	// 非全局管理员、未认证、无效/不存在用户及取消最后一位全局管理员均被拒绝。
	if err := f.service.SetUserInstanceAdmin(ctx, f.viewer, f.viewer.UserID, true); !errors.Is(err, authorization.ErrDenied) {
		t.Fatalf("非管理员提权未被拒绝: %v", err)
	}
	if err := f.service.SetUserInstanceAdmin(ctx, authorization.Principal{}, f.viewer.UserID, true); !errors.Is(err, authorization.ErrUnauthenticated) {
		t.Fatalf("匿名请求未被拒绝: %v", err)
	}
	if err := f.service.SetUserInstanceAdmin(ctx, f.admin, "not-a-number", true); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("非法用户 ID 错误码: %v", err)
	}
	if err := f.service.SetUserInstanceAdmin(ctx, f.admin, "999999", true); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("不存在用户错误码: %v", err)
	}
	if err := f.service.SetUserInstanceAdmin(ctx, f.admin, f.admin.UserID, false); !errors.Is(err, authorization.ErrConflict) {
		t.Fatalf("取消最后一位全局管理员未返回冲突: %v", err)
	}

	// 普通成员既有 PAT 初始无全局管理员权限；设为全局管理员后无需重新签发即可实时生效。
	created, err := f.service.CreateToken(ctx, f.viewer, CreateTokenInput{Name: "member-pat"})
	if err != nil {
		t.Fatal(err)
	}
	memberPAT, err := f.service.AuthenticatePAT(ctx, created.Plaintext, "https://example.test/api")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ListUsers(ctx, memberPAT); !errors.Is(err, authorization.ErrDenied) {
		t.Fatalf("普通成员 PAT 不应具备全局管理权限: %v", err)
	}

	if err := f.service.SetUserInstanceAdmin(ctx, f.admin, f.viewer.UserID, true); err != nil {
		t.Fatalf("授予全局管理员失败: %v", err)
	}
	// 幂等重复授予成功。
	if err := f.service.SetUserInstanceAdmin(ctx, f.admin, f.viewer.UserID, true); err != nil {
		t.Fatalf("幂等授予失败: %v", err)
	}
	users, err := f.service.ListUsers(ctx, memberPAT)
	if err != nil || len(users) < 2 {
		t.Fatalf("提权后既有 PAT 未实时获得全局权限: users=%d err=%v", len(users), err)
	}
	var auditCount int64
	if err := f.db.Model(&model.AuditEvent{}).Where("action = ? AND object_id = ?", "instance.user.admin", f.viewer.UserID).Count(&auditCount).Error; err != nil || auditCount != 1 {
		t.Fatalf("审计记录异常: count=%d err=%v", auditCount, err)
	}

	// 存在两位正常状态的全局管理员时，可取消原管理员身份；被取消者立即失去全局权限但会话仍有效。
	if err := f.service.SetUserInstanceAdmin(ctx, f.viewer, f.admin.UserID, false); err != nil {
		t.Fatalf("取消全局管理员失败: %v", err)
	}
	if _, err := f.service.ListUsers(ctx, f.admin); !errors.Is(err, authorization.ErrDenied) {
		t.Fatalf("取消身份后仍可访问全局用户列表: %v", err)
	}
	currentAdmin, err := f.service.Current(ctx, f.admin)
	if err != nil || currentAdmin.InstanceAdmin {
		t.Fatalf("取消身份后会话未保留或身份未更新: %+v %v", currentAdmin, err)
	}

	// 新任唯一全局管理员再次受到最后一位保护。
	if err := f.service.SetUserInstanceAdmin(ctx, f.viewer, f.viewer.UserID, false); !errors.Is(err, authorization.ErrConflict) {
		t.Fatalf("新任最后一位全局管理员被降级: %v", err)
	}
	if err := f.service.SetUserStatus(ctx, f.viewer, f.viewer.UserID, model.UserDisabled); !errors.Is(err, authorization.ErrConflict) {
		t.Fatalf("新任最后一位全局管理员被停用: %v", err)
	}
}
