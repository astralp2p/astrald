package main

import (
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// note: argsSetCommandLine gives parseArgs a fresh flag set and os.Args, restored after the test.
// why: parseArgs registers its flags on the process-global flag.CommandLine, which panics on a second registration.
func argsSetCommandLine(t *testing.T, args ...string) {
	t.Helper()
	prevSet, prevArgs := flag.CommandLine, os.Args
	t.Cleanup(func() { flag.CommandLine, os.Args = prevSet, prevArgs })
	flag.CommandLine = flag.NewFlagSet("astrald", flag.ContinueOnError)
	os.Args = append([]string{"astrald"}, args...)
}

func TestParseArgsRelativeRootJoinsWorkingDir(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	argsSetCommandLine(t, "-root", "rel")

	args, err := parseArgs()
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if want := filepath.Join(dir, "rel"); args.Root != want {
		t.Fatalf("Root = %q, want %q", args.Root, want)
	}
	if args.Ghost || args.Version {
		t.Fatalf("Ghost, Version = %v, %v, want false, false", args.Ghost, args.Version)
	}
}

func TestParseArgsGhostAndVersion(t *testing.T) {
	argsSetCommandLine(t, "-g", "-v")

	args, err := parseArgs()
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if !args.Ghost || !args.Version || args.Root != "" {
		t.Fatalf("parseArgs = %+v, want Ghost and Version true, Root empty", *args)
	}
}

func TestParseArgsRootHomeWithoutHome(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("os.UserHomeDir reads $HOME on Linux")
	}
	t.Setenv("HOME", "")
	argsSetCommandLine(t, "-root", "~/node")

	args, err := parseArgs()
	if err == nil || !strings.HasPrefix(err.Error(), "-root: ") {
		t.Fatalf("parseArgs = (%v, %v), want an error prefixed with -root", args, err)
	}
}

func TestNodeRootsUnderRoot(t *testing.T) {
	cfg, data, err := nodeRoots("/n")
	if err != nil || cfg != "/n/config" || data != "/n/data" {
		t.Fatalf("nodeRoots(/n) = (%q, %q, %v), want (/n/config, /n/data, nil)", cfg, data, err)
	}
}

func TestNodeRootsIgnoreRelativeXDG(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG directories apply on Linux")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "relcfg")
	t.Setenv("XDG_DATA_HOME", "reldata")

	cfg, data, err := nodeRoots("")
	if err != nil {
		t.Fatalf("nodeRoots: %v", err)
	}
	if want := filepath.Join(home, ".config", nodeDirName); cfg != want {
		t.Errorf("config root = %q, want %q", cfg, want)
	}
	if want := filepath.Join(home, ".local", "share", nodeDirName); data != want {
		t.Errorf("data root = %q, want %q", data, want)
	}
}

func TestNodeRootsUseAbsoluteXDG(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG directories apply on Linux")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "/x/cfg")
	t.Setenv("XDG_DATA_HOME", "/x/data")

	cfg, data, err := nodeRoots("")
	if err != nil || cfg != "/x/cfg/astrald" || data != "/x/data/astrald" {
		t.Fatalf("nodeRoots = (%q, %q, %v), want (/x/cfg/astrald, /x/data/astrald, nil)", cfg, data, err)
	}
}

func TestNodeRootsWithoutAbsoluteHome(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG directories apply on Linux")
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")

	for _, home := range []string{"", "relhome"} {
		t.Setenv("HOME", home)
		_, _, err := nodeRoots("")
		if err == nil || !strings.Contains(err.Error(), "$XDG_CONFIG_HOME nor $HOME") {
			t.Errorf("nodeRoots with HOME=%q error = %v, want one naming $XDG_CONFIG_HOME and $HOME", home, err)
		}
	}
}

func TestNodeRootsDataDirWithoutAbsoluteHome(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG directories apply on Linux")
	}
	t.Setenv("XDG_CONFIG_HOME", "/abs")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "rel")

	_, _, err := nodeRoots("")
	if err == nil || !strings.Contains(err.Error(), "$XDG_DATA_HOME nor $HOME") {
		t.Fatalf("nodeRoots error = %v, want one naming $XDG_DATA_HOME and $HOME", err)
	}
}
