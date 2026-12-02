package oauth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func convergenceEnv(t *testing.T, lookup ApplicationLookup) (*environment, *Service) {
	t.Helper()
	e := setup(t)
	service, err := NewService(e.db, e.access, e.identity, Config{PublicBaseURL: baseURL, HMACSecret: bytes.Repeat([]byte{7}, 32), Applications: lookup})
	if err != nil {
		t.Fatal(err)
	}
	return e, service
}

func seedCIMDClient(t *testing.T, e *environment, clientID string, resources []string, active bool) clientRecord {
	t.Helper()
	record := clientRecord{ClientID: clientID, Name: "CIMD 探针", Source: "cimd-unverified-publisher", RedirectURIs: []string{callbackURL}, Scopes: []string{"application:read"}, Resources: resources, Active: active}
	if err := e.db.Create(&record).Error; err != nil {
		t.Fatal(err)
	}
	return record
}

func clientResources(t *testing.T, e *environment, clientID string) []string {
	t.Helper()
	var record clientRecord
	if err := e.db.First(&record, "client_id = ?", clientID).Error; err != nil {
		t.Fatal(err)
	}
	return record.Resources
}

// CIMD 未验证发布者客户端的资源追加必须校验目标应用存在并收敛数组上限：
// 授权端点匿名可达，否则 anonymous 写路径可无界追加悬空引用（db-modeling §2）。
func TestEnsureClientAppendValidatesApplicationAndCaps(t *testing.T) {
	exists := func(ctx context.Context, id int64) (bool, error) { return id == 31, nil }
	e, service := convergenceEnv(t, existsFunc(exists))
	ctx := context.Background()
	clientID := "https://publisher.example/client"
	seedCIMDClient(t, e, clientID, []string{baseURL + "/mcp/apps/31"}, true)

	// 已包含的资源幂等返回，不重复追加。
	if err := service.ensureClient(ctx, clientID, baseURL+"/mcp/apps/31"); err != nil {
		t.Fatalf("已含资源=%v", err)
	}
	if got := clientResources(t, e, clientID); len(got) != 1 {
		t.Fatalf("幂等追加后资源=%v", got)
	}
	// 目标应用不存在：拒绝追加，数组不变。
	if err := service.ensureClient(ctx, clientID, baseURL+"/mcp/apps/999"); !errors.Is(err, ErrClient) {
		t.Fatalf("不存在应用=%v", err)
	}
	if got := clientResources(t, e, clientID); len(got) != 1 {
		t.Fatalf("拒绝后资源=%v", got)
	}
	// 合法新资源正常追加（实例 API 资源不走应用存在性查询）。
	if err := service.ensureClient(ctx, clientID, baseURL+"/api"); err != nil {
		t.Fatalf("追加合法资源=%v", err)
	}
	if got := clientResources(t, e, clientID); len(got) != 2 {
		t.Fatalf("追加后资源=%v", got)
	}
}

// ApplicationLookup 是命名断言用的小包装，保证接口形态可注入。
type existsFunc func(ctx context.Context, id int64) (bool, error)

func (f existsFunc) ExistsByID(ctx context.Context, id int64) (bool, error) { return f(ctx, id) }

