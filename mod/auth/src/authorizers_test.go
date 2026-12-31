package auth

import (
	"slices"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	shellapi "github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
)

func TestAuthorizersAreTheAuthRows(t *testing.T) {
	var got []string
	for _, h := range (&Module{}).Authorizers() {
		got = append(got, h.ActionType())
	}
	want := []string{authapi.ManageAuthorizerAction{}.ObjectType(), authapi.AskAuthorizationAction{}.ObjectType(), shellapi.SudoAction{}.ObjectType()}
	if !slices.Equal(got, want) {
		t.Fatalf("Authorizers asks %q; want %q", got, want)
	}
}

func TestOnlyTheNodeManagesAuthorizersWithoutAGrant(t *testing.T) {
	node := astral.GenerateIdentity()
	mod := testModule(t)
	mod.node = &identityNode{id: node}
	mod.Add(mod.Authorizers()...)
	ctx := astral.NewContext(nil)

	for actor, want := range map[*astral.Identity]bool{node: true, astral.GenerateIdentity(): false, astral.Anyone: false} {
		if got := mod.Authorize(ctx, &authapi.ManageAuthorizerAction{Check: authapi.NewCheck(actor)}); got != want {
			t.Errorf("manage_authorizer for %v = %v; want %v", actor, got, want)
		}
	}
}

func TestAnActorMaySudoOnlyToItself(t *testing.T) {
	mod := testModule(t)
	mod.Add(mod.Authorizers()...)
	ctx := astral.NewContext(nil)
	id, other, zero := astral.GenerateIdentity(), astral.GenerateIdentity(), &astral.Identity{}

	for _, c := range []struct {
		name      string
		actor, as *astral.Identity
		want      bool
	}{
		{"itself", id, id, true},
		{"another identity", id, other, false},
		{"the zero identity", id, zero, false},
		{"the zero identity as itself", zero, zero, false},
		{"anyone", astral.Anyone, astral.Anyone, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := mod.Authorize(ctx, &shellapi.SudoAction{Check: authapi.NewCheck(c.actor), AsID: c.as}); got != c.want {
				t.Fatalf("sudo %v as %v = %v; want %v", c.actor, c.as, got, c.want)
			}
		})
	}
}
