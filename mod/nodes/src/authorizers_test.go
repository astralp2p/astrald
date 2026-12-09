package nodes

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

// TestOwnIdentityRelayStillAdmitted: with no node relaying as the user, this handler is the
// one RelayFor rule. It admits an identity relaying for itself, where an app's relay chain
// ends, and refuses a relay for anyone else, the user included.
func TestOwnIdentityRelayStillAdmitted(t *testing.T) {
	app, member, userID := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := &Module{}

	cases := []struct {
		name         string
		actor, forID *astral.Identity
		want         bool
	}{
		{"an app for itself", app, app, true},
		{"a member for an app", member, app, false},
		{"a member for the user", member, userID, false},
	}

	for _, c := range cases {
		a := &nodes.RelayForAction{Action: auth.NewAction(c.actor), ForID: c.forID}
		if got := mod.AuthorizeRelayFor(nil, a); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}
