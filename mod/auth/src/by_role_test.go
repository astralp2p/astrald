package auth

import (
	"slices"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// swarm is a module that brings only its authorizers.
type swarm struct{ user *astral.Identity }

func (*swarm) Run(*astral.Context) error { return nil }

func (s *swarm) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		authmod.Func[*user.SwarmManagerRole](s.isUser),
		authmod.ByRole[*user.SwarmManagerRole, *user.SwarmTrustedMemberRole](),
		authmod.ByRole[*user.SwarmTrustedMemberRole, *user.SwarmMemberRole](),
		authmod.ByRole[*user.SwarmMemberRole, *user.SeeSwarmAction](),
		authmod.ByRole[*user.SwarmManagerRole, *user.AdoptNodeAction](s.managerMayAdopt),
	}
}

func (s *swarm) isUser(_ *astral.Context, r *user.SwarmManagerRole) bool {
	return r.Actor().IsEqual(s.user)
}

func (s *swarm) managerMayAdopt(_ *astral.Context, a *user.AdoptNodeAction) bool {
	return !slices.Contains(a.Powers, astral.String8(user.SwarmManagerRole{}.ObjectType()))
}

func adoptNode(actor *astral.Identity, powers ...astral.String8) *user.AdoptNodeAction {
	return &user.AdoptNodeAction{Check: authapi.NewCheck(actor), NodeID: astral.GenerateIdentity(), Powers: powers}
}

func seeSwarm(actor *astral.Identity) *user.SeeSwarmAction {
	return &user.SeeSwarmAction{Action: authapi.NewAction(actor)}
}

func TestLoadedModuleAuthorizersAnswerAuthorize(t *testing.T) {
	mod := testModule(t)
	ctx := astral.NewContext(nil)
	s := &swarm{user: astral.GenerateIdentity()}
	if err := mod.addAuthorizers(s); err != nil {
		t.Fatalf("addAuthorizers: %v", err)
	}

	if !mod.Authorize(ctx, &user.SwarmManagerRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(s.user)}}) {
		t.Error("user: want the manager role from Func")
	}
	if !mod.Authorize(ctx, seeSwarm(s.user)) {
		t.Error("user: want see_swarm through member, trusted member and manager roles")
	}
	if mod.Authorize(ctx, seeSwarm(astral.GenerateIdentity())) {
		t.Error("stranger: want deny")
	}
}

func TestByRoleAsksTheRoleForTheAction(t *testing.T) {
	mod := testModule(t)
	actor := astral.GenerateIdentity()
	var asked *user.SwarmManagerRole
	mod.Add(
		authmod.Func[*user.SwarmManagerRole](func(_ *astral.Context, r *user.SwarmManagerRole) bool {
			asked = r
			return true
		}),
		authmod.ByRole[*user.SwarmManagerRole, *user.AdoptNodeAction](),
	)

	adopt := adoptNode(actor)
	if !mod.Authorize(astral.NewContext(nil), adopt) {
		t.Fatal("want allow")
	}
	if asked == nil || !asked.Actor().IsEqual(actor) || asked.AuthorizesFor != adopt {
		t.Fatalf("role asked %#v; want actor %v and AuthorizesFor the adopt action", asked, actor)
	}
}

func TestByRoleRefusesAnActionALimitRejects(t *testing.T) {
	accept := func(*astral.Context, *user.AdoptNodeAction) bool { return true }
	reject := func(*astral.Context, *user.AdoptNodeAction) bool { return false }
	s := &swarm{user: astral.GenerateIdentity()}
	makeManager := astral.String8(user.SwarmManagerRole{}.ObjectType())

	for _, c := range []struct {
		name   string
		limits []func(*astral.Context, *user.AdoptNodeAction) bool
		action *user.AdoptNodeAction
		want   bool
	}{
		{"no limit", nil, adoptNode(s.user), true},
		{"limit accepts", []func(*astral.Context, *user.AdoptNodeAction) bool{s.managerMayAdopt}, adoptNode(s.user), true},
		{"limit rejects", []func(*astral.Context, *user.AdoptNodeAction) bool{s.managerMayAdopt}, adoptNode(s.user, makeManager), false},
		{"one of two limits rejects", []func(*astral.Context, *user.AdoptNodeAction) bool{accept, reject}, adoptNode(s.user), false},
		{"nil limit", []func(*astral.Context, *user.AdoptNodeAction) bool{nil}, adoptNode(s.user), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod := testModule(t)
			mod.Add(
				authmod.Func[*user.SwarmManagerRole](s.isUser),
				authmod.ByRole[*user.SwarmManagerRole, *user.AdoptNodeAction](c.limits...),
			)
			if got := mod.Authorize(astral.NewContext(nil), c.action); got != c.want {
				t.Fatalf("Authorize = %v; want %v", got, c.want)
			}
		})
	}
}

func TestByRolePassesAHolderOfARoleClause(t *testing.T) {
	mod := admitModule(t)
	ctx := astral.NewContext(nil)
	s := &swarm{user: astral.GenerateIdentity()}
	if err := mod.addAuthorizers(s); err != nil {
		t.Fatalf("addAuthorizers: %v", err)
	}
	holder, leaf, stranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	manager := &authapi.Clause{Type: astral.String8(user.SwarmManagerRole{}.ObjectType())}
	for _, sc := range []*authapi.SignedContract{
		signedContract(s.user, holder, time.Hour, manager),
		signedContract(holder, leaf, time.Hour, manager),
	} {
		if err := mod.IndexContract(ctx, sc); err != nil {
			t.Fatalf("IndexContract: %v", err)
		}
	}

	if !mod.Authorize(ctx, adoptNode(holder)) {
		t.Error("holder: want allow through the user's role clause")
	}
	if !mod.Authorize(ctx, seeSwarm(holder)) {
		t.Error("holder: want see_swarm through roles backed by the clause's role")
	}
	if mod.Authorize(ctx, adoptNode(stranger)) {
		t.Error("stranger: want deny without the role")
	}
	if mod.Authorize(ctx, adoptNode(leaf)) {
		t.Error("leaf: want deny, a role clause at Delegation 0 is not passed on")
	}
}
