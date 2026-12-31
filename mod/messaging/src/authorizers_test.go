package messaging

import (
	"slices"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	messagingapi "github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type fakeNode struct {
	astral.Node
	id *astral.Identity
}

func (n fakeNode) Identity() *astral.Identity { return n.id }

// roleAuthority answers Authorize from handlers, with the manager role held by manager alone.
type roleAuthority struct {
	authmod.Module
	handlers []authmod.TypedHandler
}

func newRoleAuthority(manager *astral.Identity, handlers ...authmod.TypedHandler) *roleAuthority {
	a := &roleAuthority{handlers: append(handlers, authmod.Func[*user.SwarmManagerRole](
		func(_ *astral.Context, r *user.SwarmManagerRole) bool { return r.Actor().IsEqual(manager) },
	))}
	for _, h := range a.handlers {
		if b, ok := h.(interface{ Bind(authmod.Module) }); ok {
			b.Bind(a)
		}
	}
	return a
}

func (a *roleAuthority) Authorize(ctx *astral.Context, object astral.Object) bool {
	x, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	return slices.ContainsFunc(a.handlers, func(h authmod.TypedHandler) bool {
		return h.ActionType() == x.ObjectType() && h.Authorize(ctx, x)
	})
}

func TestAuthorizersAreTheMessagingRows(t *testing.T) {
	var got []string
	for _, h := range (&Module{}).Authorizers() {
		got = append(got, h.ActionType())
	}
	role, see, manage := messagingapi.HostedMailboxRole{}.ObjectType(), messagingapi.SeeMailboxAction{}.ObjectType(), messagingapi.ManageMailboxAction{}.ObjectType()
	if want := []string{role, see, see, manage}; !slices.Equal(got, want) {
		t.Fatalf("Authorizers asks %q; want %q", got, want)
	}
}

func TestManagerSeesMailboxesButManagesNone(t *testing.T) {
	node, manager, stranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := &Module{node: fakeNode{id: node}}
	authority := newRoleAuthority(manager, mod.Authorizers()...)
	ctx := astral.NewContext(nil)

	for _, c := range []struct {
		name                  string
		actor                 *astral.Identity
		hosted, sees, manages bool
	}{
		{"node", node, true, true, true},
		{"manager", manager, false, true, false},
		{"stranger", stranger, false, false, false},
		{"anyone", astral.Anyone, false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			check := authapi.NewCheck(c.actor)
			if got := authority.Authorize(ctx, &messagingapi.HostedMailboxRole{RoleCheck: authapi.RoleCheck{Check: check}}); got != c.hosted {
				t.Errorf("hosted_mailbox_role = %v; want %v", got, c.hosted)
			}
			if got := authority.Authorize(ctx, &messagingapi.SeeMailboxAction{Check: check}); got != c.sees {
				t.Errorf("messaging.see_mailbox = %v; want %v", got, c.sees)
			}
			if got := authority.Authorize(ctx, &messagingapi.ManageMailboxAction{Check: check}); got != c.manages {
				t.Errorf("messaging.manage_mailbox = %v; want %v", got, c.manages)
			}
		})
	}
}

func TestSendReceiveAndReadMailboxHaveNoLocalAuthorizer(t *testing.T) {
	for _, h := range (&Module{}).Authorizers() {
		switch h.ActionType() {
		case messagingapi.SendMessageAction{}.ObjectType(), messagingapi.ReceiveMessageAction{}.ObjectType(), messagingapi.ReadMailboxAction{}.ObjectType():
			t.Errorf("%v has a local authorizer; an external authority answers it", h.ActionType())
		}
	}
}

func TestAHostingContractGivesTheHostedMailboxRole(t *testing.T) {
	mod := testMessagingModule(t)
	authority := authorityOf(mod)
	authority.Add(mod.Authorizers()...)
	ctx := astral.NewContext(nil)

	holds := func(id *astral.Identity) bool {
		return authority.Authorize(ctx, &messagingapi.HostedMailboxRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(id)}})
	}

	if !holds(hostedParticipant(t, mod)) {
		t.Error("a participant whose mailbox the node hosts is refused its role")
	}
	if holds(astral.GenerateIdentity()) {
		t.Error("an identity with no hosting contract holds the role")
	}
	if !holds(mod.node.Identity()) {
		t.Error("the node is refused the role it holds without a contract")
	}
}

// TestAMailOperationAsksTheRoleOfAHostedCaller: every mail operation asks the mailbox role of a hosted caller and
// refuses the caller when the authority refuses the role.
func TestAMailOperationAsksTheRoleOfAHostedCaller(t *testing.T) {
	for _, op := range mailOps() {
		t.Run(op.name, func(t *testing.T) {
			mod := testMessagingModule(t)
			participant := hostedParticipant(t, mod)
			fake := mod.Auth.(*fakeAuth)
			fake.allow = false

			res := tryOp(t, op.op(mod), originQuery(participant, op.name+op.args, astral.OriginLocal), op.body)
			checkUnhosted(t, op, res, true)

			asked := fake.questions()
			if len(asked) == 0 {
				t.Fatal("asked the authority nothing")
			}
			role, ok := asked[len(asked)-1].(*messagingapi.HostedMailboxRole)
			if !ok || !role.Actor().IsEqual(participant) {
				t.Fatalf("last question %T for %v; want the role of the participant", asked[len(asked)-1], participant)
			}
		})
	}
}
