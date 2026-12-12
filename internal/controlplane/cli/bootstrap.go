package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/sunshanpeng/yumme/internal/domains/authorization"
	"github.com/sunshanpeng/yumme/internal/domains/enrollment"
	"github.com/sunshanpeng/yumme/internal/domains/identity"
	"github.com/sunshanpeng/yumme/internal/domains/inventory"
	"github.com/sunshanpeng/yumme/internal/domains/workspace"
	"github.com/sunshanpeng/yumme/internal/infra/store"
	"github.com/sunshanpeng/yumme/internal/lib/security"
	"gorm.io/gorm"
)

// BootstrapClusterInput 描述单机/集群全自动初始化的幂等参数。
type BootstrapClusterInput struct {
	DatabaseURL      string
	MasterKey        string
	WorkerCACert     string
	WorkerCAKey      string
	AdminUsername    string
	ClusterUID       string
	WorkerID         string
	NodeName         string
	QualificationID  string
	AppDomain        string
	RegistryName     string
	RegistryURL      string
	RegistryPrefix   string
	RegistryUsername string
	RegistryPassword string
	VerifyRegistry   bool
	WorkspaceSlug    string
	WorkspaceName    string
	BuildConcurrency int
	MaxApplications  int
}

// BootstrapClusterResult 是 bootstrap-cluster 输出给安装脚本的结构化结果。
type BootstrapClusterResult struct {
	NodeID            string `json:"nodeId"`
	WorkerID          string `json:"workerId"`
	QualificationID   string `json:"qualificationId"`
	RegistrationToken string `json:"registrationToken,omitempty"`
	RegistryID        string `json:"registryId,omitempty"`
	RegistryVerified  bool   `json:"registryVerified"`
	PolicyRevision    int64  `json:"policyRevision"`
	WorkspaceID       string `json:"workspaceId,omitempty"`
	WorkspaceSlug     string `json:"workspaceSlug,omitempty"`
}

// RunBootstrapCluster 幂等完成集群级节点、资格、注册码、输出仓库、平台策略与默认工作空间配额引导。
// 全部动作均以真实全局管理员身份调用正式领域服务执行，遵守加密与审计不变量。
func RunBootstrapCluster(ctx context.Context, in BootstrapClusterInput) (BootstrapClusterResult, error) {
	db, err := store.Open(ctx, in.DatabaseURL)
	if err != nil {
		return BootstrapClusterResult{}, err
	}
	defer store.Close(db)
	return runBootstrapClusterWithDB(ctx, db, in)
}

