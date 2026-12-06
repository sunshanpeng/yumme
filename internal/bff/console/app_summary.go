// Package console 提供控制面 Web 控制台所需的跨领域只读聚合编排（BFF 层）。
// 仅做批量读取、字段装配与按能力裁剪，不写入业务状态、不跨域直查数据表。
package console

import (
	"context"
	"slices"
	"time"

	platformv1 "github.com/sunshanpeng/yumme/gen/go/platform/v1"
	"github.com/sunshanpeng/yumme/internal/domains/application"
	"github.com/sunshanpeng/yumme/internal/domains/deployment"
	"github.com/sunshanpeng/yumme/internal/domains/runtimeconfig"
)

type ConfigSummaryReader interface {
	LatestSummaries(ctx context.Context, workspaceID string, appIDs []string) (map[string]runtimeconfig.Summary, error)
}

type DeploymentSummaryReader interface {
	BatchRuntimeStatuses(ctx context.Context, workspaceID string, appIDs []string) (map[string]deployment.RuntimeSummary, error)
}

type DomainBaseReader interface {
	CurrentBaseDomain(ctx context.Context) (string, error)
}

// AppSummaryProvider 批量聚合应用列表与详情页所需的运行配置及运行观察摘要。
type AppSummaryProvider struct {
	Configs     ConfigSummaryReader
	Deployments DeploymentSummaryReader
	Inventory   DomainBaseReader
}

func NewAppSummaryProvider(configs ConfigSummaryReader, deployments DeploymentSummaryReader, inv DomainBaseReader) *AppSummaryProvider {
	return &AppSummaryProvider{Configs: configs, Deployments: deployments, Inventory: inv}
}

// EnrichApplications 按每项应用的 capabilities 批量聚合只读摘要，严守授权边界不泄露无权查看字段。
func (p *AppSummaryProvider) EnrichApplications(ctx context.Context, workspaceID string, apps []application.View) (map[string]*platformv1.ApplicationRuntimeSummary, error) {
	result := make(map[string]*platformv1.ApplicationRuntimeSummary, len(apps))
	if len(apps) == 0 {
		return result, nil
	}
	configIDs := make([]string, 0, len(apps))
	runtimeIDs := make([]string, 0, len(apps))
	for _, app := range apps {
		if slices.Contains(app.Capabilities, "config:read") {
			configIDs = append(configIDs, app.ID)
		}
		if slices.Contains(app.Capabilities, "runtime:read") {
			runtimeIDs = append(runtimeIDs, app.ID)
		}
	}
	var (
		configs    map[string]runtimeconfig.Summary
		runtimes   map[string]deployment.RuntimeSummary
		baseDomain string
		err        error
	)
	if len(configIDs) > 0 && p.Configs != nil {
		configs, err = p.Configs.LatestSummaries(ctx, workspaceID, configIDs)
		if err != nil {
			return nil, err
		}
	}
	if len(configIDs) > 0 && p.Inventory != nil {
		baseDomain, err = p.Inventory.CurrentBaseDomain(ctx)
		if err != nil {
			return nil, err
		}
	}
	if len(runtimeIDs) > 0 && p.Deployments != nil {
		runtimes, err = p.Deployments.BatchRuntimeStatuses(ctx, workspaceID, runtimeIDs)
		if err != nil {
			return nil, err
		}
	}
	for _, app := range apps {
		canConfig := slices.Contains(app.Capabilities, "config:read")
		canRuntime := slices.Contains(app.Capabilities, "runtime:read")
		if !canConfig && !canRuntime {
			continue
		}
		summary := &platformv1.ApplicationRuntimeSummary{}
		if canConfig {
			if cfg, ok := configs[app.ID]; ok {
				summary.RuntimeType = cfg.Type
				summary.LatestConfigRevision = cfg.Revision
				summary.LatestConfigConfirmed = cfg.Confirmed
			}
			// 仅 HTTP 或尚未确定形态（默认 HTTP）的应用拼接平台默认地址，后台进程不暴露业务 HTTP 入口。
			if baseDomain != "" && app.AddressSuffix != "" && summary.RuntimeType != "WORKER" {
				summary.DefaultDomain = app.Name + "-" + app.AddressSuffix + "." + baseDomain
			}
		}
		if canRuntime {
			if rt, ok := runtimes[app.ID]; ok {
				summary.ObservedState = rt.ObservedState
				summary.DesiredState = rt.DesiredState
				summary.ServingReleaseId = rt.ServingReleaseID
				summary.ServingConfigRevision = rt.ServingConfigRevision
				summary.Generation = rt.Generation
				summary.ObservedGeneration = rt.ObservedGeneration
				if rt.LastObservedAt != nil && !rt.LastObservedAt.IsZero() {
					summary.LastObservedAt = rt.LastObservedAt.UTC().Format(time.RFC3339Nano)
				}
			} else {
				summary.ObservedState = "NOT_DEPLOYED"
			}
		}
		result[app.ID] = summary
	}
	return result, nil
}
