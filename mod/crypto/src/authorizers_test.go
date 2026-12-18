package crypto

import (
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

func TestOnlyTheNodeRegistersASignerWithoutAGrant(t *testing.T) {
	node := astral.GenerateIdentity()
	mod := &Module{node: &identityNode{id: node}}

	handlers := mod.Authorizers()
	if len(handlers) != 1 || handlers[0].ActionType() != (authapi.RegisterSignerAction{}).ObjectType() {
		t.Fatalf("Authorizers = %v; want the register_signer row alone", handlers)
	}

	ctx := astral.NewContext(nil)
	for actor, want := range map[*astral.Identity]bool{node: true, astral.GenerateIdentity(): false, astral.Anyone: false} {
		if got := handlers[0].Authorize(ctx, &authapi.RegisterSignerAction{Action: authapi.NewAction(actor)}); got != want {
			t.Errorf("register_signer for %v = %v; want %v", actor, got, want)
		}
	}
}

// TestTheNodeIsRefusedByTheOpThoughItsRowPasses: the row lets the node pass without a contract, and the op still
// refuses a node caller, so a contract naming register_signer_action cannot make the node a signer.
func TestTheNodeIsRefusedByTheOpThoughItsRowPasses(t *testing.T) {
	mod, _ := newSignerModule()
	node := mod.node.Identity()

	if !mod.Authorizers()[0].Authorize(astral.NewContext(nil), &authapi.RegisterSignerAction{Action: authapi.NewAction(node)}) {
		t.Fatal("the node's row refuses the node")
	}

	ch := openBinding(t, mod, node, "")
	if refusal := expectObject[*astral.ErrorMessage](t, ch); refusal.Error() != authapi.ErrNotPermitted.Error() {
		t.Fatalf("refusal = %q", refusal)
	}
}
