package dir

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	dirapi "github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/astral"
)

// readOp is a dir read, the action it asks and a query that binds its required arguments.
type readOp struct {
	name string
	op   func(*Module) any
	asks auth.Authorizable
	args string
}

func readOps() []readOp {
	return []readOp{
		{"dir.alias_map", func(m *Module) any { return m.OpAliasMap }, &dirapi.ListAliasesAction{}, ""},
		{"dir.filters", func(m *Module) any { return m.OpFilters }, &dirapi.ApplyFiltersAction{}, ""},
		{"dir.apply_filters", func(m *Module) any { return m.OpApplyFilters }, &dirapi.ApplyFiltersAction{}, "?filters=all"},
	}
}

// note: the module is a bare struct with no database, so dir.alias_map past its check would panic.
// note: dir.filters and dir.apply_filters answer from empty filter sets past the check, which the byte count catches.
func TestReadRefusesCallerWithoutClauses(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range readOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority}}
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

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

			if actions[0].ObjectType() != op.asks.ObjectType() {
				t.Fatalf("%s named %q; want %q", op.name, actions[0].ObjectType(), op.asks.ObjectType())
			}

			if !actions[0].Actor().IsEqual(caller) {
				t.Fatalf("%s named actor %v; want the caller %v", op.name, actions[0].Actor(), caller)
			}
		})
	}
}

func TestReadAnswersHolder(t *testing.T) {
	authority := &recordingAuth{verdict: true}
	mod := &Module{Deps: Deps{Auth: authority}}
	mod.filters.Set("all", func(*astral.Identity) bool { return true })
	w := newRecordingWriter()

	if err := route(t, mod.OpFilters, astral.GenerateIdentity(), "dir.filters", w); err != nil {
		t.Fatalf("dir.filters refused a caller holding the action: %v", err)
	}

	select {
	case <-w.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("dir.filters did not finish for a caller holding the action")
	}

	if w.written() == 0 {
		t.Fatal("dir.filters wrote nothing to a caller holding the action")
	}

	if n := len(authority.recorded()); n != 1 {
		t.Fatalf("dir.filters made %d authorization calls; want exactly 1", n)
	}
}
