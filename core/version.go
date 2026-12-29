package core

import "runtime/debug"

// modulePath is astrald's module path in go.mod.
const modulePath = "github.com/astralp2p/astrald"

// Version is the astrald build, stamped at link time:
//
//	go build -ldflags "-X github.com/astralp2p/astrald/core.Version=<version>"
//
// It is empty in an unstamped build; BuildVersion returns the version of either.
//
// why: a var, because -X sets package-level string variables only.
var Version string

// BuildVersion returns the version of the running astrald build: the stamped
// Version, else the VCS revision the binary was built from, else the module
// version `go install` resolved, else "unknown".
func BuildVersion() string {
	info, _ := debug.ReadBuildInfo()
	return buildVersion(Version, info)
}

// buildVersion returns the version of a build stamped with stamp and described
// by info. A nil info is a build without build info.
func buildVersion(stamp string, info *debug.BuildInfo) string {
	if stamp != "" {
		return stamp
	}

	// why: in a program that imports astrald, Main and the VCS settings describe
	// that program, not astrald.
	if info == nil || info.Main.Path != modulePath {
		return "unknown"
	}

	// why before the module version: a repository build carries both, and its
	// module version is a pseudo-version Go derives from the revision.
	if rev := vcsRevision(info.Settings); rev != "" {
		return rev
	}

	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	return "unknown"
}

// vcsRevision returns the first 8 characters of the VCS revision in settings,
// followed by "-dirty" when the tree was modified, or "" without a revision.
func vcsRevision(settings []debug.BuildSetting) string {
	var rev, dirty string
	for _, s := range settings {
		switch {
		case s.Key == "vcs.revision":
			rev = s.Value[:min(8, len(s.Value))]
		case s.Key == "vcs.modified" && s.Value == "true":
			dirty = "-dirty"
		}
	}
	if rev == "" {
		return ""
	}
	return rev + dirty
}
