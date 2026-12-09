package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// identityNode is an astral.Node that only answers Identity. Every other method
// panics on the embedded nil interface, so a handler that reaches past the
// identity check fails loudly rather than silently.
type identityNode struct {
	astral.Node
	id *astral.Identity
}

func (n *identityNode) Identity() *astral.Identity { return n.id }

// authorizeObjects asks objectsAuthorizer, registered for each object action as
// LoadDependencies registers it, for actor's SeeObjects, StoreObjects and
// AdminObjects, and returns each answer by action.
func authorizeObjects(mod *Module, actor *astral.Identity) map[string]bool {
	a := auth.NewAction(actor)
	return map[string]bool{
		"SeeObjects":   objectsAuthorizer[*auth.SeeObjectsAction](mod)(nil, &auth.SeeObjectsAction{Action: a}),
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

// TestObjectsGrantUserAndNodeOnly pins the default holders of the three object
// actions on a claimed node: the user identity and this node. A current swarm
// member, an expelled member and a node of another user's swarm are refused.
func TestObjectsGrantUserAndNodeOnly(t *testing.T) {
	mod, f := swarmFixture(t)

	for _, c := range f.cases(false) {
		for action, got := range authorizeObjects(mod, c.actor) {
			if got != c.want {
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

// TestMemberLosesObjectReadsOnSiblings pins the SeeObjects row of the
// authorizers matrix through the real auth walk, with both SeeObjects handlers
// registered as LoadDependencies registers them. The user, this node, a
// Privileged and a Trusted node read objects as themselves; a Member and a
// Privileged node of another user's swarm are refused. A see_objects contract
// that a Member signs gives its subject nothing, and the same contract signed
// by the user carries.
func TestMemberLosesObjectReadsOnSiblings(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	authority.Add(objectsAuthorizer[*auth.SeeObjectsAction](mod), mod.trustedSeeObjectsAuthorizer())
	privileged, trusted := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	indexMembership(t, authority, userID, privileged, user.TierPrivilegedMember, time.Hour)
	indexMembership(t, authority, userID, trusted, user.TierTrusted, time.Hour)
	indexMembership(t, authority, userID, member, user.TierMember, time.Hour)
	indexMembership(t, authority, astral.GenerateIdentity(), outsider, user.TierPrivilegedMember, time.Hour)

	ctx := astral.NewContext(nil)
	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"the user", userID, true},
		{"this node", nodeID, true},
		{"a Privileged node", privileged, true},
		{"a Trusted node", trusted, true},
		{"a Member", member, false},
		{"a Privileged node of another user's swarm", outsider, false},
	} {
		if got := authority.Authorize(ctx, seeObjectsAction(c.id)); got != c.want {
			t.Errorf("%s: authorized %v; want %v", c.name, got, c.want)
		}
	}

	fromMember, fromUser := astral.GenerateIdentity(), astral.GenerateIdentity()
	indexPermit(t, authority, member, fromMember, seeObjectsType, 0)
	indexPermit(t, authority, userID, fromUser, seeObjectsType, 0)
	if authority.Authorize(ctx, seeObjectsAction(fromMember)) {
		t.Error("a see_objects contract from a Member authorized its subject")
	}
	if !authority.Authorize(ctx, seeObjectsAction(fromUser)) {
		t.Error("a see_objects contract from the user must carry")
	}
}
