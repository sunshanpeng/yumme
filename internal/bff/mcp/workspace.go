package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sunshanpeng/yumme/internal/domains/workspace"
)

type workspaceGetInput struct {
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"工作空间 ID，与 slug 二选一"`
	Slug        string `json:"slug,omitempty" jsonschema:"工作空间标识（slug），与 workspaceId 二选一"`
}

type workspaceCreateInput struct {
	Name        string `json:"name" jsonschema:"工作空间显示名称"`
	Slug        string `json:"slug" jsonschema:"工作空间标识，创建后不可修改"`
	Description string `json:"description,omitempty" jsonschema:"工作空间说明"`
}

type workspaceUpdateInput struct {
	WorkspaceID      string `json:"workspaceId" jsonschema:"工作空间 ID"`
	Name             string `json:"name" jsonschema:"工作空间显示名称"`
	Description      string `json:"description,omitempty" jsonschema:"工作空间说明"`
	ExpectedRevision int64  `json:"expectedRevision" jsonschema:"预期版本号，用于并发控制"`
}

type workspaceArchiveInput struct {
	WorkspaceID      string `json:"workspaceId" jsonschema:"工作空间 ID"`
	ExpectedRevision int64  `json:"expectedRevision" jsonschema:"预期版本号"`
}

type workspaceMemberListInput struct {
	workspaceTarget
	pageInput
}

type workspaceMemberRoleInput struct {
	workspaceTarget
	UserID string `json:"userId" jsonschema:"成员用户 ID"`
	Role   string `json:"role" jsonschema:"目标角色：admin 或 member"`
}

type workspaceMemberRemoveInput struct {
	workspaceTarget
	UserID string `json:"userId" jsonschema:"成员用户 ID"`
}

type invitationCreateInput struct {
	workspaceTarget
	Username string `json:"username" jsonschema:"被邀请的用户名"`
	Role     string `json:"role" jsonschema:"工作空间角色：admin 或 member"`
}

type invitationRevokeInput struct {
	workspaceTarget
	InvitationID string `json:"invitationId" jsonschema:"邀请 ID"`
}

func registerWorkspaceTools(server *sdk.Server, s scope) {
	if s.services.Identity != nil {
		typedTool(server, "me_get", "读取当前认证账户的基本信息与全局管理员状态。", annotations(true, false, true, false), func(ctx context.Context, _ emptyInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			out, err := s.services.Identity.Current(ctx, s.principal)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
	}
	if s.services.Workspaces != nil {
		typedTool(server, "workspace_list", "分页列出当前账户有权访问的工作空间。", annotations(true, false, true, false), func(ctx context.Context, in pageInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validPage(in) {
				return nil, toolError("INVALID_ARGUMENT", "分页参数无效")
			}
			out, err := s.services.Workspaces.List(ctx, s.principal, in.Limit, in.Cursor)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "workspace_get", "按 workspaceId 或 slug 读取工作空间详情与当前角色能力。", annotations(true, false, true, false), func(ctx context.Context, in workspaceGetInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if in.WorkspaceID == "" && in.Slug == "" {
				return nil, toolError("INVALID_ARGUMENT", "必须提供 workspaceId 或 slug")
			}
			if in.WorkspaceID != "" && !validID(in.WorkspaceID) {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 无效")
			}
			out, err := s.services.Workspaces.Get(ctx, s.principal, in.WorkspaceID, in.Slug)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "workspace_create", "创建新的工作空间。", annotations(false, false, false, false), func(ctx context.Context, in workspaceCreateInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			out, err := s.services.Workspaces.Create(ctx, s.principal, workspace.CreateInput{Name: in.Name, Slug: in.Slug, Description: in.Description})
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "workspace_update", "修改工作空间显示名称和说明。", annotations(false, true, true, false), func(ctx context.Context, in workspaceUpdateInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.WorkspaceID) || in.ExpectedRevision < 1 {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 或版本号无效")
			}
			out, err := s.services.Workspaces.Update(ctx, s.principal, in.WorkspaceID, workspace.UpdateInput{Name: in.Name, Description: in.Description, ExpectedRevision: in.ExpectedRevision})
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "workspace_archive", "归档工作空间（须先归档全部应用且无在途清理任务）。", annotations(false, true, true, false), func(ctx context.Context, in workspaceArchiveInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.WorkspaceID) || in.ExpectedRevision < 1 {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 或版本号无效")
			}
			if err := s.services.Workspaces.Archive(ctx, s.principal, in.WorkspaceID, in.ExpectedRevision); err != nil {
				return nil, failure(err)
			}
			return map[string]any{"archived": true, "workspaceId": in.WorkspaceID}, nil
		})
		typedTool(server, "workspace_member_list", "分页列出工作空间成员及其角色。", annotations(true, false, true, false), func(ctx context.Context, in workspaceMemberListInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.WorkspaceID) || !validPage(in.pageInput) {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 或分页参数无效")
			}
			out, err := s.services.Workspaces.ListMembers(ctx, s.principal, in.WorkspaceID, in.Limit, in.Cursor)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "workspace_member_set_role", "修改工作空间成员角色（admin 或 member）。", annotations(false, true, true, false), func(ctx context.Context, in workspaceMemberRoleInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.WorkspaceID) || !validID(in.UserID) {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 或用户 ID 无效")
			}
			if err := s.services.Workspaces.ChangeMemberRole(ctx, s.principal, in.WorkspaceID, in.UserID, in.Role); err != nil {
				return nil, failure(err)
			}
			return map[string]any{"updated": true, "workspaceId": in.WorkspaceID, "userId": in.UserID, "role": in.Role}, nil
		})
		typedTool(server, "workspace_member_remove", "将成员移出工作空间（同时收回该空间内应用授权）。", annotations(false, true, true, false), func(ctx context.Context, in workspaceMemberRemoveInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.WorkspaceID) || !validID(in.UserID) {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 或用户 ID 无效")
			}
			if err := s.services.Workspaces.RemoveMember(ctx, s.principal, in.WorkspaceID, in.UserID); err != nil {
				return nil, failure(err)
			}
			return map[string]any{"removed": true, "workspaceId": in.WorkspaceID, "userId": in.UserID}, nil
		})
	}
	if s.services.Identity != nil {
		typedTool(server, "workspace_invitation_list", "列出工作空间的成员邀请记录。", annotations(true, false, true, false), func(ctx context.Context, in workspaceTarget) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.WorkspaceID) {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 无效")
			}
			items, err := s.services.Identity.ListInvitations(ctx, s.principal, in.WorkspaceID)
			if err != nil {
				return nil, failure(err)
			}
			return map[string]any{"invitations": items}, nil
		})
		typedTool(server, "workspace_invitation_create", "创建工作空间成员邀请并返回一次性邀请令牌。", annotations(false, false, false, false), func(ctx context.Context, in invitationCreateInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.WorkspaceID) {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 无效")
			}
			out, err := s.services.Identity.CreateInvitation(ctx, s.principal, in.WorkspaceID, in.Username, in.Role)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "workspace_invitation_revoke", "撤销尚未消费的工作空间邀请。", annotations(false, true, true, false), func(ctx context.Context, in invitationRevokeInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.WorkspaceID) || !validID(in.InvitationID) {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 或邀请 ID 无效")
			}
			if err := s.services.Identity.RevokeInvitation(ctx, s.principal, in.WorkspaceID, in.InvitationID); err != nil {
				return nil, failure(err)
			}
			return map[string]any{"revoked": true, "invitationId": in.InvitationID}, nil
		})
	}
}
