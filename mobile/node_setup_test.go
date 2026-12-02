package mobile

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/debug"
	"github.com/astralp2p/astrald/lib/paths"
	"github.com/astralp2p/astrald/resources"
)

func TestLoadNodeIdentityPersists(t *testing.T) {
	res := resources.NewMemResources()

	first, err := loadNodeIdentity(res)
	if err != nil {
		t.Fatalf("first loadNodeIdentity: %v", err)
	}
	if first.IsZero() {
		t.Fatal("first loadNodeIdentity returned a zero identity")
	}
	if key, err := res.ReadData("node_key"); err != nil || len(key) == 0 {
		t.Fatalf("node_key after first load = (%d bytes, %v), want non-empty key", len(key), err)
	}

	second, err := loadNodeIdentity(res)
	if err != nil {
		t.Fatalf("second loadNodeIdentity: %v", err)
	}
	if !second.IsEqual(first) {
		t.Fatalf("second loadNodeIdentity = %v, want %v", second, first)
	}
}

func TestParseCIDRList(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "mixed entries",
			in:   "192.168.1.10/24\n fe80::1%wlan0/64 \nbad\n10.0.0.1\nfe80::2%eth0\n",
			want: []string{"192.168.1.10/24", "fe80::1/64"},
		},
		{
			name: "empty",
			in:   "",
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addrs := parseCIDRList(tt.in)
			if addrs == nil {
				t.Fatal("parseCIDRList returned nil, want non-nil slice")
			}
			got := make([]string, 0, len(addrs))
			for _, a := range addrs {
				got = append(got, a.(*net.IPNet).String())
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("parseCIDRList(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSetupResources(t *testing.T) {
	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "cfg")
	data := filepath.Join(tmp, "data")

	prevLogDir := debug.LogDir()
	t.Cleanup(func() { debug.SetLogDir(prevLogDir) })

	tests := []struct {
		name     string
		dataDir  string
		wantRoot string
	}{
		{name: "config only", dataDir: "", wantRoot: cfg},
		{name: "separate data dir", dataDir: data, wantRoot: data},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			debug.SetLogDir("")
			res, err := setupResources(cfg, tt.dataDir)
			if err != nil {
				t.Fatalf("setupResources: %v", err)
			}
			for _, dir := range []string{cfg, tt.wantRoot} {
				if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
					t.Fatalf("directory %q not created: %v", dir, err)
				}
			}
			roots, ok := res.(interface{ DataRoot() string })
			if !ok {
				t.Fatalf("setupResources returned %T, want a type with DataRoot", res)
			}
			if got := roots.DataRoot(); got != tt.wantRoot {
				t.Fatalf("DataRoot() = %q, want %q", got, tt.wantRoot)
			}
			if debug.LogDir() != tt.wantRoot {
				t.Fatalf("debug.LogDir() = %q, want the data root %q", debug.LogDir(), tt.wantRoot)
			}
		})
	}
}

// TestSetupResourcesMovesNodeKey: an app upgraded from a version that kept
// node_key in the config dir keeps its identity, and the key ends up in the
// data dir only.
func TestSetupResourcesMovesNodeKey(t *testing.T) {
	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "cfg")
	data := filepath.Join(tmp, "data")

	prevLogDir := debug.LogDir()
	t.Cleanup(func() { debug.SetLogDir(prevLogDir) })

	old, err := resources.NewFileResources(cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	want, err := loadNodeIdentity(old)
	if err != nil {
		t.Fatalf("loadNodeIdentity in the old layout: %v", err)
	}

	res, err := setupResources(cfg, data)
	if err != nil {
		t.Fatalf("setupResources: %v", err)
	}
	got, err := loadNodeIdentity(res)
	if err != nil {
		t.Fatalf("loadNodeIdentity after setupResources: %v", err)
	}
	if !got.IsEqual(want) {
		t.Fatalf("identity after upgrade = %v, want %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(data, "node_key")); err != nil {
		t.Fatalf("node_key not in the data dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "node_key")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("node_key still in the config dir: stat error = %v", err)
	}
}

// TestStartRefusesRelativeDirs: a relative config or data directory makes Start return an error
// naming its setter, and nothing is created in the working directory.
func TestStartRefusesRelativeDirs(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)

	cases := []struct {
		name, configDir, dataDir, setter string
	}{
		{"relative config dir", "relcfg", "", "SetConfigDir"},
		{"relative data dir", filepath.Join(cwd, "cfg"), "reldata", "SetDataDir"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n := NewNode()
			n.SetConfigDir(c.configDir)
			n.SetDataDir(c.dataDir)

			err := n.Start()
			if !errors.Is(err, paths.ErrNotAbsolute) || !strings.HasPrefix(err.Error(), c.setter+":") {
				t.Fatalf("Start() error = %v, want ErrNotAbsolute naming %s", err, c.setter)
			}
		})
	}

	if entries, _ := os.ReadDir(cwd); len(entries) != 0 {
		t.Fatalf("working directory holds %v after refused starts, want nothing", entries)
	}
}

