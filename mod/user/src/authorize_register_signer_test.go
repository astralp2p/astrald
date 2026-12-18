package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
)

func registerSignerAction(actor, keyOf *astral.Identity) *auth.RegisterSignerAction {
	return &auth.RegisterSignerAction{Action: auth.NewAction(actor), Key: secp256k1.FromIdentity(keyOf)}
}

// TestUserPassesRegisterSignerByContract: the user registers a signer for any
// key as itself and passes register_signer down a contract, so a
// hardware-signer app it signs for registers one. A contract from a manager
// or a stranger carries nothing, and the index refuses a key-narrowed clause.
func TestUserPassesRegisterSignerByContract(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	app, ofManager, ofStranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := authWalk(t, userID, nodeID)
	manager := astral.GenerateIdentity()
	seedMember(t, authority, userID, manager, time.Hour, managerRole)

	indexPermit(t, authority, userID, app, registerSignerType, 0)
	indexPermit(t, authority, manager, ofManager, registerSignerType, 0)
	indexPermit(t, authority, astral.GenerateIdentity(), ofStranger, registerSignerType, 0)
	cs := astral.NewBundle()
	if err := cs.Append(secp256k1.FromIdentity(app)); err != nil {
		t.Fatalf("append key: %v", err)
	}
	refuseClause(t, authority, userID, astral.GenerateIdentity(), &auth.Clause{Type: astral.String8(registerSignerType), Constraints: cs})

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name  string
		actor *astral.Identity
		want  bool
	}{
		{"the user", userID, true},
		{"the subject of the user's contract", app, true},
		{"a manager", manager, false},
		{"the subject of a manager's contract", ofManager, false},
		{"the subject of a stranger's contract", ofStranger, false},
	} {
		if got := authority.Authorize(ctx, registerSignerAction(c.actor, c.actor)); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}