func runBootstrapClusterWithDB(ctx context.Context, db *gorm.DB, in BootstrapClusterInput) (BootstrapClusterResult, error) {
	if strings.TrimSpace(in.ClusterUID) == "" {
		return BootstrapClusterResult{}, errors.New("缺少必填参数 --cluster-uid")
	}
	if strings.TrimSpace(in.MasterKey) == "" {
		return BootstrapClusterResult{}, errors.New("缺少主密钥 MASTER_KEY / --master-key")
	}
	if strings.TrimSpace(in.WorkerCACert) == "" || strings.TrimSpace(in.WorkerCAKey) == "" {
		return BootstrapClusterResult{}, errors.New("缺少 worker CA 证书或私钥路径（--worker-ca-cert / --worker-ca-key）")
	}
	if in.AdminUsername == "" {
		in.AdminUsername = "admin"
	}
	if in.WorkerID == "" {
		in.WorkerID = "cluster-default"
	}
	if in.NodeName == "" {
		in.NodeName = "默认集群"
	}
	if in.QualificationID == "" {
		in.QualificationID = "all-in-one-" + in.ClusterUID
	}
	if in.RegistryName == "" {
		in.RegistryName = "内置私有仓库"
	}
	if in.RegistryPrefix == "" {
		in.RegistryPrefix = "yumme"
	}
	if in.BuildConcurrency <= 0 {
		in.BuildConcurrency = 1
	}
	if in.MaxApplications <= 0 {
		in.MaxApplications = 20
	}

	box, err := security.NewSecretBox(in.MasterKey)
	if err != nil {
		return BootstrapClusterResult{}, fmt.Errorf("主密钥无效: %w", err)
	}

	keys := store.NewWorkspaceKeyring(db, box)
	access, err := authorization.NewAccess(db)
	if err != nil {
		return BootstrapClusterResult{}, err
	}
	idSvc, err := identity.NewService(db, access)
	if err != nil {
		return BootstrapClusterResult{}, err
	}
	principal, err := idSvc.ResolveAdminPrincipal(ctx, in.AdminUsername)
	if err != nil {
		return BootstrapClusterResult{}, fmt.Errorf("解析管理员 %q 失败: %w", in.AdminUsername, err)
	}
	invSvc := inventory.NewService(db, access, box)
	enrollSvc, err := enrollment.NewService(db, access, enrollment.Config{
		CACertificatePath: in.WorkerCACert,
		CAPrivateKeyPath:  in.WorkerCAKey,
	})
	if err != nil {
		return BootstrapClusterResult{}, fmt.Errorf("初始化 worker 登记服务失败: %w", err)
	}
	wsSvc := workspace.NewService(db, access, keys)

	result := BootstrapClusterResult{
		WorkerID:        in.WorkerID,
		QualificationID: in.QualificationID,
	}

	// 1. 幂等确保集群执行节点存在。
	node, found, err := findNodeByWorkerID(ctx, invSvc, principal, in.WorkerID)
	if err != nil {
		return BootstrapClusterResult{}, err
	}
	if !found {
		node, err = invSvc.CreateNode(ctx, principal, inventory.NodeInput{
			Name:     in.NodeName,
			WorkerID: in.WorkerID,
			Capacity: 20,
		})
		if err != nil {
			return BootstrapClusterResult{}, fmt.Errorf("创建集群执行节点失败: %w", err)
		}
	}
	result.NodeID = node.ID

	// 2. 幂等确保集群级资格记录存在。
	qualExists, err := hasActiveQualification(ctx, invSvc, principal, node.ID, in.QualificationID)
	if err != nil {
		return BootstrapClusterResult{}, err
	}
	if !qualExists {
		if _, err := invSvc.RegisterQualification(ctx, principal, inventory.QualificationInput{
			NodeID:          node.ID,
			WorkerID:        in.WorkerID,
			ClusterNodeUID:  in.ClusterUID,
			OS:              "linux",
			Arch:            "amd64",
			QualificationID: in.QualificationID,
			Build:           true,
			Runtime:         true,
			Ingress:         true,
			Metrics:         true,
			Evidence: map[string]string{
				"mode":        "cluster-all-in-one",
				"cluster_uid": in.ClusterUID,
			},
		}); err != nil {
			return BootstrapClusterResult{}, fmt.Errorf("登记集群资格失败: %w", err)
		}
	}

	// 3. 尚未签发活跃证书时签发一次性注册码；已有活跃证书返回 ErrConflict 幂等跳过。
	reg, err := enrollSvc.CreateRegistration(ctx, principal, node.ID)
	if err == nil {
		result.RegistrationToken = reg.Token
	} else if !errors.Is(err, authorization.ErrConflict) {
		return BootstrapClusterResult{}, fmt.Errorf("签发 worker 注册码失败: %w", err)
	}

	// 4. 若提供输出仓库地址，则幂等创建并按需真实校验。
	if strings.TrimSpace(in.RegistryURL) != "" {
		regView, regFound, err := findRegistryByURL(ctx, invSvc, principal, in.RegistryURL)
		if err != nil {
			return BootstrapClusterResult{}, err
		}
		if !regFound {
			regView, err = invSvc.CreateRegistry(ctx, principal, inventory.RegistryInput{
				Name:             in.RegistryName,
				URL:              in.RegistryURL,
				RepositoryPrefix: in.RegistryPrefix,
				Username:         in.RegistryUsername,
				Password:         in.RegistryPassword,
			})
			if err != nil {
				return BootstrapClusterResult{}, fmt.Errorf("创建输出镜像仓库失败: %w", err)
			}
		}
		result.RegistryID = regView.ID
		result.RegistryVerified = regView.VerifiedAt != nil
		if in.VerifyRegistry && !result.RegistryVerified {
			verified, probe, ok, err := invSvc.VerifyRegistry(ctx, principal, regView.ID, regView.Revision, "")
			if err != nil {
				return BootstrapClusterResult{}, fmt.Errorf("校验输出镜像仓库失败: %w", err)
			}
			if !ok {
				return BootstrapClusterResult{}, fmt.Errorf("输出镜像仓库校验未通过: %s", probe.Message)
			}
			result.RegistryVerified = verified.VerifiedAt != nil
		}
	}

	// 5. 幂等确保默认平台策略已保存。
	policy, err := invSvc.GetPolicy(ctx, principal, 0)
	if err == nil {
		result.PolicyRevision = policy.Revision
	} else if errors.Is(err, authorization.ErrNotFound) {
		if result.RegistryID != "" && strings.TrimSpace(in.AppDomain) != "" {
			saved, err := invSvc.SavePolicy(ctx, principal, inventory.PolicyInput{
				BuildNodeID:         node.ID,
				RuntimeNodeID:       node.ID,
				RegistryID:          result.RegistryID,
				RepositoryPrefix:    in.RegistryPrefix,
				BaseDomain:          in.AppDomain,
				ResourceDefault:     inventory.Resources{CPUMillis: 100, MemoryMiB: 128},
				ResourceLimits:      inventory.Resources{CPUMillis: 1000, MemoryMiB: 1024},
				AutoRecoveryEnabled: true,
				ExpectedRevision:    0,
			})
			if err != nil {
				return BootstrapClusterResult{}, fmt.Errorf("保存默认平台策略失败: %w", err)
			}
			result.PolicyRevision = saved.Revision
		}
	} else {
		return BootstrapClusterResult{}, fmt.Errorf("读取平台策略失败: %w", err)
	}

	// 6. 幂等创建默认工作空间并分配集群执行额度。
	if slug := strings.TrimSpace(in.WorkspaceSlug); slug != "" {
		wsName := strings.TrimSpace(in.WorkspaceName)
		if wsName == "" {
			wsName = "默认工作空间"
		}
		ws, err := wsSvc.Get(ctx, principal, "", slug)
		if errors.Is(err, authorization.ErrNotFound) {
			ws, err = wsSvc.Create(ctx, principal, workspace.CreateInput{
				Name:        wsName,
				Slug:        slug,
				Description: "由单机 All-in-One 安装器自动创建的默认工作空间",
			})
		}
		if err != nil {
			return BootstrapClusterResult{}, fmt.Errorf("初始化默认工作空间失败: %w", err)
		}
		result.WorkspaceID = ws.ID
		result.WorkspaceSlug = ws.Slug

		if _, err := invSvc.GetAllocation(ctx, principal, ws.ID); errors.Is(err, authorization.ErrNotFound) {
			if _, err := invSvc.SetAllocation(ctx, principal, ws.ID, inventory.AllocationInput{
				AllowedNodeIDs:   []string{node.ID},
				MaxApplications:  in.MaxApplications,
				BuildConcurrency: in.BuildConcurrency,
				CPUMillis:        4000,
				MemoryMiB:        4096,
				ExpectedRevision: 0,
			}); err != nil {
				return BootstrapClusterResult{}, fmt.Errorf("分配默认工作空间执行额度失败: %w", err)
			}
		} else if err != nil {
			return BootstrapClusterResult{}, fmt.Errorf("读取工作空间分配失败: %w", err)
		}
	}

	return result, nil
}

