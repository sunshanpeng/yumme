package audit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sunshanpeng/yummy/internal/domains/audit"
	"github.com/sunshanpeng/yummy/internal/domains/authorization"
	"github.com/sunshanpeng/yummy/internal/infra/store/model"
	"github.com/sunshanpeng/yummy/internal/infra/testkit"
)

func TestListAuditEventsScopeAndPagination(t *testing.T) {
	db := testkit.OpenDatabase(t)
	at := time.Now().UTC().Truncate(time.Second)
	space, other := "201", "202"
	fixtures := []any{
		&model.User{ID: "101", Username: "root", PasswordHash: "hash", InstanceAdmin: true},
		&model.User{ID: "102", Username: "admin", PasswordHash: "hash"},
		&model.User{ID: "103", Username: "member", PasswordHash: "hash"},
		&model.Workspace{ID: space, Slug: "space-a", Name: "space-a"},
		&model.Workspace{ID: other, Slug: "space-b", Name: "space-b"},
		&model.WorkspaceMember{WorkspaceID: space, UserID: "102", Role: model.WorkspaceAdmin},
		&model.WorkspaceMember{WorkspaceID: space, UserID: "103", Role: "member"},
		&model.AuditEvent{ID: "601", WorkspaceID: &space, Action: "workspace.update", ActorID: "101", CreatedAt: at},
		&model.AuditEvent{ID: "602", WorkspaceID: &space, Action: "workspace.update", ActorID: "101", CreatedAt: at},
		&model.AuditEvent{ID: "603", WorkspaceID: &other, Action: "workspace.update", ActorID: "101", CreatedAt: at},
		&model.AuditEvent{ID: "604", Action: "instance.registry.verify", ActorID: "101", CreatedAt: at},
		&model.AuditEvent{ID: "605", WorkspaceID: &space, Action: "instance.allocation.set", ActorID: "101", CreatedAt: at},
	}
	for _, row := range fixtures {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	access, err := authorization.NewAccess(db)
	if err != nil {
		t.Fatal(err)
	}
	service := audit.NewService(access)
	ctx := context.Background()
	root := authorization.Principal{UserID: "101", AuthVersion: 1}
	admin := authorization.Principal{UserID: "102", AuthVersion: 1}
	member := authorization.Principal{UserID: "103", AuthVersion: 1}
	first, err := service.List(ctx, admin, space, 1, "")
	if err != nil || len(first.Events) != 1 || first.Events[0].ID != "601" || first.NextCursor == "" {
		t.Fatalf("空间第一页 = %#v, %v", first, err)
	}
	next, err := service.List(ctx, admin, space, 1, first.NextCursor)
	if err != nil || len(next.Events) != 1 || next.Events[0].ID != "602" || next.NextCursor != "" {
		t.Fatalf("空间末页 = %#v, %v", next, err)
	}
	global, err := service.List(ctx, root, "", 10, "")
	if err != nil || len(global.Events) != 5 {
		t.Fatalf("全局审计 = %#v, %v", global, err)
	}
	for _, forbidden := range []struct {
		principal authorization.Principal
		workspace string
	}{{admin, ""}, {admin, other}, {member, space}} {
		if _, err := service.List(ctx, forbidden.principal, forbidden.workspace, 10, ""); !errors.Is(err, authorization.ErrDenied) && !errors.Is(err, authorization.ErrNotFound) {
			t.Fatalf("审计越权，身份 %s，空间 %q，错误 %v", forbidden.principal.UserID, forbidden.workspace, err)
		}
	}
	for _, cursor := range []string{"603", "evt_old"} {
		if _, err := service.List(ctx, admin, space, 10, cursor); !errors.Is(err, authorization.ErrInvalid) {
			t.Errorf("游标 %q 应被拒绝: %v", cursor, err)
		}
	}
}
