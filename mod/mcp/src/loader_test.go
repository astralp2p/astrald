package mcp

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/ipc"
	"github.com/astralp2p/astrald/core/assets"
	mcpmod "github.com/astralp2p/astrald/mod/mcp"
	"github.com/astralp2p/astrald/resources"
	"gorm.io/gorm"
)

// loaderTestAssets hands Load the test's store and a config the test decides:
// no resource and no file.
type loaderTestAssets struct {
	db       *gorm.DB
	loadYAML func(name string, out interface{}) error

	// yamlNames are the config names Load asked for, in order.
	yamlNames []string
}

var _ assets.Assets = (*loaderTestAssets)(nil)

func (*loaderTestAssets) Res() resources.Resources            { return nil }
func (*loaderTestAssets) Read(string) ([]byte, error)         { return nil, os.ErrNotExist }
func (*loaderTestAssets) Write(string, []byte) error          { return os.ErrPermission }
func (*loaderTestAssets) ReadData(string) ([]byte, error)     { return nil, os.ErrNotExist }
func (*loaderTestAssets) WriteData(string, []byte) error      { return os.ErrPermission }
func (*loaderTestAssets) StoreYAML(string, interface{}) error { return os.ErrPermission }
func (a *loaderTestAssets) Database() *gorm.DB                { return a.db }

func (a *loaderTestAssets) LoadYAML(name string, out interface{}) error {
	a.yamlNames = append(a.yamlNames, name)
	if a.loadYAML == nil {
		return resources.ErrNotFound
	}
	return a.loadYAML(name, out)
}

// loaderConfigured answers a LoadYAML that fills the module's config the way
// the node's mcp.yaml would.
func loaderConfigured(edit func(*Config)) func(string, interface{}) error {
	return func(_ string, out interface{}) error {
		edit(out.(*Config))
		return nil
	}
}

// loaderLoad runs Load over a fresh in-memory store.
func loaderLoad(t *testing.T, loadYAML func(string, interface{}) error) (*Module, *loaderTestAssets, error) {
	t.Helper()

	a := &loaderTestAssets{db: emptyStore(t), loadYAML: loadYAML}
	mod, err := Loader{}.Load(nil, a, testLogger())
	if err != nil {
		if mod != nil {
			t.Fatalf("Load returned a module beside the error %v", err)
		}
		return nil, a, err
	}
	return mod.(*Module), a, nil
}

func TestLoaderLoadReturnsTheConfigReadError(t *testing.T) {
	disk := errors.New("disk")

	mod, _, err := loaderLoad(t, func(string, interface{}) error { return disk })
	if !errors.Is(err, disk) {
		t.Fatalf("Load error = %v, want %v", err, disk)
	}
	if mod != nil {
		t.Fatalf("Load returned a module beside the error")
	}
}

func TestLoaderLoadRefusesAToolNamedLikeABuiltin(t *testing.T) {
	_, _, err := loaderLoad(t, loaderConfigured(func(c *Config) {
		c.Tools = []ToolConfig{{Name: toolWait, Description: "x", Query: "astral://a:b"}}
	}))
	if err == nil || !strings.Contains(err.Error(), "already a tool") {
		t.Fatalf("Load error = %v, want one naming %q", err, "already a tool")
	}
}

func TestLoaderLoadRefusesAnActivityQueryWithNoTransport(t *testing.T) {
	_, _, err := loaderLoad(t, loaderConfigured(func(c *Config) {
		c.ActivityQuery = "telepathy:agents.seen"
	}))
	if err == nil || !strings.Contains(err.Error(), "activity_query") {
		t.Fatalf("Load error = %v, want one naming %q", err, "activity_query")
	}
}

func TestLoaderLoadRefusesARelativeUnixBind(t *testing.T) {
	_, _, err := loaderLoad(t, loaderConfigured(func(c *Config) {
		c.BindMCP = "unix:relative/mcp.sock"
	}))
	if err == nil || !strings.Contains(err.Error(), "mcp.yaml bind_mcp") {
		t.Fatalf("Load error = %v, want one naming %q", err, "mcp.yaml bind_mcp")
	}
}

