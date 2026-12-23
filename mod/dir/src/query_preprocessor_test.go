package dir

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
)

// note: PreprocessQuery reads only the node identity and the filters, so the module holds no database.
func queryPreprocessorDir() (*Module, *astral.Identity) {
	nodeID := astral.GenerateIdentity()
	mod := &Module{}
	mod.node = &identityNode{id: nodeID}
	mod.SetFilter("all", astral.AllowAll)
	mod.SetFilter("localnode", func(id *astral.Identity) bool { return id.IsEqual(nodeID) })
	mod.SetFilter("deny", func(*astral.Identity) bool { return false })

	return mod, nodeID
}

func queryPreprocessorModifier(target *astral.Identity, extra any) *core.QueryModifier {
	q := astral.Launch(query.New(astral.GenerateIdentity(), target, "dir.resolve", nil))
	if extra != nil {
		q.Extra.Set("filters", extra)
	}
	return core.NewQueryModifier(q)
}

func TestPreprocessQuery(t *testing.T) {
	tests := []struct {
		name     string
		defaults []string
		toNode   bool
		extra    any
		want     error
	}{
		{"local node target bypasses deny default", []string{"deny"}, true, nil, nil},
		{"foreign target fails localnode default", []string{"localnode"}, false, nil, astral.ErrTargetNotAllowed},
		{"extra filters override default", []string{"localnode"}, false, []string{"all"}, nil},
		{"extra filters replace permissive default", []string{"all"}, false, []string{"localnode"}, astral.ErrTargetNotAllowed},
		{"empty extra keeps default", []string{"localnode"}, false, []string{}, astral.ErrTargetNotAllowed},
		{"non-list extra keeps default", []string{"localnode"}, false, "all", astral.ErrTargetNotAllowed},
		{"no default and no extra allows", nil, false, nil, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mod, nodeID := queryPreprocessorDir()
			mod.SetDefaultFilters(tt.defaults...)

			target := astral.GenerateIdentity()
			if tt.toNode {
				target = nodeID
			}

			err := mod.PreprocessQuery(queryPreprocessorModifier(target, tt.extra))
			if !errors.Is(err, tt.want) {
				t.Fatalf("PreprocessQuery = %v; want %v", err, tt.want)
			}
		})
	}
}
