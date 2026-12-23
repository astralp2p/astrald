package log

import (
	"errors"
	"testing"

	apitree "github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	alog "github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/mod/log/views"
	"github.com/astralp2p/astrald/mod/tree"
	"github.com/astralp2p/astrald/resources"
)

// wiringNode is an in-memory tree.Node holding a value and subnodes.
type wiringNode struct {
	val  astral.Object
	subs map[string]apitree.Node
}

func newWiringNode() *wiringNode {
	return &wiringNode{subs: map[string]apitree.Node{}}
}

// Get serves the held value, or astral.Nil, as the only update until ctx ends.
func (n *wiringNode) Get(ctx *astral.Context, _ bool) (<-chan astral.Object, error) {
	out := make(chan astral.Object, 1)
	if n.val == nil {
		out <- &astral.Nil{}
	} else {
		out <- n.val
	}
	go func() {
		<-ctx.Done()
		close(out)
	}()
	return out, nil
}

func (n *wiringNode) Set(*astral.Context, astral.Object) error { return nil }
func (n *wiringNode) Delete(*astral.Context) error             { return nil }

func (n *wiringNode) Sub(*astral.Context) (map[string]apitree.Node, error) {
	return n.subs, nil
}

func (n *wiringNode) Create(_ *astral.Context, name string) (apitree.Node, error) {
	sub := newWiringNode()
	n.subs[name] = sub
	return sub, nil
}

// wiringFailingNode refuses every subnode listing.
type wiringFailingNode struct {
	apitree.Node
	err error
}

func (n wiringFailingNode) Sub(*astral.Context) (map[string]apitree.Node, error) {
	return nil, n.err
}

// wiringAuth, wiringDir and wiringTree are the modules the log module injects.
type wiringAuth struct{ auth.Module }

func (*wiringAuth) Run(*astral.Context) error { return nil }

type wiringDir struct{ dir.Module }

func (*wiringDir) Run(*astral.Context) error { return nil }

type wiringTree struct{ tree.Module }

func (*wiringTree) Run(*astral.Context) error { return nil }

func (*wiringTree) Root() apitree.Node { return wiringTreeRoot }

// wiringTreeRoot is the root the fake tree module serves; each test sets it.
var wiringTreeRoot apitree.Node

type wiringLoader struct{ mod core.Module }

func (l wiringLoader) Load(astral.Node, assets.Assets, *alog.Logger) (core.Module, error) {
	return l.mod, nil
}

func init() {
	for name, mod := range map[string]core.Module{
		auth.ModuleName: &wiringAuth{},
		dir.ModuleName:  &wiringDir{},
		tree.ModuleName: &wiringTree{},
	} {
		if err := core.RegisterModule(name, wiringLoader{mod}); err != nil {
			panic(err)
		}
	}
}

// wiringNodeWithDeps returns a node on which auth, dir and tree have been
// loaded, and the module that holds them.
func wiringNodeWithDeps(t *testing.T, root apitree.Node) *Module {
	t.Helper()

	res := resources.NewMemResources()
	if err := res.Write("node.yaml", []byte("modules:\n- auth\n- dir\n- tree\n")); err != nil {
		t.Fatal(err)
	}
	node, err := core.NewNode(astral.GenerateIdentity(), res)
	if err != nil {
		t.Fatal(err)
	}

	wiringTreeRoot = root
	t.Cleanup(func() { wiringTreeRoot = nil })

	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()
	// note: every fake returns from Run at once, so Run returns once the
	// dependency stage is done.
	if err := node.Modules().Run(ctx); err != nil {
		t.Fatalf("Modules.Run: %v", err)
	}

	return &Module{node: node}
}

// wiringRestoreResolver returns the identity resolver to what the test found.
func wiringRestoreResolver(t *testing.T) {
	t.Helper()

	saved := views.IdentityResolver.Get()
	t.Cleanup(func() { views.IdentityResolver.Set(saved) })
}

func TestLoadDependenciesFailsWhenAuthIsNotLoaded(t *testing.T) {
	node, err := core.NewNode(astral.GenerateIdentity(), nil)
	if err != nil {
		t.Fatal(err)
	}
	mod := &Module{node: node}

	err = mod.LoadDependencies(astral.NewContext(nil))

	if err == nil || err.Error() != "cannot find module auth" {
		t.Fatalf("LoadDependencies = %v, want %q", err, "cannot find module auth")
	}
}

func TestLoadDependenciesInjectsModulesAndBindsConfigToTheTree(t *testing.T) {
	wiringRestoreResolver(t)

	level := astral.Uint8(1)
	levelNode := newWiringNode()
	levelNode.val = &level
	configNode := newWiringNode()
	configNode.subs["level"] = levelNode
	logNode := newWiringNode()
	logNode.subs["config"] = configNode
	modNode := newWiringNode()
	modNode.subs["log"] = logNode
	root := newWiringNode()
	root.subs["mod"] = modNode

	mod := wiringNodeWithDeps(t, root)
	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()

	if err := mod.LoadDependencies(ctx); err != nil {
		t.Fatalf("LoadDependencies = %v, want nil", err)
	}

	if _, ok := mod.Auth.(*wiringAuth); !ok {
		t.Errorf("Auth = %T, want the loaded auth module", mod.Auth)
	}
	if _, ok := mod.Tree.(*wiringTree); !ok {
		t.Errorf("Tree = %T, want the loaded tree module", mod.Tree)
	}
	if got := views.IdentityResolver.Get(); got != dir.Resolver(mod.Dir) {
		t.Errorf("identity resolver = %v, want the injected dir module", got)
	}
	if got := mod.config.Level.Get(); got == nil || *got != level {
		t.Errorf("config level = %v, want %v from /mod/log/config/level", got, level)
	}
}

func TestLoadDependenciesReturnsTheTreeErrorOfTheConfigBinding(t *testing.T) {
	wiringRestoreResolver(t)

	treeErr := errors.New("tree unavailable")
	mod := wiringNodeWithDeps(t, wiringFailingNode{err: treeErr})

	err := mod.LoadDependencies(astral.NewContext(nil))

	if !errors.Is(err, treeErr) {
		t.Fatalf("LoadDependencies = %v, want %v", err, treeErr)
	}
}
