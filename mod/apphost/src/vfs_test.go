package apphost

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/vfs"
	vfssrc "github.com/astralp2p/astrald/mod/vfs/src"
	"github.com/astralp2p/astrald/resources"
	"gorm.io/gorm"
)

// recordingVFS records every identity and name it is asked to create a VFS for, and every evaluator it is asked to
// name.
type recordingVFS struct {
	vfs.Module
	mu         sync.Mutex
	ids        []*astral.Identity
	names      []string
	evaluators []string
}

func (r *recordingVFS) CreateVFS(id *astral.Identity, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, id)
	r.names = append(r.names, name)
	return nil
}

func (r *recordingVFS) SetEvaluator(id *astral.Identity, endpoint string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.evaluators = append(r.evaluators, id.String()+" "+endpoint)
	return nil
}

// endpointAuth builds an asker for an astral:// endpoint, as the auth module does, and nothing else. The vfs
// module checks an evaluator endpoint with it.
type endpointAuth struct{ authmod.Module }

func (endpointAuth) NewAuthorizeAsk(endpoint string, _ time.Duration) (authapi.AuthorizeAsk, error) {
	if !strings.HasPrefix(endpoint, "astral://") {
		return nil, errors.New("not an astral endpoint")
	}
	return nil, nil
}

// vfsAssets answers the module's database and no config file.
type vfsAssets struct {
	assets.Assets
	db *gorm.DB
}

func (a vfsAssets) Database() *gorm.DB { return a.db }

func (vfsAssets) LoadYAML(string, interface{}) error { return resources.ErrNotFound }

// realVFSRegistrar is a registrar over the real vfs module and an in-memory database of its own. It
// returns the database so a test reads what the module stored.
func realVFSRegistrar(t *testing.T) (*Module, *gorm.DB) {
	t.Helper()

	mod := hostingRegistrar(t)

	gdb, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	// note: every connection to :memory: opens its own database, so the pool holds one.
	sqlDB.SetMaxOpenConns(1)

	loaded, err := vfssrc.Loader{}.Load(mod.node, vfsAssets{db: gdb}, log.New(nil))
	if err != nil {
		t.Fatalf("load vfs: %v", err)
	}
	loaded.(*vfssrc.Module).Auth = endpointAuth{}
	mod.VFS = loaded.(vfs.Module)

	return mod, gdb
}

// findEvaluator returns the evaluator stored for id in vfs__identities, empty when id has no row.
func findEvaluator(t *testing.T, gdb *gorm.DB, id *astral.Identity) string {
	t.Helper()

	var rows []struct{ Evaluator string }
	if err := gdb.Table(vfs.DBPrefix+"identities").Where("identity = ?", id).Find(&rows).Error; err != nil {
		t.Fatalf("find the evaluator: %v", err)
	}
	if len(rows) == 0 {
		return ""
	}
	return rows[0].Evaluator
}

// countAppVolumes counts the VFSes other than the node's own, which the vfs module creates in its Load.
func countAppVolumes(t *testing.T, mod *Module, gdb *gorm.DB) int64 {
	t.Helper()

	var n int64
	if err := gdb.Table(vfs.DBPrefix+"volumes").Where("identity <> ?", mod.node.Identity()).Count(&n).Error; err != nil {
		t.Fatalf("count volumes: %v", err)
	}
	return n
}

func registerApp(t *testing.T, mod *Module) {
	t.Helper()

	w := newRecordingWriter()
	if err := register(t, mod, &apphost.RegisterRequest{}, w); err != nil {
		t.Fatalf("apphost.register refused: %v", err)
	}
	awaitClose(t, w)
}

// TestRegisterCreatesNoVFS: the app's first use creates its VFS, so a registration creates none, whatever its switches.
func TestRegisterCreatesNoVFS(t *testing.T) {
	mod, gdb := realVFSRegistrar(t)

	registerAppWith(t, mod, &apphost.RegisterRequest{})
	registerAppWith(t, mod, &apphost.RegisterRequest{Vfs: astral.NewBool(true)})
	registerAppWith(t, mod, &apphost.RegisterRequest{Vfs: astral.NewBool(false)})

	if n := countAppVolumes(t, mod, gdb); n != 0 {
		t.Fatalf("three registrations left %d VFSes; want none", n)
	}
}

