// Package buildinfo 统一承载构建期通过 -ldflags 注入的版本、提交哈希与构建时间，
// 不依赖任何业务或基础设施包，供控制面、worker 与用户 CLI 共用。
package buildinfo

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// 以下包级变量在构建发行件时通过 -ldflags "-X .../buildinfo.Version=..." 注入。
var (
	Version   = "dev"
	Commit    = "none"
	BuildTime = "unknown"
)

// Snapshot 描述当前二进制的版本与构建元数据。
type Snapshot struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"build_time"`
	GoVersion string `json:"go_version"`
}

// Current 返回当前进程的版本快照；未通过 ldflags 注入时尝试从 Go BuildInfo 回填模块版本与 VCS 提交。
func Current() Snapshot {
	snap := Snapshot{
		Version:   strings.TrimSpace(Version),
		Commit:    strings.TrimSpace(Commit),
		BuildTime: strings.TrimSpace(BuildTime),
		GoVersion: runtime.Version(),
	}
	if snap.Version == "" {
		snap.Version = "dev"
	}
	if snap.Commit == "" {
		snap.Commit = "none"
	}
	if snap.BuildTime == "" {
		snap.BuildTime = "unknown"
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if snap.Version == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			snap.Version = info.Main.Version
		}
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				if snap.Commit == "none" && setting.Value != "" {
					if len(setting.Value) > 12 {
						snap.Commit = setting.Value[:12]
					} else {
						snap.Commit = setting.Value
					}
				}
			case "vcs.time":
				if snap.BuildTime == "unknown" && setting.Value != "" {
					snap.BuildTime = setting.Value
				}
			}
		}
	}
	return snap
}

// String 返回适用于 --version 与命令行展示的单行版本描述。
func String() string {
	s := Current()
	return fmt.Sprintf("%s (commit=%s, built=%s, %s)", s.Version, s.Commit, s.BuildTime, s.GoVersion)
}
