package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sunshanpeng/yumme/internal/domains/inventory"
	"github.com/sunshanpeng/yumme/internal/domains/oauth"
)

type executionResolveInput struct {
	appTarget
	ExpectedPolicyRevision int64 `json:"expectedPolicyRevision,omitempty" jsonschema:"可选，0 或省略返回当前最新平台策略版本"`
	Runtime                bool  `json:"runtime,omitempty" jsonschema:"false 解析构建策略，true 解析运行策略"`
}

type auditListInput struct {
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"留空查看全局审计（仅全局管理员），传入工作空间 ID 查看空间审计"`
	pageInput
}

type workspaceSelfCreateInput struct {
	Enabled bool `json:"enabled" jsonschema:"是否允许普通登录用户自行创建工作空间"`
}

type userStatusInput struct {
	UserID string `json:"userId" jsonschema:"目标用户 ID"`
	Status string `json:"status" jsonschema:"用户状态：ACTIVE 或 DISABLED"`
}

type userInstanceAdminInput struct {
	UserID        string `json:"userId" jsonschema:"目标用户 ID"`
	InstanceAdmin bool   `json:"instanceAdmin" jsonschema:"是否授予全局管理员身份"`
}

type userIDInput struct {
	UserID string `json:"userId" jsonschema:"目标用户 ID"`
}

type nodeIDInput struct {
	NodeID string `json:"nodeId" jsonschema:"执行节点 ID"`
}

type nodeCreateInput struct {
	Name     string `json:"name"`
	WorkerID string `json:"workerId"`
	Capacity int    `json:"capacity"`
}

type nodeUpdateInput struct {
	NodeID           string `json:"nodeId"`
	Name             string `json:"name"`
	Status           string `json:"status"`
	Capacity         int    `json:"capacity"`
	ExpectedRevision int64  `json:"expectedRevision"`
}

type workerCertRevokeInput struct {
	Serial string `json:"serial" jsonschema:"Worker 证书序列号"`
}

type qualificationRegisterInput struct {
	NodeID          string            `json:"nodeId"`
	WorkerID        string            `json:"workerId"`
	ClusterNodeUID  string            `json:"clusterNodeUid"`
	OS              string            `json:"os,omitempty"`
	Arch            string            `json:"arch,omitempty"`
	QualificationID string            `json:"qualificationId"`
	Build           bool              `json:"build,omitempty"`
	Runtime         bool              `json:"runtime,omitempty"`
	Ingress         bool              `json:"ingress,omitempty"`
	Metrics         bool              `json:"metrics,omitempty"`
	Evidence        map[string]string `json:"evidence,omitempty"`
}

type qualificationRevokeInput struct {
	QualificationID string `json:"qualificationId" jsonschema:"资格记录 ID"`
}

type registryIDInput struct {
	RegistryID string `json:"registryId"`
}

type registryCreateInput struct {
	Name             string `json:"name"`
	URL              string `json:"url"`
	RepositoryPrefix string `json:"repositoryPrefix,omitempty"`
	Username         string `json:"username,omitempty"`
	Password         string `json:"password,omitempty"`
}

type registryUpdateInput struct {
	RegistryID       string  `json:"registryId"`
	Name             string  `json:"name"`
	URL              string  `json:"url"`
	RepositoryPrefix string  `json:"repositoryPrefix,omitempty"`
	Status           string  `json:"status"`
	ExpectedRevision int64   `json:"expectedRevision"`
	Username         *string `json:"username,omitempty"`
	Password         *string `json:"password,omitempty"`
}

type registryVerifyInput struct {
	RegistryID       string `json:"registryId"`
	ExpectedRevision int64  `json:"expectedRevision"`
	ReadReference    string `json:"readReference,omitempty"`
}

type policyGetInput struct {
	Revision int64 `json:"revision,omitempty" jsonschema:"可选策略版本号，0 或省略返回最新版本"`
}

type policySaveInput struct {
	BuildNodeID         string              `json:"buildNodeId"`
	RuntimeNodeID       string              `json:"runtimeNodeId"`
	RegistryID          string              `json:"registryId"`
	RepositoryPrefix    string              `json:"repositoryPrefix,omitempty"`
	BaseDomain          string              `json:"baseDomain,omitempty"`
	ResourceDefault     inventory.Resources `json:"resourceDefault"`
	ResourceLimits      inventory.Resources `json:"resourceLimits"`
	AutoRecoveryEnabled bool                `json:"autoRecoveryEnabled,omitempty"`
	ExpectedRevision    int64               `json:"expectedRevision"`
}

type allocationSetInput struct {
	workspaceTarget
	AllowedNodeIDs   []string `json:"allowedNodeIds"`
	MaxApplications  int      `json:"maxApplications"`
	BuildConcurrency int      `json:"buildConcurrency"`
	CPUMillis        int64    `json:"cpuMillis"`
	MemoryMiB        int64    `json:"memoryMiB"`
	ExpectedRevision int64    `json:"expectedRevision"`
}

type domainTLSGetInput struct {
	Domain string `json:"domain"`
}

type domainTLSSetInput struct {
	Domain        string `json:"domain"`
	TLSSecretName string `json:"tlsSecretName"`
}

type oauthClientRegisterInput struct {
	ClientID     string   `json:"clientId"`
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirectUris"`
	Scopes       []string `json:"scopes,omitempty"`
	Resources    []string `json:"resources"`
}

