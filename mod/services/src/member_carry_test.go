package services

import (
	"testing"

	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// A member of the swarm that is no manager carries a discovery to this node
// and receives open offerings alone, for as long as the follow is open.
//
// Spec: .ai/system/protocols/services/ops/services.discover.md#discovery-in-an-apps-name

// newMemberCarrySwarm is a recheck swarm in which B lets no node discover its
// services, so A carries to it as a plain member.
func newMemberCarrySwarm(t *testing.T) *visibilitySwarm {
	t.Helper()
	v := newRecheckSwarm(t)
	v.auth.setDiscoverers()
	return v
}

// carryQuery is the follow of player that A carries to B for the app.
func (v *visibilitySwarm) carryQuery() string {
	return "services.discover?services=player&follow=true&tagged=true&for=" + v.app.String()
}

func expectOpenFrom(t *testing.T, p *peer, provider *astral.Identity) {
	t.Helper()
	if u := expect[*services.TaggedUpdate](t, p); !bool(u.Open) || !u.Update.ProviderID.IsEqual(provider) {
		t.Fatalf("received %v from %v; want an open offering of %v", u.Open, u.Update.ProviderID, provider)
	}
}

// The stream B sends A holds open offerings alone: at first, when a provider
// registers, and when an offering turns private or open.
func TestMemberCarryFollowsOpenOfferingsAlone(t *testing.T) {
	v := newMemberCarrySwarm(t)
	advertise(t, v.b, "player&open=false", available)
	_, first := advertise(t, v.b, "player", available)

	c := open(t, v.b.OpDiscover, v.a.node.Identity(), v.carryQuery(), true)
	expectOpenFrom(t, c, first)
	expect[*astral.EOS](t, c)

	asked := make(chan struct{}, 1)
	advertise(t, v.b, "player&open=false", askedProvider(asked))
	waitAsked(t, asked)
	_, second := advertise(t, v.b, "player", available)
	expectOpenFrom(t, c, second)

	v.b.coord.SetPrivate(&services.PrivateList{Entries: []*services.PrivateEntry{{Service: "player", ProviderID: first}}})
	expectRemoved(t, c, first, services.CauseHidden)
	v.b.coord.SetPrivate(nil)
	expectOpenFrom(t, c, first)
	expectQuiet(t, c)
}

// A re-check leaves an open-only carry of a current member open.
func TestRecheckKeepsAMemberCarry(t *testing.T) {
	v := newMemberCarrySwarm(t)
	_, player := advertise(t, v.b, "player", available)
	c := open(t, v.b.OpDiscover, v.a.node.Identity(), v.carryQuery(), true)
	expectOpenFrom(t, c, player)
	expect[*astral.EOS](t, c)

	v.auth.indexed(contractFor(v.a.node.Identity()))
	v.auth.indexed(contractFor(v.app))
	expectQuiet(t, c)
}

// A member that leaves the swarm has its open-only carry closed.
func TestMemberCarryEndsWhenItsNodeLeaves(t *testing.T) {
	v := newMemberCarrySwarm(t)
	nodeA, nodeB := v.a.node.Identity(), v.b.node.Identity()
	userB := &swarmUser{swarm: []*astral.Identity{nodeA, nodeB}}
	v.b.User = userB
	_, player := advertise(t, v.b, "player", available)
	c := open(t, v.b.OpDiscover, nodeA, v.carryQuery(), true)
	expectOpenFrom(t, c, player)
	expect[*astral.EOS](t, c)

	userB.set([]*astral.Identity{nodeB}, nil)
	left := &events.Event{Data: &user.SwarmMemberLeft{NodeID: nodeA}}
	if err := v.b.ReceiveObject(&linkDrop{sender: nodeB, obj: left}); err != nil {
		t.Fatal(err)
	}
	expectEnd(t, c)

	c = open(t, v.b.OpDiscover, nodeA, v.carryQuery(), true)
	expect[*astral.ErrorMessage](t, c)
}

// userFollow opens the user's swarm follow of player on A. The user may
// discover every offering, so what it sees of B is what B sends A.
func (v *visibilitySwarm) userFollow(t *testing.T) *peer {
	t.Helper()
	userID := astral.GenerateIdentity()
	members := v.a.User.(*swarmUser)
	members.set(members.LocalSwarm(), userID)
	v.auth.grant(userID, "player", v.a.node.Identity())
	v.auth.grant(userID, "player", v.b.node.Identity())
	return open(t, v.a.OpDiscover, userID, "services.discover?services=player&reach=swarm&follow=true", false)
}

// A manager that becomes a plain member loses B's private offering on an open
// follow; the carry it opens again brings the open one alone.
func TestDemotedCarrierLosesPrivateOfferings(t *testing.T) {
	v := newRecheckSwarm(t)
	nodeA := v.a.node.Identity()
	_, private := advertise(t, v.b, "player&open=false", available)
	c := v.userFollow(t)
	expectUpdateFrom(t, c, private)
	expect[*astral.EOS](t, c)

	v.auth.setDiscoverers()
	v.auth.indexed(contractFor(nodeA))
	expectRemoved(t, c, private, services.CauseMemberLost)

	_, openP := advertise(t, v.b, "player", available)
	expectUpdateFrom(t, c, openP)
	expectQuiet(t, c)
}

// A plain member that becomes a manager receives B's private offering on an
// open follow, through the carry it opens again.
func TestPromotedCarrierReceivesPrivateOfferings(t *testing.T) {
	v := newMemberCarrySwarm(t)
	nodeA := v.a.node.Identity()
	_, private := advertise(t, v.b, "player&open=false", available)
	c := v.userFollow(t)
	expect[*astral.EOS](t, c)

	v.auth.setDiscoverers(nodeA)
	v.auth.indexed(contractFor(nodeA))
	expectUpdateFrom(t, c, private)
}
