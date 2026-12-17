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