type oauthClientActiveInput struct {
	ClientID string `json:"clientId"`
	Active   bool   `json:"active"`
}

func registerPlatformTools(server *sdk.Server, s scope) {
	if s.services.Inventory != nil {
		typedTool(server, "execution_resolve", "解析应用当前平台执行策略、默认地址、镜像路径与最新 policyRevision。", annotations(true, false, true, false), func(ctx context.Context, in executionResolveInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validApp(in.appTarget) || in.ExpectedPolicyRevision < 0 {
				return nil, toolError("INVALID_ARGUMENT", "应用定位或策略版本无效")
			}
			var (
				out inventory.ExecutionSummary
				err error
			)
			if in.Runtime {
				out, err = s.services.Inventory.ResolveRuntime(ctx, s.principal, in.WorkspaceID, in.ApplicationID, in.ExpectedPolicyRevision)
			} else {
				out, err = s.services.Inventory.ResolveBuild(ctx, s.principal, in.WorkspaceID, in.ApplicationID, in.ExpectedPolicyRevision)
			}
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_settings_get", "读取实例运行期设置（如是否允许普通成员自由创建工作空间）。", annotations(true, false, true, false), func(ctx context.Context, _ emptyInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			enabled, err := s.services.Inventory.GetInstanceSettings(ctx, s.principal)
			if err != nil {
				return nil, failure(err)
			}
			return map[string]any{"workspaceSelfCreate": enabled}, nil
		})
		typedTool(server, "platform_workspace_self_create_set", "开关实例的普通成员自由建空间策略（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in workspaceSelfCreateInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			enabled, err := s.services.Inventory.SetWorkspaceSelfCreate(ctx, s.principal, in.Enabled)
			if err != nil {
				return nil, failure(err)
			}
			return map[string]any{"workspaceSelfCreate": enabled}, nil
		})
		typedTool(server, "platform_node_list", "分页列出实例已登记的执行节点（仅全局管理员）。", annotations(true, false, true, false), func(ctx context.Context, in pageInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validPage(in) {
				return nil, toolError("INVALID_ARGUMENT", "分页参数无效")
			}
			out, err := s.services.Inventory.ListNodes(ctx, s.principal, in.Limit, in.Cursor)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_node_get", "读取执行节点详情（仅全局管理员）。", annotations(true, false, true, false), func(ctx context.Context, in nodeIDInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.NodeID) {
				return nil, toolError("INVALID_ARGUMENT", "节点 ID 无效")
			}
			out, err := s.services.Inventory.GetNode(ctx, s.principal, in.NodeID)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_node_create", "登记新的执行节点（仅全局管理员）。", annotations(false, false, false, false), func(ctx context.Context, in nodeCreateInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			out, err := s.services.Inventory.CreateNode(ctx, s.principal, inventory.NodeInput{Name: in.Name, WorkerID: in.WorkerID, Capacity: in.Capacity})
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_node_update", "修改执行节点配置或状态（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in nodeUpdateInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.NodeID) || in.ExpectedRevision < 1 {
				return nil, toolError("INVALID_ARGUMENT", "节点 ID 或版本号无效")
			}
			out, err := s.services.Inventory.UpdateNode(ctx, s.principal, in.NodeID, inventory.UpdateNodeInput{Name: in.Name, Status: in.Status, Capacity: in.Capacity, ExpectedRevision: in.ExpectedRevision})
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_node_qualification_list", "分页列出执行节点资格记录（仅全局管理员）。", annotations(true, false, true, false), func(ctx context.Context, in pageInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validPage(in) {
				return nil, toolError("INVALID_ARGUMENT", "分页参数无效")
			}
			out, err := s.services.Inventory.ListQualifications(ctx, s.principal, in.Limit, in.Cursor)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_node_qualification_register", "登记执行节点验收资格记录（仅全局管理员）。", annotations(false, false, false, false), func(ctx context.Context, in qualificationRegisterInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			out, err := s.services.Inventory.RegisterQualification(ctx, s.principal, inventory.QualificationInput{
				NodeID: in.NodeID, WorkerID: in.WorkerID, ClusterNodeUID: in.ClusterNodeUID, OS: in.OS, Arch: in.Arch,
				QualificationID: in.QualificationID, Build: in.Build, Runtime: in.Runtime, Ingress: in.Ingress, Metrics: in.Metrics, Evidence: in.Evidence,
			})
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_node_qualification_revoke", "撤销执行节点资格记录（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in qualificationRevokeInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.QualificationID) {
				return nil, toolError("INVALID_ARGUMENT", "资格记录 ID 无效")
			}
			out, err := s.services.Inventory.RevokeQualification(ctx, s.principal, in.QualificationID)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_registry_list", "分页列出输出镜像仓库（仅全局管理员，不含凭据明文）。", annotations(true, false, true, false), func(ctx context.Context, in pageInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validPage(in) {
				return nil, toolError("INVALID_ARGUMENT", "分页参数无效")
			}
			out, err := s.services.Inventory.ListRegistries(ctx, s.principal, in.Limit, in.Cursor)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_registry_get", "读取输出镜像仓库详情（仅全局管理员）。", annotations(true, false, true, false), func(ctx context.Context, in registryIDInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.RegistryID) {
				return nil, toolError("INVALID_ARGUMENT", "仓库 ID 无效")
			}
			out, err := s.services.Inventory.GetRegistry(ctx, s.principal, in.RegistryID)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_registry_create", "创建输出镜像仓库配置（仅全局管理员）。", annotations(false, false, false, false), func(ctx context.Context, in registryCreateInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			out, err := s.services.Inventory.CreateRegistry(ctx, s.principal, inventory.RegistryInput{
				Name: in.Name, URL: in.URL, RepositoryPrefix: in.RepositoryPrefix, Username: in.Username, Password: in.Password,
			})
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_registry_update", "更新输出镜像仓库配置与凭据（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in registryUpdateInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.RegistryID) || in.ExpectedRevision < 1 {
				return nil, toolError("INVALID_ARGUMENT", "仓库 ID 或版本号无效")
			}
			out, err := s.services.Inventory.UpdateRegistry(ctx, s.principal, in.RegistryID, inventory.UpdateRegistryInput{
				Name: in.Name, URL: in.URL, RepositoryPrefix: in.RepositoryPrefix, Status: in.Status,
				ExpectedRevision: in.ExpectedRevision, Username: in.Username, Password: in.Password,
			})
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_registry_verify", "验证输出镜像仓库的连通与读写权限（仅全局管理员）。", annotations(false, false, true, true), func(ctx context.Context, in registryVerifyInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.RegistryID) || in.ExpectedRevision < 1 {
				return nil, toolError("INVALID_ARGUMENT", "仓库 ID 或版本号无效")
			}
			reg, probe, ok, err := s.services.Inventory.VerifyRegistry(ctx, s.principal, in.RegistryID, in.ExpectedRevision, in.ReadReference)
			if err != nil {
				return nil, failure(err)
			}
			return map[string]any{"registry": reg, "probe": probe, "verified": ok}, nil
		})
		typedTool(server, "platform_policy_get", "读取实例执行策略（仅全局管理员）。", annotations(true, false, true, false), func(ctx context.Context, in policyGetInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if in.Revision < 0 {
				return nil, toolError("INVALID_ARGUMENT", "策略版本号无效")
			}
			out, err := s.services.Inventory.GetPolicy(ctx, s.principal, in.Revision)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_policy_save", "保存实例执行策略并递增策略版本（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in policySaveInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if in.ExpectedRevision < 0 {
				return nil, toolError("INVALID_ARGUMENT", "策略版本号无效")
			}
			out, err := s.services.Inventory.SavePolicy(ctx, s.principal, inventory.PolicyInput{
				BuildNodeID: in.BuildNodeID, RuntimeNodeID: in.RuntimeNodeID, RegistryID: in.RegistryID,
				RepositoryPrefix: in.RepositoryPrefix, BaseDomain: in.BaseDomain,
				ResourceDefault: in.ResourceDefault, ResourceLimits: in.ResourceLimits,
				AutoRecoveryEnabled: in.AutoRecoveryEnabled, ExpectedRevision: in.ExpectedRevision,
			})
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_allocation_get", "读取工作空间的资源与节点分配（仅全局管理员）。", annotations(true, false, true, false), func(ctx context.Context, in workspaceTarget) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.WorkspaceID) {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 无效")
			}
			out, err := s.services.Inventory.GetAllocation(ctx, s.principal, in.WorkspaceID)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_allocation_set", "设置工作空间的资源配额与允许执行节点（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in allocationSetInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.WorkspaceID) || in.ExpectedRevision < 0 {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 或版本号无效")
			}
			out, err := s.services.Inventory.SetAllocation(ctx, s.principal, in.WorkspaceID, inventory.AllocationInput{
				AllowedNodeIDs: in.AllowedNodeIDs, MaxApplications: in.MaxApplications, BuildConcurrency: in.BuildConcurrency,
				CPUMillis: in.CPUMillis, MemoryMiB: in.MemoryMiB, ExpectedRevision: in.ExpectedRevision,
			})
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_domain_tls_get", "读取域名的预置 TLS Secret 绑定状态（仅全局管理员）。", annotations(true, false, true, false), func(ctx context.Context, in domainTLSGetInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			out, err := s.services.Inventory.GetDomainTLSSecret(ctx, s.principal, in.Domain)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_domain_tls_set", "为自定义域名绑定运行命名空间内预置的 TLS Secret（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in domainTLSSetInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			out, err := s.services.Inventory.SetDomainTLSSecret(ctx, s.principal, in.Domain, in.TLSSecretName)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
	}
	if s.services.Enrollment != nil {
		typedTool(server, "platform_node_registration_create", "为执行节点生成一次性 worker 注册码（仅全局管理员）。", annotations(false, false, false, false), func(ctx context.Context, in nodeIDInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.NodeID) {
				return nil, toolError("INVALID_ARGUMENT", "节点 ID 无效")
			}
			out, err := s.services.Enrollment.CreateRegistration(ctx, s.principal, in.NodeID)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_worker_cert_revoke", "吊销指定序列号的 worker mTLS 证书（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in workerCertRevokeInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if err := s.services.Enrollment.RevokeCertificate(ctx, s.principal, in.Serial); err != nil {
				return nil, failure(err)
			}
			return map[string]any{"revoked": true, "serial": in.Serial}, nil
		})
		typedTool(server, "platform_node_disable", "停用执行节点并断开调度（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in nodeIDInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.NodeID) {
				return nil, toolError("INVALID_ARGUMENT", "节点 ID 无效")
			}
			if err := s.services.Enrollment.DisableNode(ctx, s.principal, in.NodeID); err != nil {
				return nil, failure(err)
			}
			return map[string]any{"disabled": true, "nodeId": in.NodeID}, nil
		})
		typedTool(server, "platform_node_enable", "重新启用执行节点（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in nodeIDInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.NodeID) {
				return nil, toolError("INVALID_ARGUMENT", "节点 ID 无效")
			}
			if err := s.services.Enrollment.EnableNode(ctx, s.principal, in.NodeID); err != nil {
				return nil, failure(err)
			}
			return map[string]any{"enabled": true, "nodeId": in.NodeID}, nil
		})
	}
	if s.services.Identity != nil {
		typedTool(server, "platform_user_list", "列出实例内全部用户账号（仅全局管理员）。", annotations(true, false, true, false), func(ctx context.Context, _ emptyInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			users, err := s.services.Identity.ListUsers(ctx, s.principal)
			if err != nil {
				return nil, failure(err)
			}
			return map[string]any{"users": users}, nil
		})
		typedTool(server, "platform_user_set_status", "启用或停用指定用户账号（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in userStatusInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.UserID) {
				return nil, toolError("INVALID_ARGUMENT", "用户 ID 无效")
			}
			if err := s.services.Identity.SetUserStatus(ctx, s.principal, in.UserID, in.Status); err != nil {
				return nil, failure(err)
			}
			return map[string]any{"updated": true, "userId": in.UserID, "status": in.Status}, nil
		})
		typedTool(server, "platform_user_set_admin", "授予或取消指定用户的全局管理员身份（仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in userInstanceAdminInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.UserID) {
				return nil, toolError("INVALID_ARGUMENT", "用户 ID 无效")
			}
			if err := s.services.Identity.SetUserInstanceAdmin(ctx, s.principal, in.UserID, in.InstanceAdmin); err != nil {
				return nil, failure(err)
			}
			return map[string]any{"updated": true, "userId": in.UserID, "instanceAdmin": in.InstanceAdmin}, nil
		})
		typedTool(server, "platform_user_password_reset", "为指定用户生成一次性密码重置令牌（仅全局管理员）。", annotations(false, true, false, false), func(ctx context.Context, in userIDInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validID(in.UserID) {
				return nil, toolError("INVALID_ARGUMENT", "用户 ID 无效")
			}
			token, err := s.services.Identity.CreatePasswordReset(ctx, s.principal, in.UserID)
			if err != nil {
				return nil, failure(err)
			}
			return map[string]any{"userId": in.UserID, "token": token}, nil
		})
	}
	if s.services.Audit != nil {
		typedTool(server, "audit_list", "分页查询审计日志（workspaceId 留空为全局审计，传入为空间审计）。", annotations(true, false, true, false), func(ctx context.Context, in auditListInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if (in.WorkspaceID != "" && !validID(in.WorkspaceID)) || !validPage(in.pageInput) {
				return nil, toolError("INVALID_ARGUMENT", "工作空间 ID 或分页参数无效")
			}
			out, err := s.services.Audit.List(ctx, s.principal, in.WorkspaceID, in.Limit, in.Cursor)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
	}
	if s.services.OAuthAdmin != nil {
		typedTool(server, "platform_oauth_client_list", "分页列出实例已登记的 OAuth 公共客户端（仅全局管理员）。", annotations(true, false, true, false), func(ctx context.Context, in pageInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			if !validPage(in) {
				return nil, toolError("INVALID_ARGUMENT", "分页参数无效")
			}
			out, err := s.services.OAuthAdmin.ListClients(ctx, s.principal, in.Limit, in.Cursor)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_oauth_client_register", "登记预注册的 OAuth 公共客户端（仅全局管理员）。", annotations(false, false, false, false), func(ctx context.Context, in oauthClientRegisterInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			out, err := s.services.OAuthAdmin.RegisterClientView(ctx, s.principal, oauth.ClientInput{
				ID: in.ClientID, Name: in.Name, RedirectURIs: in.RedirectURIs, Scopes: in.Scopes, Resources: in.Resources,
			})
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
		typedTool(server, "platform_oauth_client_set_active", "启用或停用 OAuth 客户端（停用即撤销其既有授权，仅全局管理员）。", annotations(false, true, true, false), func(ctx context.Context, in oauthClientActiveInput) (any, *sdk.CallToolResult) {
			if err := s.checkAuth(); err != nil {
				return nil, err
			}
			out, err := s.services.OAuthAdmin.SetClientActiveView(ctx, s.principal, in.ClientID, in.Active)
			if err != nil {
				return nil, failure(err)
			}
			return out, nil
		})
	}
}
