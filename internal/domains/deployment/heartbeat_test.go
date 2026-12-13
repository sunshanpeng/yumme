package deployment

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestHTTPMonitoringHeartbeatKeepsRunningForSamePod 验证 HTTP 应用监控心跳修复：
// 同一 Pod 的周期心跳保持 RUNNING 并只刷新观察时间（90 秒 MarkStale 不再误报
// 状态未知）；Pod 替换后仍必须回落 UNKNOWN，等新 Pod 的入口探测重新确认。
func TestHTTPMonitoringHeartbeatKeepsRunningForSamePod(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	r := create(t, e, "one")
	finishHTTP(t, e, r)
	before := status(t, e)
	if before.ObservedState != "RUNNING" {
		t.Fatalf("前置状态错误: %#v", before)
	}

	// 同 Pod 心跳：保持 RUNNING，仅刷新观察时间戳。
	heartbeat := readyEvent(r, 2)
	heartbeat.CollectedAt = time.Now().UTC()
	if _, err := e.service.ApplyObservation(ctx, e.worker, heartbeat); err != nil {
		t.Fatal(err)
	}
	if v := status(t, e); v.ObservedState != "RUNNING" || v.ServingReleaseID != r.Release.ID {
		t.Fatalf("同 Pod 心跳丢失运行状态: %#v", v)
	}
	if v := status(t, e); v.LastObservedAt == nil || !v.LastObservedAt.After(*before.LastObservedAt) {
		t.Fatalf("同 Pod 心跳未刷新观察时间: %#v", v)
	}

	// Pod 替换：新 Pod 不能沿用旧入口成功，必须回落 UNKNOWN 等待重新探测。
	replacement := readyEvent(r, 3)
	replacement.PodUID = "replacement-pod"
	replacement.CollectedAt = time.Now().UTC()
	if _, err := e.service.ApplyObservation(ctx, e.worker, replacement); err != nil {
		t.Fatal(err)
	}
	if v := status(t, e); v.ObservedState != Unknown || v.ServingReleaseID != r.Release.ID {
		t.Fatalf("新 Pod 未回落 UNKNOWN: %#v", v)
	}

	// 替换 Pod 的重复心跳在重新探测前仍是 UNKNOWN（非 RUNNING 不得沿用）。
	repeat := readyEvent(r, 4)
	repeat.PodUID = "replacement-pod"
	repeat.CollectedAt = time.Now().UTC()
	if _, err := e.service.ApplyObservation(ctx, e.worker, repeat); err != nil {
		t.Fatal(err)
	}
	if v := status(t, e); v.ObservedState != Unknown {
		t.Fatalf("未重新探测却恢复 RUNNING: %#v", v)
	}

	// 新 Pod 的入口证据补齐后恢复 RUNNING；随后同 Pod 心跳保持 RUNNING。
	if err := e.service.ApplyProbe(ctx, ProbeEvidence{WorkspaceID: "201", ApplicationID: "301", OperationID: r.Operation.ID, Generation: r.Operation.Generation, Domain: r.Release.Domains[0], Path: "/health", PodUID: "replacement-pod", TLSVerified: true, Healthy: true, ObservedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if v := status(t, e); v.ObservedState != "RUNNING" {
		t.Fatalf("新 Pod 入口证据未恢复运行: %#v", v)
	}
	afterProbe := readyEvent(r, 5)
	afterProbe.PodUID = "replacement-pod"
	afterProbe.CollectedAt = time.Now().UTC()
	if _, err := e.service.ApplyObservation(ctx, e.worker, afterProbe); err != nil {
		t.Fatal(err)
	}
	if v := status(t, e); v.ObservedState != "RUNNING" || v.ServingReleaseID != r.Release.ID {
		t.Fatalf("重探后同 Pod 心跳丢失运行状态: %#v", v)
	}

	// 非 RUNNING（UNHEALTHY）的同一 Pod 心跳同样回落 UNKNOWN 等待重新探测。
	unhealthy := readyEvent(r, 6)
	unhealthy.PodUID = "replacement-pod"
	unhealthy.ReadyReplicas = 0
	unhealthy.CollectedAt = time.Now().UTC()
	if _, err := e.service.ApplyObservation(ctx, e.worker, unhealthy); err != nil {
		t.Fatal(err)
	}
	if v := status(t, e); v.ObservedState != "UNHEALTHY" {
		t.Fatalf("副本不健康未标记: %#v", v)
	}
	recovered := readyEvent(r, 7)
	recovered.PodUID = "replacement-pod"
	recovered.CollectedAt = time.Now().UTC()
	if _, err := e.service.ApplyObservation(ctx, e.worker, recovered); err != nil {
		t.Fatal(err)
	}
	if v := status(t, e); v.ObservedState != Unknown {
		t.Fatalf("UNHEALTHY 恢复后未要求重新探测: %#v", v)
	}
	if err := e.service.ApplyProbe(ctx, ProbeEvidence{WorkspaceID: "201", ApplicationID: "301", OperationID: r.Operation.ID, Generation: r.Operation.Generation, Domain: r.Release.Domains[0], Path: "/health", PodUID: "replacement-pod", TLSVerified: true, Healthy: true, ObservedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if v := status(t, e); v.ObservedState != "RUNNING" {
		t.Fatalf("重新探测后未恢复运行: %#v", v)
	}
}

// TestSequenceConflictErrorCarriesExpectedNextSeq 验证序号冲突错误：包装
// ErrSequence（errors.Is 兼容既有调用方）并携带控制面期望的下一个序号。
func TestSequenceConflictErrorCarriesExpectedNextSeq(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	r := create(t, e, "one")
	if _, err := e.service.ApplyObservation(ctx, e.worker, readyEvent(r, 1)); err != nil {
		t.Fatal(err)
	}

	// 观察断号（跳过 seq 2）：报告 2。
	_, err := e.service.ApplyObservation(ctx, e.worker, readyEvent(r, 3))
	var conflict *SequenceConflictError
	if !errors.As(err, &conflict) || conflict.ExpectedNextSeq != 2 || !errors.Is(err, ErrSequence) {
		t.Fatalf("观察断号错误 = %v, want SequenceConflictError{2} wrapping ErrSequence", err)
	}

	// 同 seq 内容冲突：报告 3。
	if _, err := e.service.ApplyObservation(ctx, e.worker, readyEvent(r, 2)); err != nil {
		t.Fatal(err)
	}
	tampered := readyEvent(r, 2)
	tampered.Kind = "LOST"
	_, err = e.service.ApplyObservation(ctx, e.worker, tampered)
	if !errors.As(err, &conflict) || conflict.ExpectedNextSeq != 3 || !errors.Is(err, ErrSequence) {
		t.Fatalf("观察内容冲突错误 = %v, want SequenceConflictError{3} wrapping ErrSequence", err)
	}

	// 运行日志流：断号与同 seq 内容冲突都报告流内下一个序号。
	logIn := func(seq int64, content string) (Ack, error) {
		return e.service.ApplyRuntimeLog(ctx, e.worker, RuntimeLogInput{WorkspaceID: "201", ApplicationID: "301", ReleaseID: r.Release.ID, Generation: r.Operation.Generation, PodUID: "pod-logs", Container: "app", Seq: seq, Content: []byte(content)})
	}
	if _, err := logIn(1, "first"); err != nil {
		t.Fatal(err)
	}
	_, err = logIn(3, "third")
	if !errors.As(err, &conflict) || conflict.ExpectedNextSeq != 2 || !errors.Is(err, ErrSequence) {
		t.Fatalf("日志断号错误 = %v, want SequenceConflictError{2} wrapping ErrSequence", err)
	}
	_, err = logIn(1, "tampered")
	if !errors.As(err, &conflict) || conflict.ExpectedNextSeq != 2 || !errors.Is(err, ErrSequence) {
		t.Fatalf("日志内容冲突错误 = %v, want SequenceConflictError{2} wrapping ErrSequence", err)
	}

	// 同键同内容重放仍幂等。
	if ack, err := logIn(1, "first"); err != nil || !ack.Duplicate {
		t.Fatalf("日志重放不幂等: %#v %v", ack, err)
	}
}