func findNodeByWorkerID(ctx context.Context, svc *inventory.Service, p authorization.Principal, workerID string) (inventory.NodeView, bool, error) {
	cursor := ""
	for {
		page, err := svc.ListNodes(ctx, p, 100, cursor)
		if err != nil {
			return inventory.NodeView{}, false, err
		}
		for _, item := range page.Items {
			if item.WorkerID == workerID {
				return item, true, nil
			}
		}
		if page.NextCursor == "" {
			return inventory.NodeView{}, false, nil
		}
		cursor = page.NextCursor
	}
}

func hasActiveQualification(ctx context.Context, svc *inventory.Service, p authorization.Principal, nodeID, qualID string) (bool, error) {
	cursor := ""
	for {
		page, err := svc.ListQualifications(ctx, p, 100, cursor)
		if err != nil {
			return false, err
		}
		for _, item := range page.Items {
			if item.NodeID == nodeID && item.QualificationID == qualID && item.Status == "ACTIVE" {
				return true, nil
			}
		}
		if page.NextCursor == "" {
			return false, nil
		}
		cursor = page.NextCursor
	}
}

func findRegistryByURL(ctx context.Context, svc *inventory.Service, p authorization.Principal, targetURL string) (inventory.RegistryView, bool, error) {
	normalized := strings.TrimRight(strings.TrimSpace(targetURL), "/")
	cursor := ""
	for {
		page, err := svc.ListRegistries(ctx, p, 100, cursor)
		if err != nil {
			return inventory.RegistryView{}, false, err
		}
		for _, item := range page.Items {
			if strings.TrimRight(strings.TrimSpace(item.URL), "/") == normalized {
				return item, true, nil
			}
		}
		if page.NextCursor == "" {
			return inventory.RegistryView{}, false, nil
		}
		cursor = page.NextCursor
	}
}

