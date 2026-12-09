package user

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// note: Crypto and Objects are nil, so an Expel that passes its guards panics.

// heldBans counts the bans in the SwarmState of mod.
func heldBans(mod *Module) int {
	return len(expulsionsOf(mod.swarmState))
}

func TestExpelRequiresAnActiveContract(t *testing.T) {
	mod := &Module{swarmState: bareStore()}

	_, err := mod.Expel(astral.NewContext(nil), astral.GenerateIdentity())
	if !errors.Is(err, user.ErrNoActiveContract) {
		t.Fatalf("Expel err = %v, want %v", err, user.ErrNoActiveContract)
	}
	if n := heldBans(mod); n != 0 {
		t.Fatalf("the swarm state holds %d bans, want 0", n)
	}
}

func TestExpelRefusesTheSwarmUser(t *testing.T) {
	userID := astral.GenerateIdentity()
	mod := banModule(t, userID)

	_, err := mod.Expel(astral.NewContext(nil), userID)
	if err == nil || err.Error() != "cannot expel the swarm user" {
		t.Fatalf("Expel err = %v, want %q", err, "cannot expel the swarm user")
	}
	if n := heldBans(mod); n != 0 {
		t.Fatalf("the swarm state holds %d bans, want 0", n)
	}
}
