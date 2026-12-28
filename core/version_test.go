package core

import (
	"runtime/debug"
	"testing"
)

func TestBuildVersion(t *testing.T) {
	const pseudo = "v0.0.0-20261117142958-f076f4916b2a"
	const rev = "18bdb38e671bba4f2809302bf7766555ec8b804e"

	build := func(path, version string, settings ...debug.BuildSetting) *debug.BuildInfo {
		return &debug.BuildInfo{
			Main:     debug.Module{Path: path, Version: version},
			Settings: settings,
		}
	}
	vcs := func(modified string) []debug.BuildSetting {
		return []debug.BuildSetting{
			{Key: "vcs.revision", Value: rev},
			{Key: "vcs.modified", Value: modified},
		}
	}

	for _, tc := range []struct {
		name  string
		stamp string
		info  *debug.BuildInfo
		want  string
	}{
		{"stamped", "v1-2-gabc", build(modulePath, pseudo, vcs("false")...), "v1-2-gabc"},
		{"go install", "", build(modulePath, pseudo), pseudo},
		{"repository build", "", build(modulePath, pseudo, vcs("false")...), "18bdb38e"},
		{"dirty tree", "", build(modulePath, pseudo+"+dirty", vcs("true")...), "18bdb38e-dirty"},
		{"no VCS info", "", build(modulePath, "(devel)"), "unknown"},
		{"no build info", "", nil, "unknown"},
		{"another main module", "", build("example.com/app", pseudo, vcs("false")...), "unknown"},
		{"another main module, stamped", pseudo, build("example.com/app", "(devel)"), pseudo},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildVersion(tc.stamp, tc.info); got != tc.want {
				t.Fatalf("buildVersion = %q, want %q", got, tc.want)
			}
		})
	}
}
