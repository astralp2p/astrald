package user

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
)

var registerSignerType = auth.RegisterSignerAction{}.ObjectType()

func registerSignerAction(actor, keyOf *astral.Identity) *auth.RegisterSignerAction {
	return &auth.RegisterSignerAction{Action: auth.NewAction(actor), Key: secp256k1.FromIdentity(keyOf)}
}

// TestRegisterSignerIsNotGrantedByContract: the index refuses a
// register_signer contract, unconstrained or narrowed to a key, whoever signs
// it, so no subject registers a signer through one. The user registers a
// signer for any key as itself (Authorizers), and this node as the caller does not.
func TestRegisterSignerIsNotGrantedByContract(t *testing.T) {
	userID, nodeID, otherNode := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	app, narrowed, foreignApp := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(mod.registerSignerAuthorizer())

	cs := astral.NewBundle()
	if err := cs.Append(secp256k1.FromIdentity(narrowed)); err != nil {
		t.Fatalf("append key: %v", err)
	}
	refusePermit(t, authority, nodeID, app, registerSignerType, 0)
	refuseClause(t, authority, nodeID, narrowed, &auth.Clause{Type: astral.String8(registerSignerType), Constraints: cs})
	refusePermit(t, authority, otherNode, foreignApp, registerSignerType, 0)

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name  string
		actor *astral.Identity
		keyOf *astral.Identity
		want  bool
	}{
		{"the app, its own key", app, app, false},
		{"the app, another key", app, userID, false},
		{"the subject of a key-narrowed permit, that key", narrowed, narrowed, false},
		{"the subject of another node's permit", foreignApp, foreignApp, false},
		{"this node as the caller", nodeID, nodeID, false},
		{"the user", userID, userID, true},
	} {
		if got := authority.Authorize(ctx, registerSignerAction(c.actor, c.keyOf)); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}
