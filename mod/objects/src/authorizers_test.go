package objects

import (
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

type testNode struct {
	astral.Node
	id *astral.Identity
}

func (n testNode) Identity() *astral.Identity { return n.id }

// TestEveryRowPassesTheNodeAlone: each handler of Authorizers passes the node and refuses another identity.
func TestEveryRowPassesTheNodeAlone(t *testing.T) {
	node := astral.GenerateIdentity()
	mod := &Module{node: testNode{id: node}}
	ctx := astral.NewContext(nil)

	for _, h := range mod.Authorizers() {
		a := astral.New(h.ActionType()).(authapi.Authorizable)
		a.SetActor(node)
		if !h.Authorize(ctx, a) {
			t.Errorf("%v refuses the node", h.ActionType())
		}
		a.SetActor(astral.GenerateIdentity())
		if h.Authorize(ctx, a) {
			t.Errorf("%v passes another identity", h.ActionType())
		}
	}
}
