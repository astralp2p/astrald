package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

var seeObjectsType = auth.SeeObjectsAction{}.ObjectType()

func seeObjectsAction(actor *astral.Identity) *auth.SeeObjectsAction {
	return &auth.SeeObjectsAction{Action: auth.NewAction(actor)}
}

// identityNode is an astral.Node that only answers Identity. Every other method
// panics on the embedded nil interface, so a handler that reaches past the
// identity check fails loudly rather than silently.
type identityNode struct {
	astral.Node
	id *astral.Identity
}

func (n *identityNode) Identity() *astral.Identity { return n.id }

// authorizeObjects asks the handlers LoadDependencies registers plain for the
// three object actions, AuthorizeSeeObjects and objectsAuthorizer, for actor's
// SeeObjects, StoreObjects and AdminObjects, and returns each answer by action.
func authorizeObjects(mod *Module, actor *astral.Identity) map[string]bool {
	a := auth.NewAction(actor)
	return map[string]bool{
		"SeeObjects":   mod.AuthorizeSeeObjects(nil, &auth.SeeObjectsAction{Action: a}),
		"StoreObjects": objectsAuthorizer[*auth.StoreObjectsAction](mod)(nil, &auth.StoreObjectsAction{Action: a}),
		"AdminObjects": objectsAuthorizer[*auth.AdminObjectsAction](mod)(nil, &auth.AdminObjectsAction{Action: a}),
	}
}

// TestAuthorizeObjectAccessGrantsTheNodeOnUnclaimedNode is the property the
// user-provisioning ceremony depends on: before any user or swarm exists, the
// node stores the derived user key and reads it back as itself. A local caller
// carrying no identity is promoted to the node (core/router.go), so the node's
// own identity is the actor the object actions must grant — the user branch (nil
// here) cannot match.
func TestAuthorizeObjectAccessGrantsTheNodeOnUnclaimedNode(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := &Module{node: &identityNode{id: nodeID}}

	for action, ok := range authorizeObjects(mod, nodeID) {
		if !ok {
			t.Errorf("the node must hold %v on an unclaimed node; provisioning stores and reads the user key before a user exists", action)
		}
	}

	for action, ok := range authorizeObjects(mod, astral.GenerateIdentity()) {
		if ok {
			t.Errorf("a caller that is neither the node nor the user holds %v", action)
		}
	}
}

// TestObjectsGrantUserNodeAndDataManagerReads pins the holders of the three
// object actions on a claimed node: the user identity and this node, and for
// SeeObjects a ManageUserDataAction holder too. A holder of ManageSwarmAction
// alone, a current swarm member, an expelled holder and a holder of another
// user's swarm are refused.
func TestObjectsGrantUserNodeAndDataManagerReads(t *testing.T) {
	mod, f := swarmFixture(t)

	for action, admitted := range map[string]string{
		"SeeObjects":   manageUserDataAction,
		"StoreObjects": "",
		"AdminObjects": "",
	} {
		for _, c := range f.cases(admitted) {
			if got := authorizeObjects(mod, c.actor)[action]; got != c.want {
				t.Errorf("%v for %s: authorized %v; want %v", action, c.name, got, c.want)
			}
		}
	}
}

// TestAuthorizeObjectAccessRefusesZeroActorOnUnclaimedNode pins the unclaimed-node
// case: the user identity is nil before a claim, and a nil or zero actor must not
// match it in any of the three object actions.
func TestAuthorizeObjectAccessRefusesZeroActorOnUnclaimedNode(t *testing.T) {
	mod := &Module{node: &identityNode{id: astral.GenerateIdentity()}}

	for name, actor := range map[string]*astral.Identity{
		"nil":  nil,
		"zero": {},
	} {
		for action, ok := range authorizeObjects(mod, actor) {
			if ok {
				t.Errorf("a %s actor holds %v on an unclaimed node", name, action)
			}
		}
	}
}

// TestMemberLosesObjectReadsOnSiblings pins the SeeObjects row through the
// real auth walk, with the SeeObjects handler registered as LoadDependencies
// registers it. The user, this node, a ManageUserDataAction holder and a
// holder of both management permits read objects as themselves; a Member, a
// holder of ManageSwarmAction alone and a ManageUserDataAction holder of
// another user's swarm are refused. A see_objects contract that a Member or a
// holder of ManageSwarmAction alone signs gives its subject nothing; the same
// contract signed by the user or by a ManageUserDataAction holder carries,
// since the holder clause answers at every hop (operator, 2026-12-14).
func TestMemberLosesObjectReadsOnSiblings(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(authmod.Func[*auth.SeeObjectsAction](mod.AuthorizeSeeObjects))
	swarmManager, dataManager, both := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, dataManager, time.Hour, manageUserDataAction)
	seedMember(t, authority, userID, both, time.Hour, manageSwarmAction, manageUserDataAction)
	seedMembership(t, authority, userID, member, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour, manageUserDataAction)

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"the user", userID, true},
		{"this node", nodeID, true},
		{"a ManageUserDataAction holder", dataManager, true},
		{"a holder of both management permits", both, true},
		{"a holder of ManageSwarmAction alone", swarmManager, false},
		{"a Member", member, false},
		{"a ManageUserDataAction holder of another user's swarm", outsider, false},
	} {
		if got := authority.Authorize(ctx, seeObjectsAction(c.id)); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}

	for _, c := range []struct {
		name   string
		signer *astral.Identity
		want   bool
	}{
		{"the user", userID, true},
		{"a ManageUserDataAction holder", dataManager, true},
		{"a holder of ManageSwarmAction alone", swarmManager, false},
		{"a Member", member, false},
	} {
		subject := astral.GenerateIdentity()
		indexPermit(t, authority, c.signer, subject, seeObjectsType, 0)
		if got := authority.Authorize(ctx, seeObjectsAction(subject)); got != c.want {
			t.Errorf("a see_objects contract from %s: authorized %v; want %v", c.name, got, c.want)
		}
	}
}
