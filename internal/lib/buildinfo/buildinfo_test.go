package buildinfo

import (
	"strings"
	"testing"
)

func TestCurrentAndStringDefaults(t *testing.T) {
	origV, origC, origB := Version, Commit, BuildTime
	t.Cleanup(func() {
		Version, Commit, BuildTime = origV, origC, origB
	})

	Version = "v0.1.0-beta"
	Commit = "abc1234"
	BuildTime = "2026-12-06T09:00:00Z"

	snap := Current()
	if snap.Version != "v0.1.0-beta" || snap.Commit != "abc1234" || snap.BuildTime != "2026-12-06T09:00:00Z" || snap.GoVersion == "" {
		t.Fatalf("注入后快照不符合预期: %+v", snap)
	}
	text := String()
	if !strings.Contains(text, "v0.1.0-beta") || !strings.Contains(text, "commit=abc1234") {
		t.Fatalf("版本描述格式异常: %q", text)
	}

	Version = ""
	Commit = ""
	BuildTime = ""
	fallback := Current()
	if fallback.Version == "" || fallback.Commit == "" || fallback.BuildTime == "" {
		t.Fatalf("空值回退失败: %+v", fallback)
	}
}
