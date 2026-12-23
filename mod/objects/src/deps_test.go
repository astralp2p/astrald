package objects

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/assets"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/resources"
)

// depsNodeModules is the module set of the node under test: the three modules Deps names, the modules they
// load, and a module that is a Describer and an Indexer.
const depsNodeModules = "[apphost, auth, crypto, deps-extra, dir, ether, events, exonet, fs, nearby, nodes, objects, " +
	"scheduler, secp256k1, shell, sys, tree, user, vfs]"

// depsStartTimeout bounds how long a test waits for the node to reach the run stage.
const depsStartTimeout = 30 * time.Second

// depsExtra is a module that implements Describer and Indexer, and no other interface the scan looks for.
// Run closes ready: the node calls Run on a module only after every module finished LoadDependencies.
type depsExtra struct {
	ready chan struct{}
	once  sync.Once
}

func (e *depsExtra) Run(*astral.Context) error {
	e.once.Do(func() { close(e.ready) })
	return nil
}

func (*depsExtra) DescribeObject(*astral.Context, *astral.ObjectID) (<-chan *objectsapi.Descriptor, error) {
	return nil, nil
}

func (*depsExtra) AddToIndex(astral.Object) error { return nil }

// depsCurrent is the module the "deps-extra" loader returns; each run stores a new one before it creates its node.
var depsCurrent atomic.Pointer[depsExtra]

// depsListeners numbers the in-memory apphost listeners, which share one namespace in a process.
var depsListeners atomic.Uint64

// depsRegistered guards the process-wide module registry, which has no way to remove a module.
var depsRegistered sync.Once

type depsExtraLoader struct{}

func (depsExtraLoader) Load(astral.Node, assets.Assets, *log.Logger) (core.Module, error) {
	return depsCurrent.Load(), nil
}