// registerAppWith registers an app with req and returns its identity.
func registerAppWith(t *testing.T, mod *Module, req *apphost.RegisterRequest) *astral.Identity {
	t.Helper()

	w := newRecordingWriter()
	if err := register(t, mod, req, w); err != nil {
		t.Fatalf("apphost.register refused: %v", err)
	}
	awaitClose(t, w)

	tokens := issuedTokens(t, mod)
	if len(tokens) == 0 {
		t.Fatal("apphost.register issued no token")
	}
	return tokens[len(tokens)-1].Identity
}

// TestRegisterMakesTheAppItsOwnEvaluator: a request that omits both switches leaves the app with itself at
// vfs.authorize as its evaluator, and so does one that turns both on.
func TestRegisterMakesTheAppItsOwnEvaluator(t *testing.T) {
	mod, gdb := realVFSRegistrar(t)

	for name, req := range map[string]*apphost.RegisterRequest{
		"omitted": {},
		"on":      {Vfs: astral.NewBool(true), Evaluator: astral.NewBool(true)},
	} {
		app := registerAppWith(t, mod, req)

		want := "astral://" + app.String() + ":vfs.authorize"
		if got := findEvaluator(t, gdb, app); got != want {
			t.Fatalf("%v: the app has the evaluator %q; want %v", name, got, want)
		}
	}
}

// TestRegisterWithTheEvaluatorOffLeavesItEmpty: the app gets no evaluator.
func TestRegisterWithTheEvaluatorOffLeavesItEmpty(t *testing.T) {
	mod, gdb := realVFSRegistrar(t)

	app := registerAppWith(t, mod, &apphost.RegisterRequest{Evaluator: astral.NewBool(false)})

	if got := findEvaluator(t, gdb, app); got != "" {
		t.Fatalf("the app has the evaluator %q; want none", got)
	}
}

// TestRegisterNamesTheEvaluatorForTheTokenIdentity: the evaluator call carries the identity the token names and
// the endpoint of that identity.
func TestRegisterNamesTheEvaluatorForTheTokenIdentity(t *testing.T) {
	mod := hostingRegistrar(t)
	rec := &recordingVFS{}
	mod.VFS = rec

	app := registerAppWith(t, mod, &apphost.RegisterRequest{})

	want := app.String() + " astral://" + app.String() + ":vfs.authorize"
	if len(rec.evaluators) != 1 || rec.evaluators[0] != want {
		t.Fatalf("named evaluators %v; want %v", rec.evaluators, want)
	}
}

// TestProvisionAppCreatesNoVFS: the manager app, provisioned through ProvisionApp, gets no VFS.
func TestProvisionAppCreatesNoVFS(t *testing.T) {
	mod, gdb := realVFSRegistrar(t)

	if _, err := mod.ProvisionApp(astral.NewContext(nil), nil); err != nil {
		t.Fatalf("ProvisionApp: %v", err)
	}

	if n := countAppVolumes(t, mod, gdb); n != 0 {
		t.Fatalf("ProvisionApp left %d VFSes; want none", n)
	}
}

// vfsOps are the ops of the vfs module that the gate must refuse without a token.
var vfsOps = []string{
	"vfs.ls", "vfs.stat", "vfs.statfs", "vfs.read", "vfs.write", "vfs.mkdir",
	"vfs.move", "vfs.remove", "vfs.touch", "vfs.volumes", "vfs.create", "vfs.set_quota",
	"vfs.set_evaluator", "vfs.chtimes",
}

// TestGateRefusesEveryVFSOpWithoutAToken: a local session without a token reaches no vfs op, in
// any node state, with the default gate.
func TestGateRefusesEveryVFSOpWithoutAToken(t *testing.T) {
	cfg := defaultConfig()

	for _, op := range vfsOps {
		if gateLists(cfg.Gate.Tokenless, op) {
			t.Errorf("the token-less list names %v", op)
		}
		if gateLists(cfg.Gate.States.Unclaimed, op) || gateLists(cfg.Gate.States.Fresh, op) {
			t.Errorf("an unclaimed or fresh list names %v", op)
		}
	}

	ctx := astral.NewContext(nil)
	for _, state := range []string{user.StateFresh, user.StateUnclaimed, user.StateClaimed} {
		mod := stateModule(t, state)
		for _, op := range vfsOps {
			q := &astral.Query{QueryString: astral.String32(op)}
			if mod.gateAdmits(ctx, q, true) {
				t.Errorf("the gate admitted %v to a token-less session in state %v", op, state)
			}
		}
	}
}
