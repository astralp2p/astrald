package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/debug"
	"github.com/astralp2p/astrald/resources"
)

// keepLogDir restores the crash-log directory after the test.
func keepLogDir(t *testing.T) {
	prev := debug.LogDir()
	t.Cleanup(func() { debug.SetLogDir(prev) })
}

// startOldLayout writes node_key the way a version that kept it in the config root did.
func startOldLayout(t *testing.T, root string) *astral.Identity {
	t.Helper()
	old, err := resources.NewFileResources(filepath.Join(root, "config"), true)
	if err != nil {
		t.Fatal(err)
	}
	id, err := loadNodeIdentity(old)
	if err != nil {
		t.Fatalf("loadNodeIdentity in the old layout: %v", err)
	}
	return id
}

// startNode runs setupResources and loadNodeIdentity on root and returns the identity and stderr.
func startNode(t *testing.T, root string) (*astral.Identity, string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	res, err := setupResources(&Args{Root: root})
	os.Stderr = stderr
	w.Close()
	out, _ := io.ReadAll(r)
	if err != nil {
		t.Fatalf("setupResources: %v", err)
	}

	id, err := loadNodeIdentity(res)
	if err != nil {
		t.Fatalf("loadNodeIdentity: %v", err)
	}
	return id, string(out)
}

func statKey(t *testing.T, dir string) error {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, resNodeKey))
	return err
}

func TestSetupResourcesFreshRoot(t *testing.T) {
	keepLogDir(t)
	root := t.TempDir()

	startNode(t, root)

	if err := statKey(t, filepath.Join(root, "data")); err != nil {
		t.Fatalf("node_key not in the data root: %v", err)
	}
	if err := statKey(t, filepath.Join(root, "config")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("node_key in the config root: stat error = %v, want fs.ErrNotExist", err)
	}
	if want := filepath.Join(root, "data"); debug.LogDir() != want {
		t.Fatalf("debug.LogDir() = %q, want the data root %q", debug.LogDir(), want)
	}
}

func TestSetupResourcesMovesNodeKey(t *testing.T) {
	keepLogDir(t)
	root := t.TempDir()
	want := startOldLayout(t, root)

	got, stderr := startNode(t, root)

	if !got.IsEqual(want) {
		t.Fatalf("identity after upgrade = %v, want %v", got, want)
	}
	if err := statKey(t, filepath.Join(root, "config")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("node_key still in the config root: stat error = %v", err)
	}
	if err := statKey(t, filepath.Join(root, "data")); err != nil {
		t.Fatalf("node_key not in the data root: %v", err)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
}

// TestSetupResourcesReadOnlyConfigKeepsIdentity: a config root that refuses
// the removal keeps the identity and prints a warning naming the old copy.
func TestSetupResourcesReadOnlyConfigKeepsIdentity(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	keepLogDir(t)
	root := t.TempDir()
	want := startOldLayout(t, root)
	cfg := filepath.Join(root, "config")
	if err := os.Chmod(cfg, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(cfg, 0700) })

	got, stderr := startNode(t, root)

	if !got.IsEqual(want) {
		t.Fatalf("identity after upgrade = %v, want %v", got, want)
	}
	if err := statKey(t, filepath.Join(root, "data")); err != nil {
		t.Fatalf("node_key not in the data root: %v", err)
	}
	oldPath := filepath.Join(cfg, resNodeKey)
	if !strings.HasPrefix(stderr, "warning: ") || !strings.Contains(stderr, oldPath) {
		t.Fatalf("stderr = %q, want a warning naming %s", stderr, oldPath)
	}
}

