package console

import (
	"context"
	"testing"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/application"
	"github.com/sunshanpeng/yumme/internal/domains/deployment"
	"github.com/sunshanpeng/yumme/internal/domains/runtimeconfig"
)

type stubConfigs map[string]runtimeconfig.Summary

func (s stubConfigs) LatestSummaries(_ context.Context, _ string, appIDs []string) (map[string]runtimeconfig.Summary, error) {
	out := make(map[string]runtimeconfig.Summary, len(appIDs))
	for _, id := range appIDs {
		if v, ok := s[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

type stubDeployments map[string]deployment.RuntimeSummary

func (s stubDeployments) BatchRuntimeStatuses(_ context.Context, _ string, appIDs []string) (map[string]deployment.RuntimeSummary, error) {
	out := make(map[string]deployment.RuntimeSummary, len(appIDs))
	for _, id := range appIDs {
		if v, ok := s[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

type stubDomain string

func (s stubDomain) CurrentBaseDomain(_ context.Context) (string, error) { return string(s), nil }

func TestEnrichApplicationsCapabilityClipping(t *testing.T) {
	now := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	provider := NewAppSummaryProvider(
		stubConfigs{
			"1": {Revision: 3, Confirmed: true, Type: "HTTP"},
			"2": {Revision: 1, Confirmed: false, Type: "WORKER"},
			"3": {Revision: 2, Confirmed: true, Type: "HTTP"},
		},
		stubDeployments{
			"1": {ObservedState: "RUNNING", DesiredState: "RUN", ServingReleaseID: "rel_1", ServingConfigRevision: 2, Generation: 4, ObservedGeneration: 4, LastObservedAt: &now},
			"2": {ObservedState: "STOPPED", DesiredState: "STOP", Generation: 1, ObservedGeneration: 1},
		},
		stubDomain("apps.example.com"),
	)
	apps := []application.View{
		{ID: "1", WorkspaceID: "10", Name: "api", AddressSuffix: "a1b2c3", Capabilities: []string{"config:read", "runtime:read"}},
		{ID: "2", WorkspaceID: "10", Name: "worker", AddressSuffix: "d4e5f6", Capabilities: []string{"config:read"}},
		{ID: "3", WorkspaceID: "10", Name: "hidden", AddressSuffix: "g7h8i9", Capabilities: []string{"application:read"}},
	}
	got, err := provider.EnrichApplications(context.Background(), "10", apps)
	if err != nil {
		t.Fatal(err)
	}
	s1 := got["1"]
	if s1 == nil || s1.DefaultDomain != "api-a1b2c3.apps.example.com" || s1.ObservedState != "RUNNING" || s1.LatestConfigRevision != 3 || s1.ServingConfigRevision != 2 {
		t.Fatalf("全权限应用摘要不符合预期: %+v", s1)
	}
	s2 := got["2"]
	if s2 == nil || s2.RuntimeType != "WORKER" || s2.DefaultDomain != "" || s2.ObservedState != "" {
		t.Fatalf("仅 config:read 且 WORKER 的应用应隐藏域名与运行态: %+v", s2)
	}
	if _, ok := got["3"]; ok {
		t.Fatalf("无 config:read 与 runtime:read 能力的应用不应返回摘要")
	}
}
