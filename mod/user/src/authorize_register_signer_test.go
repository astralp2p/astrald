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

// TestRegisterSignerNodeIssuedPermitAdmitsAppUnconstrainedOnly pins the issuer
// clause of RegisterSigner on the real walk. An unconstrained permit this node
// issued admits its subject for any key. A permit this node narrowed to a key
// admits nothing, because the action refuses every constrained permit. A
// permit another node issued and this node as the caller are refused. The user
// registers a signer for any key as itself (Authorizers).
func TestRegisterSignerNodeIssuedPermitAdmitsAppUnconstrainedOnly(t *testing.T) {
	userID, nodeID, otherNode := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	app, narrowed, foreignApp := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(mod.registerSignerAuthorizer())

	cs := astral.NewBundle()
	if err := cs.Append(secp256k1.FromIdentity(narrowed)); err != nil {
		t.Fatalf("append key: %v", err)
	}
	indexPermit(t, authority, nodeID, app, registerSignerType, 0)
	indexPermitObject(t, authority, nodeID, narrowed, &auth.Clause{Type: astral.String8(registerSignerType), Constraints: cs})
	indexPermit(t, authority, otherNode, foreignApp, registerSignerType, 0)

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name  string
		actor *astral.Identity
		keyOf *astral.Identity
		want  bool
	}{
		{"the app, its own key", app, app, true},
		{"the app, another key", app, userID, true},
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
