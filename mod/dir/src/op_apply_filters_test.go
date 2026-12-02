package dir

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// note: the filters mirror the ones Loader.Load registers; newResolveDir registers none.
func opApplyFiltersDir(t *testing.T) *Module {
	t.Helper()

	mod, nodeID := newResolveDir(t)
	mod.Auth = &recordingAuth{verdict: true}
	mod.SetFilter("all", astral.AllowAll)
	mod.SetFilter("localnode", func(id *astral.Identity) bool { return id.IsEqual(nodeID) })
	mod.SetFilter("nonzero", func(id *astral.Identity) bool { return id != nil && !id.IsZero() })

	return mod
}

func opApplyFiltersVerdict(t *testing.T, mod *Module, queryString string) bool {
	t.Helper()

	answer := receiveFirst(t, mod.OpApplyFilters, queryString)
	verdict, ok := answer.(*astral.Bool)
	if !ok {
		t.Fatalf("%s answered %T (%v); want a bool", queryString, answer, answer)
	}
	return bool(*verdict)
}

func TestOpApplyFiltersVerdict(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  bool
	}{
		{"localnode passes localnode", "dir.apply_filters?filters=localnode&identity=localnode", true},
		// note: receiveFirst calls with a freshly generated identity, so the caller is foreign.
		{"foreign caller fails localnode", "dir.apply_filters?filters=localnode", false},
		// note: only a real caller identity passes nonzero, so this case checks the fallback to the caller.
		{"caller identity used without identity arg", "dir.apply_filters?filters=nonzero", true},
		{"unknown filter skipped", "dir.apply_filters?filters=missing,all", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mod := opApplyFiltersDir(t)

			if got := opApplyFiltersVerdict(t, mod, tt.query); got != tt.want {
				t.Fatalf("%s answered %v; want %v", tt.query, got, tt.want)
			}
		})
	}
}

func TestOpApplyFiltersUnknownIdentity(t *testing.T) {
	mod := opApplyFiltersDir(t)

	const queryString = "dir.apply_filters?filters=all&identity=nobody"
	answer := receiveFirst(t, mod.OpApplyFilters, queryString)

	msg, ok := answer.(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("%s answered %T (%v); want an error_message", queryString, answer, answer)
	}
	if got, want := msg.Error(), "unknown identity: nobody"; got != want {
		t.Fatalf("%s answered error %q; want %q", queryString, got, want)
	}
}
