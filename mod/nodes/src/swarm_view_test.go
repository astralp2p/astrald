package nodes

import (
	"slices"

	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// why: core.Inject checks at run time that the user module is assignable to
// swarmView; this fails the build when the user module's methods drift.
var _ swarmView = usermod.Module(nil)

// swarmFake is a swarmView whose calls are closures.
// note: a call whose closure is nil panics; a test sets the closures it expects.
type swarmFake struct {
	identity   func() *astral.Identity
	localSwarm func() []*astral.Identity
	isMember   func(id *astral.Identity) bool
	held       func(id *astral.Identity) bool
	push       func(ctx *astral.Context, obj astral.Object)
}

func (s swarmFake) Identity() *astral.Identity              { return s.identity() }
func (s swarmFake) LocalSwarm() []*astral.Identity          { return s.localSwarm() }
func (s swarmFake) IsSwarmMember(id *astral.Identity) bool  { return s.isMember(id) }
func (s swarmFake) HeldMembership(id *astral.Identity) bool { return s.held(id) }

func (s swarmFake) PushToSiblings(ctx *astral.Context, obj astral.Object) { s.push(ctx, obj) }

// claimedBy is the swarm of a node claimed by user whose members are members;
// a nil user is an unclaimed node. A member holds a Membership, and so does
// no other node.
func claimedBy(user *astral.Identity, members ...*astral.Identity) swarmFake {
	isMember := func(id *astral.Identity) bool {
		return user != nil && slices.ContainsFunc(members, id.IsEqual)
	}
	return swarmFake{
		identity: func() *astral.Identity { return user },
		isMember: isMember,
		held:     isMember,
	}
}

// withFormer returns s in which each of former held a Membership and is no
// member, as a node whose Membership expired or that the user expelled.
func (s swarmFake) withFormer(former ...*astral.Identity) swarmFake {
	held := s.held
	s.held = func(id *astral.Identity) bool {
		return slices.ContainsFunc(former, id.IsEqual) || held(id)
	}
	return s
}
