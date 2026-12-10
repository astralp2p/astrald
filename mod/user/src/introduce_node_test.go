package user_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core/nodetest"
)

// note: these tests run the introducing member and the introduced node in one
// process (core/nodetest). The member dials the node at the tcp endpoint
// AddEndpoint gives it, and the node never dials the member.

// introduceOn calls user.introduce of target on n as caller and returns the
// refusal, or nil for the ack.
func introduceOn(ctx *astral.Context, n *nodetest.Node, caller, target *astral.Identity) error {
	ch, err := clientOn(n, n, caller).QueryChannel(ctx, user.OpIntroduce, query.Args{"identity": target.String()})
	if err != nil {
		return err
	}
	defer ch.Close()
	return ch.Switch(channel.ExpectAck, channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
}

// TestIntroduceMakesTwoMembersMeetThroughSwarmState: a and b are members of
// one user that never synced: b joined through c, a node claimed with the
// user's words that then went away, and a knows neither. user.introduce on a
// for b answers an ack only once both rosters list both, and each holds the
// other's membership as a SwarmState entry, the same entry the other holds.
func TestIntroduceMakesTwoMembersMeetThroughSwarmState(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	waitActiveContract(t, a)
	c := runClaimed(t, string(claim.Mnemonic))
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	b.AddEndpoint(c)
	joinWhileUserAnswers(t, b, c, c)
	settleJoins(t, c, b)
	c.Stop()

	if a.InSwarm(b.Identity()) || b.InSwarm(a.Identity()) {
		t.Fatal("a and b list each other before the introduction")
	}
	a.AddEndpoint(b)
	ctx, cancel := netContext()
	defer cancel()
	if err := introduceOn(ctx, a, claim.Identity, b.Identity()); err != nil {
		t.Fatalf("user.introduce of %v on %v: %v", b.Identity(), a.Identity(), err)
	}

	if !a.InSwarm(b.Identity()) || !b.InSwarm(a.Identity()) {
		t.Fatalf("after the ack a lists b: %v, b lists a: %v; want both", a.InSwarm(b.Identity()), b.InSwarm(a.Identity()))
	}
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)
	if !storeA.Has(resolveID(t, activeContractOf(b))) || !storeB.Has(resolveID(t, activeContractOf(a))) {
		t.Fatal("the sets do not hold the memberships the two nodes hold")
	}
	nodetest.WaitFor(t, "a and b hold the same memberships", func() bool {
		return slices.Equal(membershipIDs(storeA), membershipIDs(storeB))
	})
}

// TestIntroduceToNonMemberAdmitsNothing: user.introduce on a for x, a node of
// another user, answers x's refusal; x admits nothing of a, a gets no entry,
// and neither lists the other.
func TestIntroduceToNonMemberAdmitsNothing(t *testing.T) {
	a := runClaimed(t, "")
	x := runClaimed(t, "")
	a.AddEndpoint(x)
	storeA, storeX := swarmStoreOf(t, a), swarmStoreOf(t, x)
	beforeA, beforeX := sortedIDs(storeA), sortedIDs(storeX)

	ctx, cancel := netContext()
	defer cancel()
	err := introduceOn(ctx, a, activeContractOf(a).Issuer, x.Identity())
	if err == nil || !strings.Contains(err.Error(), auth.ErrNotPermitted.Error()) {
		t.Fatalf("user.introduce of a node of another user answered %v; want %v", err, auth.ErrNotPermitted)
	}

	if got := sortedIDs(storeA); !slices.Equal(got, beforeA) {
		t.Errorf("a holds %v; want %v, nothing added", got, beforeA)
	}
	if got := sortedIDs(storeX); !slices.Equal(got, beforeX) {
		t.Errorf("x holds %v; want %v, nothing added", got, beforeX)
	}
	if a.InSwarm(x.Identity()) || x.InSwarm(a.Identity()) {
		t.Error("a and x list each other")
	}
}

// TestIntroduceTakesInNodeClaimedAgainWithTheWords: r, a node claimed again
// with the user's words, holds a membership the user key signed and no member
// holds. user.introduce on r for m, a member, answers an ack, m admits that
// membership by its anchor, and the two list each other.
//
// why this is intended: nothing in the membership tells it from the one of the
// node that generated the words, and r holds the user key, with which it can
// answer its own join through user.carry_join as well
// (TestRestoredFromWordsNodeJoinsAndAnswersItsOwnRequest).
func TestIntroduceTakesInNodeClaimedAgainWithTheWords(t *testing.T) {
	m := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := m.Bootstrap("")
	waitActiveContract(t, m)
	r := runClaimed(t, string(claim.Mnemonic))
	if m.InSwarm(r.Identity()) || r.InSwarm(m.Identity()) {
		t.Fatal("m and r list each other before the introduction")
	}

	r.AddEndpoint(m)
	ctx, cancel := netContext()
	defer cancel()
	if err := introduceOn(ctx, r, claim.Identity, m.Identity()); err != nil {
		t.Fatalf("user.introduce of %v on %v: %v", m.Identity(), r.Identity(), err)
	}

	if !m.InSwarm(r.Identity()) || !r.InSwarm(m.Identity()) {
		t.Fatalf("after the ack m lists r: %v, r lists m: %v; want both", m.InSwarm(r.Identity()), r.InSwarm(m.Identity()))
	}
	if !swarmStoreOf(t, m).Has(resolveID(t, activeContractOf(r))) {
		t.Fatal("the set of m does not hold the membership r holds")
	}
}