// TestSetupResourcesCrashLogInDataRoot: a crash after setup writes its log to
// the data root and nothing to the config root.
func TestSetupResourcesCrashLogInDataRoot(t *testing.T) {
	keepLogDir(t)
	root := t.TempDir()
	startNode(t, root)

	func() {
		defer func() { recover() }()
		defer debug.SaveLog(nil)
		panic("boom")
	}()

	for dir, want := range map[string]int{"data": 1, "config": 0} {
		logs, err := filepath.Glob(filepath.Join(root, dir, "crash.*.log"))
		if err != nil || len(logs) != want {
			t.Fatalf("crash logs in %s = (%v, %v), want %d", dir, logs, err, want)
		}
	}
}

// note: captureOutput redirects *f (os.Stdout or os.Stderr) to a pipe while fn runs and returns what fn wrote.
func captureOutput(t *testing.T, f **os.File, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	out := make(chan []byte, 1)
	// why: a concurrent reader keeps a write larger than the pipe buffer from blocking fn
	go func() {
		b, _ := io.ReadAll(r)
		out <- b
	}()

	prev := *f
	*f = w
	func() {
		// why: *f is restored before w closes, and both happen when fn ends through t.Fatal or a panic
		defer func() {
			*f = prev
			w.Close()
		}()
		fn()
	}()

	select {
	case b := <-out:
		return string(b)
	case <-time.After(10 * time.Second):
		t.Fatal("captured output not drained within 10s")
		return ""
	}
}

func TestSetupResourcesGhostUsesMemory(t *testing.T) {
	keepLogDir(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	prevLogDir := debug.LogDir()

	res, err := setupResources(&Args{Ghost: true})
	if err != nil {
		t.Fatalf("setupResources: %v", err)
	}
	if _, ok := res.(*resources.MemResources); !ok {
		t.Fatalf("setupResources = %T, want *resources.MemResources", res)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatalf("home entries = (%v, %v), want none", entries, err)
	}
	if debug.LogDir() != prevLogDir {
		t.Fatalf("debug.LogDir() = %q, want unchanged %q", debug.LogDir(), prevLogDir)
	}
}

func TestSetupResourcesRootIsFile(t *testing.T) {
	keepLogDir(t)
	root := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(root, nil, 0600); err != nil {
		t.Fatal(err)
	}

	res, err := setupResources(&Args{Root: root})

	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) || !errors.Is(err, syscall.ENOTDIR) || pathErr.Path != root {
		t.Fatalf("setupResources = (%v, %v), want a *fs.PathError ENOTDIR naming %s", res, err, root)
	}
}

func TestSetupResourcesDataRootIsFile(t *testing.T) {
	keepLogDir(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	if err := os.WriteFile(data, nil, 0600); err != nil {
		t.Fatal(err)
	}

	var err error
	stderr := captureOutput(t, &os.Stderr, func() { _, err = setupResources(&Args{Root: root}) })

	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != data {
		t.Fatalf("setupResources error = %v, want a *fs.PathError naming %s", err, data)
	}
	if !strings.HasPrefix(stderr, "error creating data directory: ") {
		t.Fatalf("stderr = %q, want the data directory error", stderr)
	}
}

func TestSetupResourcesDefaultRootsWithoutAbsoluteHome(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG directories apply on Linux")
	}
	keepLogDir(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "rel")

	res, err := setupResources(&Args{})
	if err == nil || err.Error() != "neither $XDG_CONFIG_HOME nor $HOME is an absolute path" {
		t.Fatalf("setupResources = (%v, %v), want the $XDG_CONFIG_HOME and $HOME error", res, err)
	}
}

func TestSetupResourcesNodeKeyMoveError(t *testing.T) {
	keepLogDir(t)
	root := t.TempDir()
	oldKey := filepath.Join(root, "config", resNodeKey)
	if err := os.MkdirAll(oldKey, 0700); err != nil {
		t.Fatal(err)
	}

	var res resources.Resources
	var err error
	stderr := captureOutput(t, &os.Stderr, func() { res, err = setupResources(&Args{Root: root}) })

	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != oldKey || errors.Is(err, resources.ErrRootCopyKept) {
		t.Fatalf("setupResources = (%v, %v), want the read error naming %s", res, err, oldKey)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
}
