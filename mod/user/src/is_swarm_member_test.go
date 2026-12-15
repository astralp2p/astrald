package user

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestIsSwarmMember: a member with a Membership in force in SwarmState is a
// member; an expelled node, a node whose Membership expired, a stranger and
// the zero identity are not.
func TestIsSwarmMember(t *testing.T) {
	e := newMemberEnv(t)
	self, sibling, banned, lapsed, stranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t,
		memberContract(t, e.issuer, self),
		memberContract(t, e.issuer, sibling),
		memberContract(t, e.issuer, banned),
		memberContractFor(t, e.issuer, lapsed, -time.Minute),
	)
	seedBans(t, e.mod, sampleSigned(e.issuer, banned))

	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"this node", self, true},
		{"a sibling", sibling, true},
		{"an expelled node", banned, false},
		{"a node whose Membership expired", lapsed, false},
		{"a stranger", stranger, false},
		{"the zero identity", &astral.Identity{}, false},
		{"nil", nil, false},
	} {
		if got := e.mod.IsSwarmMember(c.id); got != c.want {
			t.Errorf("%s: IsSwarmMember = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestIsSwarmMemberOnAnUnclaimedNode: a node without an active contract has no
// swarm, so no identity is a member, even one whose Membership SwarmState
// holds.
func TestIsSwarmMemberOnAnUnclaimedNode(t *testing.T) {
	sibling := astral.GenerateIdentity()
	mod := withoutBans(&Module{swarmState: bareStore(), now: time.Now})
	if _, err := mod.swarmState.Add(astral.NewContext(nil), memberContract(t, astral.GenerateIdentity(), sibling)); err != nil {
		t.Fatal(err)
	}

	if mod.IsSwarmMember(sibling) {
		t.Fatal("an unclaimed node reports a member")
	}
}

// TestIsSwarmMemberFailsClosedWhileBansAreUnknown: before Run builds the ban
// set no Membership is known to be unbanned, so a node whose Membership is in
// force is no member and the swarm is empty; once the set is built, it is.
func TestIsSwarmMemberFailsClosedWhileBansAreUnknown(t *testing.T) {
	e := newMemberEnv(t)
	sibling := astral.GenerateIdentity()
	e.add(t, memberContract(t, e.issuer, sibling))
	e.mod.bans.Store(nil)

	if e.mod.IsSwarmMember(sibling) {
		t.Error("IsSwarmMember reported a member before the bans")
	}
	if swarm, err := e.mod.localSwarm(); !errors.Is(err, errBansUnknown) || len(swarm) != 0 {
		t.Errorf("localSwarm before the bans = %v, %v; want none, errBansUnknown", swarm, err)
	}

	e.mod.refreshBans()
	if !e.mod.IsSwarmMember(sibling) {
		t.Error("IsSwarmMember reported no member after the bans")
	}
}

// TestFormerUsersMembershipIsNoMember: a Membership that another user issued,
// such as one of this node's former user still in its SwarmState, makes no
// member and no node of the local swarm.
func TestFormerUsersMembershipIsNoMember(t *testing.T) {
	e := newMemberEnv(t)
	former, sibling := astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t, memberContract(t, former, sibling))

	if e.mod.IsSwarmMember(sibling) {
		t.Error("a Membership of a former user makes a member")
	}
	if swarm := e.mod.LocalSwarm(); len(swarm) != 0 {
		t.Errorf("LocalSwarm = %v; want none", swarm)
	}
}

// TestHeldMembershipOutlivesExpiryAndExpulsion: a node whose Membership
// expired, or that the user expelled, is no member (IsSwarmMember) and still
// holds a Membership (HeldMembership), as a member does. A node with a
// Membership of another user, a stranger and the zero identity hold none, and
// on an unclaimed node no identity does.
func TestHeldMembershipOutlivesExpiryAndExpulsion(t *testing.T) {
	e := newMemberEnv(t)
	sibling, banned, lapsed, foreign, stranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	e.add(t,
		memberContract(t, e.issuer, sibling),
		memberContract(t, e.issuer, banned),
		memberContractFor(t, e.issuer, lapsed, -time.Minute),
		memberContract(t, astral.GenerateIdentity(), foreign),
	)
	seedBans(t, e.mod, sampleSigned(e.issuer, banned))

	for _, c := range []struct {
		name         string
		id           *astral.Identity
		member, held bool
	}{
		{"a sibling", sibling, true, true},
		{"an expelled node", banned, false, true},
		{"a node whose Membership expired", lapsed, false, true},
		{"a node with another user's Membership", foreign, false, false},
		{"a stranger", stranger, false, false},
		{"the zero identity", &astral.Identity{}, false, false},
		{"nil", nil, false, false},
	} {
		if got := e.mod.IsSwarmMember(c.id); got != c.member {
			t.Errorf("%s: IsSwarmMember = %v, want %v", c.name, got, c.member)
		}
		if got := e.mod.HeldMembership(c.id); got != c.held {
			t.Errorf("%s: HeldMembership = %v, want %v", c.name, got, c.held)
		}
	}

	unclaimed := withoutBans(&Module{swarmState: bareStore(), now: time.Now})
	if _, err := unclaimed.swarmState.Add(astral.NewContext(nil), memberContract(t, astral.GenerateIdentity(), sibling)); err != nil {
		t.Fatal(err)
	}
	if unclaimed.HeldMembership(sibling) {
		t.Error("an unclaimed node reports a held Membership")
	}
}

// BenchmarkIsSwarmMember measures the per-frame cost of the inbound relay
// check on a 10-node swarm with one ban, over a SwarmState in memory that
// also holds 10k Memberships of another user, for a user-issued member and
// for a member on three node-issued links.
func BenchmarkIsSwarmMember(b *testing.B) {
	issuer, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := banModule(b, issuer)
	ctx := astral.NewContext(nil)
	add := func(sc *auth.SignedContract) {
		if _, err := mod.swarmState.Add(ctx, sc); err != nil {
			b.Fatal(err)
		}
	}
	for range 10_000 {
		add(memberContract(b, other, astral.GenerateIdentity()))
	}
	var last *astral.Identity
	for range 10 {
		last = astral.GenerateIdentity()
		add(memberContract(b, issuer, last))
	}
	chainIssuer, validity := issuer, time.Hour
	for range swarmstate.MaxNodeLinks {
		subject := astral.GenerateIdentity()
		for _, sc := range holderLink(b, chainIssuer, subject, validity, manageSwarmAction) {
			add(sc)
		}
		chainIssuer, validity = subject, validity-time.Minute
	}
	tip := astral.GenerateIdentity()
	add(memberContractFor(b, chainIssuer, tip, validity))
	seedBans(b, mod, sampleSigned(issuer, astral.GenerateIdentity()))

	for name, id := range map[string]*astral.Identity{"user-issued": last, "chain": tip} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				if !mod.IsSwarmMember(id) {
					b.Fatal("member not found")
				}
			}
		})
	}
}
