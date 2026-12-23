package dir

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	dirapi "github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/assets"
	"gorm.io/gorm"
)

// aliasOp is a dir.set_alias query that binds its required arguments.
type aliasOp struct {
	name  string
	query string
}

// aliasOps lists dir.set_alias once per mode: setting an alias and
// clearing it with an empty value.
func aliasOps(subject *astral.Identity) []aliasOp {
	return []aliasOp{
		{"dir.set_alias set", "dir.set_alias?identity=" + subject.String() + "&alias=alice"},
		{"dir.set_alias clear", "dir.set_alias?identity=" + subject.String() + "&alias="},
	}
}

// note: the module is a bare struct with no database, so an op that reached past its check would panic.
func TestSetAliasRefusesCallerWithoutClauses(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range aliasOps(astral.GenerateIdentity()) {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority}}
			w := newRecordingWriter()

			err := route(t, mod.OpSetAlias, caller, op.query, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			actions := authority.recorded()
			if len(actions) != 1 {
				t.Fatalf("%s made %d authorization calls; want exactly 1", op.name, len(actions))
			}

			checkSetAliasAction(t, op.name, actions[0], caller)
		})
	}
}

// TestSetAliasAllowsGrantedCaller covers the granted path for both
// modes: a permitted caller sets an alias and then clears it, and each change
// lands in the alias table.
func TestSetAliasAllowsGrantedCaller(t *testing.T) {
	authority := &recordingAuth{verdict: true}
	mod := newAliasDir(t, authority)
	caller := astral.GenerateIdentity()
	subject := astral.GenerateIdentity()
	ops := aliasOps(subject)

	answerSetAlias(t, mod, caller, ops[0])
	if alias, err := mod.GetAlias(subject); err != nil || alias != "alice" {
		t.Fatalf("alias after set is %q (err %v); want alice", alias, err)
	}

	answerSetAlias(t, mod, caller, ops[1])
	if alias, err := mod.GetAlias(subject); err == nil {
		t.Fatalf("alias after clear is %q; want none", alias)
	}

	actions := authority.recorded()
	if len(actions) != 2 {
		t.Fatalf("set and clear made %d authorization calls; want 2", len(actions))
	}

	for i, op := range ops {
		checkSetAliasAction(t, op.name, actions[i], caller)
	}
}

// answerSetAlias routes one granted query and waits for the op to
// finish answering it.
func answerSetAlias(t *testing.T, mod *Module, caller *astral.Identity, op aliasOp) {
	t.Helper()

	w := newRecordingWriter()
	if err := route(t, mod.OpSetAlias, caller, op.query, w); err != nil {
		t.Fatalf("%s refused a granted caller: %v", op.name, err)
	}

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not finish answering a granted caller", op.name)
	}

	if w.written() == 0 {
		t.Fatalf("%s wrote nothing to a granted caller", op.name)
	}
}

// checkSetAliasAction fails the test unless the recorded action is a
// dir.SetAliasAction naming the caller as the actor.
func checkSetAliasAction(t *testing.T, name string, recorded auth.Authorizable, caller *astral.Identity) {
	t.Helper()

	action, ok := recorded.(*dirapi.SetAliasAction)
	if !ok {
		t.Fatalf("%s named %q; want %q", name, recorded.ObjectType(), (&dirapi.SetAliasAction{}).ObjectType())
	}

	if !action.Actor().IsEqual(caller) {
		t.Fatalf("%s named actor %v; want the caller %v", name, action.Actor(), caller)
	}
}

// newAliasDir returns a module over an in-memory alias table.
func newAliasDir(t *testing.T, authority *recordingAuth) *Module {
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

	if err := gdb.AutoMigrate(&dbAlias{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	return &Module{Deps: Deps{Auth: authority}, db: gdb}
}
