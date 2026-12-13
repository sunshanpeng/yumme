package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sunshanpeng/yumme/internal/domains/database"
)

type databaseCreateInput struct {
	WorkspaceID    string `json:"workspaceId" jsonschema:"工作空间 ID"`
	Name           string `json:"name" jsonschema:"数据库名（小写字母开头，仅小写字母/数字/连字符，最长30字符）"`
	Engine         string `json:"engine" jsonschema:"引擎：POSTGRES、REDIS 或 MYSQL"`
	Version        string `json:"version" jsonschema:"引擎版本，如 17、7、8.4"`
	StorageSizeGib int32  `json:"storageSizeGib,omitempty" jsonschema:"数据卷大小 GiB"`
	CpuMillis      int32  `json:"cpuMillis,omitempty" jsonschema:"CPU 毫核"`
	MemoryMib      int32  `json:"memoryMib,omitempty" jsonschema:"内存 MiB"`
	DatabaseName   string `json:"databaseName,omitempty" jsonschema:"可选业务库名；省略时由服务端生成"`
}

type databaseTargetInput struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"工作空间 ID"`
	DatabaseID  string `json:"databaseId" jsonschema:"托管数据库 ID"`
}

type databaseChangeStateInput struct {
	databaseTargetInput
	Action string `json:"action" jsonschema:"START、STOP 或 RESTART"`
}

type databaseDeleteInput struct {
	databaseTargetInput
	DeleteVolume bool   `json:"deleteVolume,omitempty" jsonschema:"是否连数据卷一起删除"`
	ConfirmName  string `json:"confirmName" jsonschema:"必须填写数据库名以确认删除"`
}

func validDatabaseTarget(in databaseTargetInput) bool {
	return validID(in.WorkspaceID) && validID(in.DatabaseID)
}

func registerDatabaseTools(server *sdk.Server, s scope) {
	if s.services.Databases == nil {
		return
	}
	typedTool(server, "database_list", "分页列出工作空间内的托管数据库；不返回凭据。", annotations(true, false, true, false), func(ctx context.Context, in pageWorkspaceInput) (any, *sdk.CallToolResult) {
		if err := s.checkAuth(); err != nil {
			return nil, err
		}
		if !validID(in.WorkspaceID) || !validPage(in.pageInput) {
			return nil, toolError("INVALID_ARGUMENT", "工作空间定位或分页参数无效")
		}
		items, nextCursor, err := s.services.Databases.List(ctx, s.principal, in.WorkspaceID, in.Limit, in.Cursor)
		if err != nil {
			return nil, failure(err)
		}
		return struct {
			Items      []database.Database `json:"items"`
			NextCursor string              `json:"nextCursor,omitempty"`
		}{items, nextCursor}, nil
	})
	typedTool(server, "database_create", "在工作空间内一键创建托管数据库（POSTGRES/REDIS/MYSQL），由节点 worker 完成 K8s 供给。", annotations(false, true, true, true), func(ctx context.Context, in databaseCreateInput) (any, *sdk.CallToolResult) {
		if err := s.checkAuth(); err != nil {
			return nil, err
		}
		if !validID(in.WorkspaceID) || in.Name == "" || in.Engine == "" || in.Version == "" {
			return nil, toolError("INVALID_ARGUMENT", "工作空间、名称、引擎或版本无效")
		}
		v, err := s.services.Databases.Create(ctx, s.principal, in.WorkspaceID, database.CreateInput{
			Name: in.Name, Engine: in.Engine, Version: in.Version,
			StorageSizeGib: in.StorageSizeGib, CpuMillis: in.CpuMillis, MemoryMib: in.MemoryMib, DatabaseName: in.DatabaseName,
		})
		if err != nil {
			return nil, failure(err)
		}
		return v, nil
	})
	typedTool(server, "database_change_state", "启动、停止或重启托管数据库；数据卷保留。", annotations(false, true, true, true), func(ctx context.Context, in databaseChangeStateInput) (any, *sdk.CallToolResult) {
		if err := s.checkAuth(); err != nil {
			return nil, err
		}
		if !validDatabaseTarget(in.databaseTargetInput) {
			return nil, toolError("INVALID_ARGUMENT", "数据库定位无效")
		}
		switch in.Action {
		case "START", "STOP", "RESTART":
		default:
			return nil, toolError("INVALID_ARGUMENT", "action 只支持 START、STOP 或 RESTART")
		}
		v, err := s.services.Databases.ChangeState(ctx, s.principal, in.WorkspaceID, in.DatabaseID, in.Action)
		if err != nil {
			return nil, failure(err)
		}
		return v, nil
	})
	typedTool(server, "database_delete", "删除托管数据库记录；deleteVolume 决定是否连数据卷一起删除，confirmName 必须与数据库名一致。", annotations(false, true, true, true), func(ctx context.Context, in databaseDeleteInput) (any, *sdk.CallToolResult) {
		if err := s.checkAuth(); err != nil {
			return nil, err
		}
		if !validDatabaseTarget(in.databaseTargetInput) || in.ConfirmName == "" {
			return nil, toolError("INVALID_ARGUMENT", "数据库定位或确认名无效")
		}
		v, err := s.services.Databases.Delete(ctx, s.principal, in.WorkspaceID, in.DatabaseID, in.DeleteVolume, in.ConfirmName)
		if err != nil {
			return nil, failure(err)
		}
		return v, nil
	})
}

// pageWorkspaceInput is the list input shape shared by workspace-scoped lists.
type pageWorkspaceInput struct {
	WorkspaceID string `json:"workspaceId" jsonschema:"工作空间 ID"`
	pageInput
}
