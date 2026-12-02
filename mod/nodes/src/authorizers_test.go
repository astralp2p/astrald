package nodes

import (
	"context"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

func TestAuthorizeRelayForGrantsOnlyOwnIdentity(t *testing.T) {
	self, other := astral.GenerateIdentity(), astral.GenerateIdentity()

	tests := []struct {
		name  string
		actor *astral.Identity
		forID *astral.Identity
		want  bool
	}{
		{"own identity", self, self, true},
		{"other identity", self, other, false},
		{"nil target", self, nil, false},
		// note: Identity.IsEqual treats two zero identities as equal.
		// note: auth.Authorize refuses a zero actor before any handler runs (mod/auth/src/authorize.go).
		// note: a zero-actor refusal added to AuthorizeRelayFor is valid hardening; this case flips then.
		{"zero actor for nil target", nil, nil, true},
	}

	mod := &Module{}
	ctx := astral.NewContext(context.Background())
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &nodes.RelayForAction{Action: auth.NewAction(tt.actor), ForID: tt.forID}
			if got := mod.AuthorizeRelayFor(ctx, a); got != tt.want {
				t.Errorf("AuthorizeRelayFor(actor %v, for %v) = %v; want %v", tt.actor, tt.forID, got, tt.want)
			}
		})
	}
}