func TestLoaderLoadWithNoConfigFileKeepsTheDefaultsAndMigratesTheStore(t *testing.T) {
	mod, a, err := loaderLoad(t, func(string, interface{}) error { return resources.ErrNotFound })
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if !reflect.DeepEqual(a.yamlNames, []string{mcpmod.ModuleName}) {
		t.Errorf("config read as %v, want [%v]", a.yamlNames, mcpmod.ModuleName)
	}
	if !reflect.DeepEqual(mod.config, defaultConfig) {
		t.Errorf("config = %+v, want the defaults %+v", mod.config, defaultConfig)
	}
	if len(mod.tools) != 0 || mod.activityTarget != "" || mod.activityPath != "" {
		t.Errorf("tools %v, activity %q %q, want none", mod.tools, mod.activityTarget, mod.activityPath)
	}

	rows, err := mod.db.ListAgents()
	if err != nil {
		t.Fatalf("ListAgents over the migrated store: %v", err)
	}
	if len(rows) != 0 {
		t.Errorf("ListAgents = %d rows, want none", len(rows))
	}

	agents, err := mod.Agents()
	if err != nil || len(agents) != 0 {
		t.Errorf("Agents = %v, %v, want an empty list", agents, err)
	}
}

func TestLoaderLoadAppliesTheConfiguredToolsAndActivityQuery(t *testing.T) {
	mod, _, err := loaderLoad(t, loaderConfigured(func(c *Config) {
		c.Tools = []ToolConfig{{Name: "lookup", Description: "finds one", Query: "astral://alice:dir.find"}}
		c.ActivityQuery = "astral://bob:agents.seen"
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	want := []declaredTool{{name: "lookup", description: "finds one", target: "alice", path: "dir.find"}}
	if !reflect.DeepEqual(mod.tools, want) {
		t.Errorf("tools = %+v, want %+v", mod.tools, want)
	}
	if mod.activityTarget != "bob" || mod.activityPath != "agents.seen" {
		t.Errorf("activity = %q %q, want bob agents.seen", mod.activityTarget, mod.activityPath)
	}
	if got := mod.String(); got != mcpmod.ModuleName {
		t.Errorf("String = %q, want %q", got, mcpmod.ModuleName)
	}
}

func TestLoaderLoadReturnsTheMigrationError(t *testing.T) {
	a := &loaderTestAssets{db: emptyStore(t)}

	pool, err := a.db.DB()
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	if err := pool.Close(); err != nil {
		t.Fatalf("close pool: %v", err)
	}

	mod, err := Loader{}.Load(nil, a, testLogger())
	if err == nil {
		t.Fatalf("Load over a closed store succeeded")
	}
	if mod != nil {
		t.Errorf("Load returned a module beside the error")
	}
}

// doneProbe is a context that tells when something starts waiting on Done.
type doneProbe struct {
	context.Context

	// waiting closes the first time Done is called.
	waiting chan struct{}
	once    sync.Once
}

func newDoneProbe() (*doneProbe, context.CancelFunc) {
	inner, cancel := context.WithCancel(context.Background())
	return &doneProbe{Context: inner, waiting: make(chan struct{})}, cancel
}

func (p *doneProbe) Done() <-chan struct{} {
	p.once.Do(func() { close(p.waiting) })
	return p.Context.Done()
}

func TestModuleRunWithNoBindBlocksUntilTheContextIsDone(t *testing.T) {
	mod := &Module{config: Config{BindMCP: ""}, log: testLogger()}

	// why: the input context lacks the network zone, so only Run can add it.
	probe, cancel := newDoneProbe()
	defer cancel()
	ctx := astral.NewContext(probe).ExcludeZone(astral.ZoneNetwork)
	if ctx.Zone().Is(astral.ZoneNetwork) {
		t.Fatalf("input context already carries the network zone")
	}

	finished := make(chan error, 1)
	go func() { finished <- mod.Run(ctx) }()

	select {
	case <-probe.waiting:
	case err := <-finished:
		t.Fatalf("Run returned %v before the context was done", err)
	}

	select {
	case err := <-finished:
		t.Fatalf("Run returned %v while the context was live", err)
	default:
	}

	cancel()
	if err := <-finished; err != nil {
		t.Fatalf("Run: %v", err)
	}

	if mod.ctx == nil {
		t.Fatalf("Run left the module context unset")
	}
	if !mod.ctx.Zone().Is(astral.ZoneNetwork) {
		t.Errorf("module context zone = %v, want it to include the network zone", mod.ctx.Zone())
	}
	if !errors.Is(mod.ctx.Err(), context.Canceled) {
		t.Errorf("module context error = %v, want it derived from the cancelled context", mod.ctx.Err())
	}
}

func TestModuleRunWithAnUnsupportedBindReturnsTheListenError(t *testing.T) {
	mod := &Module{config: Config{BindMCP: "nope:addr"}, log: testLogger()}

	err := mod.Run(astral.NewContext(nil))
	if !errors.Is(err, ipc.ErrUnsupportedProtocol) {
		t.Fatalf("Run error = %v, want %v", err, ipc.ErrUnsupportedProtocol)
	}
}
