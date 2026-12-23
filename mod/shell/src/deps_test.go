package shell

import (
	"testing"

	apitree "github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	alog "github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/assets"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	"github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/tree"
	"github.com/astralp2p/astrald/resources"
)

// wiringNode is an in-memory tree.Node that holds subnodes and no value.
type wiringNode struct {
	subs map[string]apitree.Node
}

// Get serves astral.Nil as the only update until ctx ends.
func (n *wiringNode) Get(ctx *astral.Context, _ bool) (<-chan astral.Object, error) {
	out := make(chan astral.Object, 1)
	out <- &astral.Nil{}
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
	sub := &wiringNode{subs: map[string]apitree.Node{}}
	n.subs[name] = sub
	return sub, nil
}

// wiringCrypto, wiringDir, wiringObjects and wiringTree are the modules the
// auth and shell modules inject. They are not routers.
type wiringCrypto struct{ crypto.Module }

func (*wiringCrypto) Run(*astral.Context) error { return nil }

type wiringDir struct{ dir.Module }

func (*wiringDir) Run(*astral.Context) error { return nil }

type wiringObjects struct{ objects.Module }

func (*wiringObjects) Run(*astral.Context) error { return nil }

// GetRepository finds no repository, which ends the auth indexer at once.
func (*wiringObjects) GetRepository(string) objects.Repository { return nil }

type wiringTree struct {
	tree.Module
	root *wiringNode
}

func (*wiringTree) Run(*astral.Context) error { return nil }

func (m *wiringTree) Root() apitree.Node { return m.root }

const wiringScopeName = "wiringscope"

// wiringScope is a module that serves one op as the router of its own scope.
// Its Run ends the context, which ends the shell module's Run and so
// Modules.Run, once every module has its dependencies.
type wiringScope struct{ router *routing.OpRouter }

func (m *wiringScope) Run(*astral.Context) error {
	wiringCancel()
	return nil
}

func (m *wiringScope) Router() astral.Router { return m.router }

func (*wiringScope) String() string { return wiringScopeName }

// wiringCancel ends the context a test runs the modules in; each test sets it
// before Modules.Run.
var wiringCancel func()

type wiringLoader struct{ mod func() (core.Module, error) }

func (l wiringLoader) Load(astral.Node, assets.Assets, *alog.Logger) (core.Module, error) {
	return l.mod()
}

func wiringNewScope() (core.Module, error) {
	pingOp, err := routing.NewOp(func(*astral.Context, *routing.IncomingQuery) error { return nil })
	if err != nil {
		return nil, err
	}
	router := routing.NewOpRouter()
	if err := router.AddOp("ping", pingOp); err != nil {
		return nil, err
	}
	return &wiringScope{router: router}, nil
}

func init() {
	for name, mod := range map[string]func() (core.Module, error){
		crypto.ModuleName: func() (core.Module, error) { return &wiringCrypto{}, nil },
		dir.ModuleName:    func() (core.Module, error) { return &wiringDir{}, nil },
		"objects":         func() (core.Module, error) { return &wiringObjects{}, nil },
		tree.ModuleName: func() (core.Module, error) {
			return &wiringTree{root: &wiringNode{subs: map[string]apitree.Node{}}}, nil
		},
		wiringScopeName: wiringNewScope,
	} {
		if err := core.RegisterModule(name, wiringLoader{mod}); err != nil {
			panic(err)
		}
	}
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

func TestLoadDependenciesInjectsModulesAndMountsEveryRouterAsAScope(t *testing.T) {
	res := resources.NewMemResources()
	config := "modules:\n- shell\n- auth\n- crypto\n- dir\n- objects\n- tree\n- " + wiringScopeName + "\n"
	if err := res.Write("node.yaml", []byte(config)); err != nil {
		t.Fatal(err)
	}
	node, err := core.NewNode(astral.GenerateIdentity(), res)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()
	wiringCancel = cancel
	t.Cleanup(func() { wiringCancel = nil })

	if err := node.Modules().Run(ctx); err != nil {
		t.Fatalf("Modules.Run: %v", err)
	}

	mod, ok := node.Modules().Find("shell").(*Module)
	if !ok {
		t.Fatalf("loaded shell = %T, want *Module", node.Modules().Find("shell"))
	}
	// note: the auth loader is registered by the op_shell tests' import of
	// mod/auth/src, so the real auth module is the one loaded.
	if _, ok := mod.Auth.(*authsrc.Module); !ok {
		t.Errorf("Auth = %T, want the loaded auth module", mod.Auth)
	}
	if _, ok := mod.Dir.(*wiringDir); !ok {
		t.Errorf("Dir = %T, want the loaded dir module", mod.Dir)
	}
	if _, ok := mod.Objects.(*wiringObjects); !ok {
		t.Errorf("Objects = %T, want the loaded objects module", mod.Objects)
	}
	if !mod.scopes.HasRoute(wiringScopeName + ".ping") {
		t.Errorf("no route %s.ping; the router of a loaded module is not a scope", wiringScopeName)
	}
	if !mod.scopes.HasRoute("shell.shell") {
		t.Error("no route shell.shell; the shell scope was lost")
	}
}
