package indexing

import (
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/indexing"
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

// TestRegisterIndexerRefusesTheNode: the node holds RegisterIndexerAction to issue it to an app, and is refused as
// the caller.
func TestRegisterIndexerRefusesTheNode(t *testing.T) {
	f := newIndexerFixture(t)
	node := f.mod.node.Identity()
	f.auth.grant(&indexing.RegisterIndexerAction{}, node)

	out, err := f.query(node, "", "indexing.register_indexer?name=search")
	requireRefused(t, "indexing.register_indexer", out, err, authapi.ErrNotPermitted)
	if n := f.registrations(); n != 0 {
		t.Fatalf("%d registrations exist after the node was refused; want none", n)
	}
}