func newBootstrapClusterCommand(config *viper.Viper) *cobra.Command {
	var in BootstrapClusterInput
	cmd := &cobra.Command{
		Use:   "bootstrap-cluster",
		Short: "幂等引导集群级执行节点、资格、注册码、输出仓库、平台策略与默认工作空间配额",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			in.DatabaseURL = config.GetString("database-url")
			if in.MasterKey == "" {
				in.MasterKey = config.GetString("master-key")
			}
			if in.MasterKey == "" {
				in.MasterKey = os.Getenv("MASTER_KEY")
			}
			if in.WorkerCACert == "" {
				in.WorkerCACert = config.GetString("worker-ca-cert")
			}
			if in.WorkerCACert == "" {
				in.WorkerCACert = os.Getenv("WORKER_CA_CERT")
			}
			if in.WorkerCAKey == "" {
				in.WorkerCAKey = config.GetString("worker-ca-key")
			}
			if in.WorkerCAKey == "" {
				in.WorkerCAKey = os.Getenv("WORKER_CA_KEY")
			}
			if in.RegistryPassword == "" {
				in.RegistryPassword = os.Getenv("REGISTRY_PASSWORD")
			}
			result, err := RunBootstrapCluster(cmd.Context(), in)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		},
	}
	cmd.Flags().StringVar(&in.MasterKey, "master-key", "", "主密钥（缺省读取配置文件或 MASTER_KEY 环境变量）")
	cmd.Flags().StringVar(&in.WorkerCACert, "worker-ca-cert", "", "worker CA 证书路径（缺省读取配置文件或环境变量）")
	cmd.Flags().StringVar(&in.WorkerCAKey, "worker-ca-key", "", "worker CA 私钥路径（缺省读取配置文件或环境变量）")
	cmd.Flags().StringVar(&in.AdminUsername, "admin-username", "admin", "已初始化的全局管理员用户名")
	cmd.Flags().StringVar(&in.ClusterUID, "cluster-uid", "", "目标 k3s 集群 kube-system 命名空间 UID（必填）")
	cmd.Flags().StringVar(&in.WorkerID, "worker-id", "cluster-default", "集群级 worker 标识")
	cmd.Flags().StringVar(&in.NodeName, "node-name", "默认集群", "集群执行节点显示名称")
	cmd.Flags().StringVar(&in.QualificationID, "qualification-id", "", "集群资格 ID（缺省为 all-in-one-<cluster-uid>）")
	cmd.Flags().StringVar(&in.AppDomain, "app-domain", "", "默认应用根域名（用于自动保存初始平台策略）")
	cmd.Flags().StringVar(&in.RegistryName, "registry-name", "内置私有仓库", "输出镜像仓库显示名称")
	cmd.Flags().StringVar(&in.RegistryURL, "registry-url", "", "可选输出镜像仓库 HTTPS 地址")
	cmd.Flags().StringVar(&in.RegistryPrefix, "registry-prefix", "yumme", "输出镜像仓库前缀")
	cmd.Flags().StringVar(&in.RegistryUsername, "registry-username", "", "输出镜像仓库用户名")
	cmd.Flags().StringVar(&in.RegistryPassword, "registry-password", "", "输出镜像仓库密码（推荐通过环境变量传入或仅在本机引导使用）")
	cmd.Flags().BoolVar(&in.VerifyRegistry, "verify-registry", true, "是否真实网络探测并验证输出镜像仓库")
	cmd.Flags().StringVar(&in.WorkspaceSlug, "workspace-slug", "main", "默认工作空间标识（留空跳过创建）")
	cmd.Flags().StringVar(&in.WorkspaceName, "workspace-name", "默认工作空间", "默认工作空间显示名称")
	cmd.Flags().IntVar(&in.BuildConcurrency, "build-concurrency", 1, "默认工作空间最大并发构建数（2C4G 建议为 1）")
	cmd.Flags().IntVar(&in.MaxApplications, "max-applications", 20, "默认工作空间最大应用数")
	_ = cmd.MarkFlagRequired("cluster-uid")
	return cmd
}