// note: the node holds a core node without loaded modules and runs no Run goroutine.
func nodeSetupRunningNode(t *testing.T) *Node {
	t.Helper()
	id := secp256k1.Identity(secp256k1.PublicKey(secp256k1.New()))
	cnode, err := core.NewNode(id, nil)
	if err != nil {
		t.Fatalf("core.NewNode: %v", err)
	}
	n := NewNode()
	n.cnode = cnode
	n.running.Store(true)
	return n
}

// note: nodeSetupRegularFile returns a regular file, so a directory below it cannot be created.
func nodeSetupRegularFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

// why: setupResources sets the process-wide crash-log directory.
func nodeSetupRestoreLogDir(t *testing.T) {
	t.Helper()
	prev := debug.LogDir()
	t.Cleanup(func() { debug.SetLogDir(prev) })
}

type nodeSetupHost struct{}

func (nodeSetupHost) LANDiscoveryActive(bool)     {}
func (nodeSetupHost) LocalInterfaceAddrs() string { return "" }
func (nodeSetupHost) LANBroadcastAddrs() string   { return "" }

func TestStartAlreadyRunning(t *testing.T) {
	n := NewNode()
	n.running.Store(true)

	if err := n.Start(); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("Start() error = %v, want %v", err, ErrAlreadyRunning)
	}
}

func TestStartConfigDirUnderRegularFile(t *testing.T) {
	n := NewNode()
	n.SetConfigDir(filepath.Join(nodeSetupRegularFile(t), "cfg"))

	err := n.Start()
	if err == nil || !strings.HasPrefix(err.Error(), "resources: mkdir config") {
		t.Fatalf("Start() error = %v, want prefix %q", err, "resources: mkdir config")
	}
	if n.Running() {
		t.Fatal("Running() = true after a failed Start")
	}
}

func TestStartCorruptNodeKey(t *testing.T) {
	nodeSetupRestoreLogDir(t)
	tmp := t.TempDir()
	data := filepath.Join(tmp, "data")
	if err := os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "node_key"), []byte("not a key"), 0600); err != nil {
		t.Fatal(err)
	}

	n := NewNode()
	n.SetConfigDir(filepath.Join(tmp, "cfg"))
	n.SetDataDir(data)

	err := n.Start()
	if err == nil || !strings.HasPrefix(err.Error(), "identity: decode node_key") {
		t.Fatalf("Start() error = %v, want prefix %q", err, "identity: decode node_key")
	}
	if n.Running() || n.Identity() != "" {
		t.Fatalf("after a failed Start: Running() = %v, Identity() = %q; want false and empty", n.Running(), n.Identity())
	}
}

func TestStartInvalidNodeConfig(t *testing.T) {
	nodeSetupRestoreLogDir(t)
	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "cfg")
	if err := os.MkdirAll(cfg, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "node.yaml"), []byte("unknown_key: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}

	n := NewNode()
	n.SetConfigDir(cfg)
	n.SetDataDir(filepath.Join(tmp, "data"))

	err := n.Start()
	if err == nil || !strings.HasPrefix(err.Error(), "new node:") {
		t.Fatalf("Start() error = %v, want prefix %q", err, "new node:")
	}
	if n.Running() {
		t.Fatal("Running() = true after a failed Start")
	}
}

