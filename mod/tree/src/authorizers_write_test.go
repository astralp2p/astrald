package tree

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	treeapi "github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/core/assets"
	"gorm.io/gorm"
)

// writeOp is a tree write and a query that binds its required arguments.
type writeOp struct {
	name  string
	op    func(*Module) any
	query string
}

// writeOps lists every tree op that changes state, once per write
// mode: single-value and batch sets, plain and recursive deletes.
func writeOps() []writeOp {
	set := func(m *Module) any { return m.OpSet }
	del := func(m *Module) any { return m.OpDelete }

	return []writeOp{
		{"tree.set single value", set, "tree.set?path=/cfg/key&type=string8&value=hello"},
		{"tree.set batch", set, "tree.set?path=/cfg/key"},
		{"tree.delete", del, "tree.delete?path=/cfg/key"},
		{"tree.delete recursive", del, "tree.delete?path=/cfg&recursive=true"},
	}
}

// note: the module is a bare struct, so an op that reached past its check would panic on a nil field.
func TestWriteRefusesCallerWithoutClauses(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range writeOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority}}
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.query, w)

			if err != nil {
				t.Fatalf("%s: route: %v", op.name, err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("%s answered %q to a caller holding no permits; want %q", op.name, got, want)
			}

			checkWriteAsked(t, op.name, authority, caller)
		})
	}
}

func TestWriteAllowsGrantedCaller(t *testing.T) {
	authority := &recordingAuth{verdict: true}
	mod := newWriteTree(t, authority)
	caller := astral.GenerateIdentity()
	w := newRecordingWriter()

	if err := route(t, mod.OpSet, caller, "tree.set?path=/cfg/key&type=string8&value=hello", w); err != nil {
		t.Fatalf("granted caller was refused: %v", err)
	}

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("tree.set did not finish answering a granted caller")
	}

	if w.written() == 0 {
		t.Fatal("tree.set wrote nothing to a granted caller")
	}

	checkWriteAsked(t, "tree.set", authority, caller)

	got, err := mod.Get(astral.NewContext(nil), "/cfg/key")
	if err != nil {
		t.Fatalf("read back /cfg/key: %v", err)
	}

	if s, ok := got.(*astral.String8); !ok || string(*s) != "hello" {
		t.Fatalf("tree holds %v at /cfg/key; want string8 hello", got)
	}
}

// checkWriteAsked fails the test unless the op made exactly one authorization call, for tree.WriteAction on /cfg/key or /cfg.
func checkWriteAsked(t *testing.T, name string, authority *recordingAuth, caller *astral.Identity) {
	t.Helper()

	actions := authority.recorded()
	if len(actions) != 1 {
		t.Fatalf("%s made %d authorization calls; want exactly 1", name, len(actions))
	}

	action, ok := actions[0].(*treeapi.WriteAction)
	if !ok {
		t.Fatalf("%s named %q; want %q", name, actions[0].ObjectType(), (&treeapi.WriteAction{}).ObjectType())
	}
	if path := string(action.Path); path != "/cfg/key" && path != "/cfg" {
		t.Fatalf("%s named path %q; want the path it writes", name, path)
	}

	if !action.Actor().IsEqual(caller) {
		t.Fatalf("%s named actor %v; want the caller %v", name, action.Actor(), caller)
	}
}

// newWriteTree returns a module over an in-memory tree database,
// with the database root mounted at "/" as the loader mounts it.
func newWriteTree(t *testing.T, authority *recordingAuth) *Module {
	t.Helper()

	gdb, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	// why: every pooled connection to ":memory:" opens its own empty database.
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	mod := &Module{
		Deps:      Deps{Auth: authority},
		db:        &DB{DB: gdb},
		nodeValue: map[int]*sig.Queue[astral.Object]{},
	}

	if err := mod.db.AutoMigrate(&dbNode{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	mod.mounts.Set("/", &Node{mod: mod})

	return mod
}