// 达到资源上限后继续追加必须拒绝；未注入 ApplicationLookup（测试形态）时退回
// 纯格式校验，行为不回退。
func TestEnsureClientAppendRejectsBeyondCap(t *testing.T) {
	e, service := convergenceEnv(t, existsFunc(func(ctx context.Context, _ int64) (bool, error) { return true, nil }))
	ctx := context.Background()
	clientID := "https://cap.example/client"
	flooded := make([]string, 0, maxClientResources)
	for i := 0; i < maxClientResources; i++ {
		flooded = append(flooded, fmt.Sprintf("%s/mcp/apps/%d", baseURL, 1000+i))
	}
	seedCIMDClient(t, e, clientID, flooded, true)
	if err := service.ensureClient(ctx, clientID, baseURL+"/mcp/apps/31"); !errors.Is(err, ErrClient) {
		t.Fatalf("超上限追加=%v", err)
	}
	if got := clientResources(t, e, clientID); len(got) != maxClientResources {
		t.Fatalf("超上限后资源数=%d", len(got))
	}
	// 未注入 lookup（测试形态）：上限照常生效，但未满额客户端按格式校验追加成功。
	plain, err := NewService(e.db, e.access, e.identity, Config{PublicBaseURL: baseURL, HMACSecret: bytes.Repeat([]byte{7}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	fresh := seedCIMDClient(t, e, "https://plain.example/client", []string{baseURL + "/api"}, true)
	if err := plain.ensureClient(ctx, fresh.ClientID, baseURL+"/mcp/apps/31"); err != nil {
		t.Fatalf("无 lookup 追加=%v", err)
	}
	if got := clientResources(t, e, fresh.ClientID); len(got) != 2 {
		t.Fatalf("无 lookup 追加后资源数=%d", len(got))
	}
}

// 保留期收敛：仅删除激活、无任何授权记录且超过保留期的 CIMD 未验证发布者客户端；
// 有授权、未到期、非 CIMD 来源、被停用的行全部保留。
func TestCleanupExpiredRequestsConvergesUngrantedCIMDClients(t *testing.T) {
	e, service := convergenceEnv(t, nil)
	ctx := context.Background()
	stale := time.Now().Add(-25 * time.Hour)
	oldUngranted := seedCIMDClient(t, e, "https://stale.example/client", []string{baseURL + "/mcp/apps/31"}, true)
	oldGranted := seedCIMDClient(t, e, "https://granted.example/client", []string{baseURL + "/mcp/apps/31"}, true)
	recent := seedCIMDClient(t, e, "https://recent.example/client", []string{baseURL + "/mcp/apps/31"}, true)
	inactive := seedCIMDClient(t, e, "https://inactive.example/client", []string{baseURL + "/mcp/apps/31"}, false)
	preRegistered := clientRecord{ClientID: "pre-registered-probe", Name: "预登记", Source: "pre-registered", RedirectURIs: []string{callbackURL}, Scopes: []string{"application:read"}, Resources: []string{baseURL + "/api"}, Active: true}
	if err := e.db.Create(&preRegistered).Error; err != nil {
		t.Fatal(err)
	}
	for _, record := range []clientRecord{oldUngranted, oldGranted, inactive} {
		if err := e.db.Model(&clientRecord{}).Where("id = ?", record.ID).UpdateColumn("created_at", stale).Error; err != nil {
			t.Fatal(err)
		}
	}
	grant := grantRecord{UserID: 11, ClientID: oldGranted.ID, Resource: baseURL + "/mcp/apps/31", ApplicationIDs: []int64{31}, Scopes: []string{"application:read"}, AuthVersion: 1, ExpiresAt: time.Now().Add(24 * time.Hour), CreatedAt: time.Now()}
	if err := e.db.Create(&grant).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.CleanupExpiredRequests(ctx, 100); err != nil {
		t.Fatal(err)
	}
	var alive []clientRecord
	if err := e.db.Where("client_id IN ?", []string{oldUngranted.ClientID, oldGranted.ClientID, recent.ClientID, inactive.ClientID, preRegistered.ClientID}).Find(&alive).Error; err != nil {
		t.Fatal(err)
	}
	survived := map[string]bool{}
	for _, record := range alive {
		survived[record.ClientID] = true
	}
	if survived[oldUngranted.ClientID] {
		t.Fatal("过期无授权 CIMD 客户端应被清理")
	}
	for _, keep := range []string{oldGranted.ClientID, recent.ClientID, inactive.ClientID, preRegistered.ClientID} {
		if !survived[keep] {
			t.Fatalf("%s 不应被清理", keep)
		}
	}
}
