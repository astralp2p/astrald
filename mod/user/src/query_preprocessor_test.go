package user

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/nodes"
)

// TestPreprocessQueryAttachesNoProofForTheIssuer: no node relays as the user, so on a
// claimed node a query from the user carries no caller proof, as a query from this
// node or from a stranger does not.
func TestPreprocessQueryAttachesNoProofForTheIssuer(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)
	f.mod.Deps.Nodes = &linkedNodes{}

	for name, caller := range map[string]*astral.Identity{
		"the user":  userID,
		"this node": f.nodeID,
		"stranger":  astral.GenerateIdentity(),
	} {
		q := astral.Launch(astral.NewQuery(caller, astral.GenerateIdentity(), "objects.contains"))
		if err := f.mod.PreprocessQuery(core.NewQueryModifier(q)); err != nil {
			t.Fatalf("%s: PreprocessQuery: %v", name, err)
		}
		if v, ok := q.Extra.Get(nodes.ExtraCallerProof); ok {
			t.Errorf("%s: query carries caller proof %v; want none", name, v)
		}
	}
}