func TestSetupResourcesDataDirUnderRegularFile(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "cfg")
	data := filepath.Join(nodeSetupRegularFile(t), "data")

	res, err := setupResources(cfg, data)
	if res != nil || err == nil || !strings.HasPrefix(err.Error(), "mkdir data") {
		t.Fatalf("setupResources() = (%v, %v), want error with prefix %q", res, err, "mkdir data")
	}
}

// note: a node_key directory in the config root cannot be copied to the data root.
func TestSetupResourcesUnmovableNodeKey(t *testing.T) {
	nodeSetupRestoreLogDir(t)
	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "cfg")
	data := filepath.Join(tmp, "data")
	if err := os.MkdirAll(filepath.Join(cfg, "node_key"), 0700); err != nil {
		t.Fatal(err)
	}

	res, err := setupResources(cfg, data)
	if res != nil || !errors.Is(err, syscall.EISDIR) || !strings.Contains(err.Error(), filepath.Join(cfg, "node_key")) {
		t.Fatalf("setupResources() = (%v, %v), want EISDIR reading %v", res, err, filepath.Join(cfg, "node_key"))
	}
	if fi, err := os.Stat(filepath.Join(cfg, "node_key")); err != nil || !fi.IsDir() {
		t.Fatalf("config root node_key after a failed move: %v", err)
	}
}

func TestMoveNodeKeyKeepsDifferingCopies(t *testing.T) {
	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "cfg")
	data := filepath.Join(tmp, "data")
	for dir, key := range map[string]string{cfg: "A", data: "B"} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "node_key"), []byte(key), 0600); err != nil {
			t.Fatal(err)
		}
	}
	res, err := resources.NewFileResources(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.SetDataRoot(data); err != nil {
		t.Fatal(err)
	}

	if err := moveNodeKey(res); err != nil {
		t.Fatalf("moveNodeKey() = %v, want nil", err)
	}
	for dir, want := range map[string]string{cfg: "A", data: "B"} {
		got, err := os.ReadFile(filepath.Join(dir, "node_key"))
		if err != nil || string(got) != want {
			t.Fatalf("%s/node_key = (%q, %v), want %q", dir, got, err, want)
		}
	}
}

// note: a data root that is a regular file makes the data-root stat fail with ENOTDIR.
func TestMoveNodeKeyStatError(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "cfg")
	if err := os.MkdirAll(cfg, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "node_key"), []byte("A"), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := resources.NewFileResources(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.SetDataRoot(nodeSetupRegularFile(t)); err != nil {
		t.Fatal(err)
	}

	err = moveNodeKey(res)
	if err == nil || errors.Is(err, resources.ErrRootCopyKept) {
		t.Fatalf("moveNodeKey() = %v, want the stat error", err)
	}
	if got, err := os.ReadFile(filepath.Join(cfg, "node_key")); err != nil || string(got) != "A" {
		t.Fatalf("config root node_key = (%q, %v), want %q", got, err, "A")
	}
}

func TestJoinReturnsRunError(t *testing.T) {
	errX := errors.New("run failed")
	n := NewNode()
	n.done = make(chan struct{})
	n.runErr = errX
	close(n.done)

	joined := make(chan error, 1)
	go func() { joined <- n.Join() }()
	select {
	case err := <-joined:
		if !errors.Is(err, errX) {
			t.Fatalf("Join() = %v, want %v", err, errX)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Join() did not return after done closed")
	}
}

func TestSetHostStoresHost(t *testing.T) {
	n := NewNode()
	h := nodeSetupHost{}

	n.SetHost(h)

	if n.host != h {
		t.Fatalf("host = %v, want %v", n.host, h)
	}
}

func TestAliasWithoutDirModule(t *testing.T) {
	n := nodeSetupRunningNode(t)

	if got := n.Alias(); got != "" {
		t.Fatalf("Alias() = %q, want empty", got)
	}
}
