package source

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sunshanpeng/yumme/internal/domains/authorization"
)

func TestListSnapshotsOrderPaginationAndReadyFilter(t *testing.T) {
	env := setup(t)
	ctx := context.Background()
	makeSnap := func() Snapshot {
		upload := env.create(t)
		if _, err := env.service.PutUpload(ctx, env.developer, sourceSpaceID, sourceAppID, upload.ID, bytes.NewReader(env.data)); err != nil {
			t.Fatal(err)
		}
		snap, err := env.service.CompleteUpload(ctx, env.developer, sourceSpaceID, sourceAppID, upload.ID)
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	first := makeSnap()
	time.Sleep(5 * time.Millisecond)
	second := makeSnap()
	// 将第一条快照设为已过期（同时满足 expires_at > created_at 约束），验证 readyOnly 过滤与未过滤全量返回。
	now := time.Now()
	if err := env.db.Table("source_snapshots").Where("id = ?", first.ID).Updates(map[string]any{"created_at": now.Add(-2 * time.Hour), "expires_at": now.Add(-time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}

	page1, err := env.service.ListSnapshots(ctx, env.developer, sourceSpaceID, sourceAppID, 1, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(page1.Items) != 1 || page1.Items[0].ID != second.ID || page1.NextCursor == "" {
		t.Fatalf("第一页应返回最新快照并含游标: %+v", page1)
	}
	if len(page1.Items[0].Entries) != 0 {
		t.Fatalf("列表接口不应返回完整条目树，当前=%d", len(page1.Items[0].Entries))
	}
	page2, err := env.service.ListSnapshots(ctx, env.developer, sourceSpaceID, sourceAppID, 1, page1.NextCursor, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Items) != 1 || page2.Items[0].ID != first.ID || page2.Items[0].State != StateExpired {
		t.Fatalf("第二页应返回已过期旧快照: %+v", page2)
	}

	readyOnly, err := env.service.ListSnapshots(ctx, env.developer, sourceSpaceID, sourceAppID, 10, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(readyOnly.Items) != 1 || readyOnly.Items[0].ID != second.ID {
		t.Fatalf("readyOnly 应过滤掉已过期快照: %+v", readyOnly.Items)
	}

	// viewer 与跨应用无权访问必须拒绝。
	if _, err := env.service.ListSnapshots(ctx, env.viewer, sourceSpaceID, sourceAppID, 10, "", false); !errors.Is(err, authorization.ErrDenied) && !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("查看者不应允许读取源码快照列表，err=%v", err)
	}
	if _, err := env.service.ListSnapshots(ctx, env.developer, sourceSpaceID, sourceSecondAppID, 10, "", false); !errors.Is(err, authorization.ErrDenied) && !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("未授权应用不应允许读取快照列表，err=%v", err)
	}
}