// depsRunNode runs a core.Node on a temporary root with the modules of depsNodeModules, as astrald wires them,
// and returns it once every module has loaded its dependencies. The node stops when the test ends.
// note: the test binary links every module, so the real auth, dir, nodes and objects modules are the ones loaded.
func depsRunNode(t *testing.T) (*core.Node, *depsExtra) {
	t.Helper()

	var err error
	depsRegistered.Do(func() { err = core.RegisterModule("deps-extra", depsExtraLoader{}) })
	if err != nil {
		t.Fatalf("register deps-extra: %v", err)
	}
	extra := &depsExtra{ready: make(chan struct{})}
	depsCurrent.Store(extra)

	root := t.TempDir()
	res, err := resources.NewFileResources(root, false)
	if err != nil {
		t.Fatalf("resources: %v", err)
	}
	dataRoot := filepath.Join(root, "data")
	if err := os.MkdirAll(dataRoot, 0700); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	if err := res.SetDataRoot(dataRoot); err != nil {
		t.Fatalf("data root: %v", err)
	}

	key := secp256k1.New()
	var buf bytes.Buffer
	if _, err := astral.Encode(&buf, key, astral.Canonical()); err != nil {
		t.Fatalf("encode node key: %v", err)
	}
	if err := res.WriteData("node_key", buf.Bytes()); err != nil {
		t.Fatalf("write node key: %v", err)
	}

	// why: listen false keeps the ether module off the network of the test host.
	for name, body := range map[string]string{
		"node.yaml":    "modules: " + depsNodeModules + "\n",
		"ether.yaml":   "listen: false\n",
		"apphost.yaml": fmt.Sprintf("listen: [%q]\nbind_http: \"\"\n", fmt.Sprintf("memu:objects-deps-%d", depsListeners.Add(1))),
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatalf("write %v: %v", name, err)
		}
	}

	node, err := core.NewNode(secp256k1.Identity(secp256k1.PublicKey(key)), res)
	if err != nil {
		t.Fatalf("new node: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithCancel()
	done := make(chan error, 1)
	go func() { done <- node.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	select {
	case <-extra.ready:
	case err := <-done:
		t.Fatalf("node ended before the run stage: %v", err)
	case <-time.After(depsStartTimeout):
		t.Fatal("node did not reach the run stage")
	}

	return node, extra
}

// TestLoadDependenciesInjectsAndRegistersLoadedModules: the node calls LoadDependencies of the objects module in
// its dependency stage. The module gets the loaded auth, dir and nodes modules, and registers every other loaded
// module under each objects interface it implements.
func TestLoadDependenciesInjectsAndRegistersLoadedModules(t *testing.T) {
	node, extra := depsRunNode(t)

	mod, ok := node.Modules().Find("objects").(*Module)
	if !ok {
		t.Fatalf("the loaded objects module is %T, want *Module", node.Modules().Find("objects"))
	}

	if want := node.Modules().Find("auth"); any(mod.Auth) != want {
		t.Errorf("Deps.Auth = %v, want the loaded auth module %v", mod.Auth, want)
	}
	if want := node.Modules().Find("dir"); any(mod.Dir) != want {
		t.Errorf("Deps.Dir = %v, want the loaded dir module %v", mod.Dir, want)
	}
	if want := node.Modules().Find("nodes"); any(mod.Nodes) != want {
		t.Errorf("Deps.Nodes = %v, want the loaded nodes module %v", mod.Nodes, want)
	}

	if !mod.describers.Contains(objectsapi.Describer(extra)) {
		t.Error("the extra module is not a registered describer")
	}
	if !mod.indexers.Contains(objectsmod.Indexer(extra)) {
		t.Error("the extra module is not a registered indexer")
	}

	// note: a loaded module is registered under an interface exactly when it implements that interface.
	var describers, searchers, finders, holders, receivers, indexers int
	for _, m := range node.Modules().Loaded() {
		if m == core.Module(mod) {
			continue
		}
		if d, ok := m.(objectsapi.Describer); ok {
			describers++
			if !mod.describers.Contains(d) {
				t.Errorf("%T is a Describer and is not registered", m)
			}
		}
		if s, ok := m.(objectsapi.Searcher); ok {
			searchers++
			if !mod.searchers.Contains(s) {
				t.Errorf("%T is a Searcher and is not registered", m)
			}
		}
		if f, ok := m.(objectsapi.Finder); ok {
			finders++
			if !mod.finders.Contains(f) {
				t.Errorf("%T is a Finder and is not registered", m)
			}
		}
		if h, ok := m.(objectsmod.Holder); ok {
			holders++
			if !mod.holders.Contains(h) {
				t.Errorf("%T is a Holder and is not registered", m)
			}
		}
		if r, ok := m.(objectsmod.Receiver); ok {
			receivers++
			if !mod.receivers.Contains(r) {
				t.Errorf("%T is a Receiver and is not registered", m)
			}
		}
		if i, ok := m.(objectsmod.Indexer); ok {
			indexers++
			if !mod.indexers.Contains(i) {
				t.Errorf("%T is an Indexer and is not registered", m)
			}
		}
	}
	// note: the loader of the objects module registers the module as its own finder, so one finder is not a loaded
	// module scanned by LoadDependencies.
	finders++
	for name, counts := range map[string][2]int{
		"describers": {mod.describers.Count(), describers},
		"searchers":  {mod.searchers.Count(), searchers},
		"finders":    {mod.finders.Count(), finders},
		"holders":    {mod.holders.Count(), holders},
		"receivers":  {mod.receivers.Count(), receivers},
		"indexers":   {mod.indexers.Count(), indexers},
	} {
		if counts[0] != counts[1] {
			t.Errorf("registered %v = %v, want %v", name, counts[0], counts[1])
		}
	}
}

// TestLoadDependenciesRejectsAnUnsupportedNode: a node that is not a *core.Node cannot supply modules.
func TestLoadDependenciesRejectsAnUnsupportedNode(t *testing.T) {
	mod := &Module{node: &identityNode{id: astral.GenerateIdentity()}}

	err := mod.LoadDependencies(astral.NewContext(nil))
	if err == nil || !strings.Contains(err.Error(), "unsupported node type") {
		t.Fatalf("LoadDependencies error = %v, want unsupported node type", err)
	}
	if got := mod.describers.Count(); got != 0 {
		t.Errorf("describers = %v, want 0", got)
	}
}
