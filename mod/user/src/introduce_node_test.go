package user_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
)

// note: these tests run the introducing member and the introduced node in one
// process (core/nodetest). The member dials the node at the tcp endpoint
// AddEndpoint gives it, and the node never dials the member.

// unsyncedMembers returns a and b, members of one user that never synced, and
// the user: b joined through c, a node claimed with the user's words that then
// went away, so a and b joined through different carriers. a knows the
// endpoint of b, and neither lists the other.
func unsyncedMembers(t *testing.T) (a, b *nodetest.Node, userID *astral.Identity) {
	t.Helper()
	a = nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	waitActiveContract(t, a)
	c := runClaimed(t, string(claim.Mnemonic))
	b = nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	b.AddEndpoint(c)
	joinWhileUserAnswers(t, b, c, c)
	settleJoins(t, c, b)
	c.Stop()

	if a.InSwarm(b.Identity()) || b.InSwarm(a.Identity()) {
		t.Fatal("a and b list each other before they meet")
	}
	a.AddEndpoint(b)
	return a, b, claim.Identity
}

// TestExchangeMembershipGivesEachMemberTheOthersBeforeAFollow: a and b, two
// members that never synced, exchange memberships (user.exchange_membership,
// as user.introduce runs it). Once the exchange returns, each set holds the
// other's membership: b's from the answer, which a added, and a's from the
// query, which b added. Neither came from a follow, which neither node could
// run before the exchange.
func TestExchangeMembershipGivesEachMemberTheOthersBeforeAFollow(t *testing.T) {
	a, b, _ := unsyncedMembers(t)

	ctx, cancel := netContext()
	defer cancel()
	if err := a.Modules().Find("user").(*usersrc.Module).ExchangeMembershipForTest(ctx, b.Identity()); err != nil {
		t.Fatalf("user.exchange_membership of %v with %v: %v", a.Identity(), b.Identity(), err)
	}

	if !swarmStoreOf(t, a).Has(resolveID(t, activeContractOf(b))) {
		t.Error("the set of a lacks the membership of b")
	}
	if !swarmStoreOf(t, b).Has(resolveID(t, activeContractOf(a))) {
		t.Error("the set of b lacks the membership of a")
	}
}

// TestIntroduceMakesTwoMembersMeetThroughSwarmState: a and b are members of
// one user that never synced and joined through different carriers
// (unsyncedMembers). user.introduce on a for b answers an ack only once both
// rosters list both, and each holds the other's membership as a SwarmState
// entry, the same entry the other holds.
func TestIntroduceMakesTwoMembersMeetThroughSwarmState(t *testing.T) {
	a, b, userID := unsyncedMembers(t)

	ctx, cancel := netContext()
	defer cancel()
	if err := userOn(a, a, userID).Introduce(ctx, b.Identity()); err != nil {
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
	err := userOn(a, a, activeContractOf(a).Issuer).Introduce(ctx, x.Identity())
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
// node that generated the words, and r holds the user key that signed it. Its
// claim is its membership, so r needs no join, and its own join is refused
// (TestRestoredFromWordsNodeIsRefusedASecondMembership).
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
	if err := userOn(r, r, claim.Identity).Introduce(ctx, m.Identity()); err != nil {
		t.Fatalf("user.introduce of %v on %v: %v", m.Identity(), r.Identity(), err)
	}

	if !m.InSwarm(r.Identity()) || !r.InSwarm(m.Identity()) {
		t.Fatalf("after the ack m lists r: %v, r lists m: %v; want both", m.InSwarm(r.Identity()), r.InSwarm(m.Identity()))
	}
	if !swarmStoreOf(t, m).Has(resolveID(t, activeContractOf(r))) {
		t.Fatal("the set of m does not hold the membership r holds")
	}
}

// TestIntroduceAnswersErrorForUnreachableTarget: user.introduce on a for y, a
// node of the same user that a knows no endpoint for, answers an error with
// route not found once the route wait passes, not an ack. Neither set
// changes, and neither node lists the other.
func TestIntroduceAnswersErrorForUnreachableTarget(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	waitActiveContract(t, a)
	y := runClaimed(t, string(claim.Mnemonic))
	storeA, storeY := swarmStoreOf(t, a), swarmStoreOf(t, y)
	beforeA, beforeY := sortedIDs(storeA), sortedIDs(storeY)

	ctx, cancel := netContext()
	defer cancel()
	start := time.Now()
	err := userOn(a, a, claim.Identity).Introduce(ctx, y.Identity())
	if err == nil || !strings.Contains(err.Error(), "route not found") {
		t.Fatalf("user.introduce of an unreachable node answered %v; want route not found", err)
	}
	if took := time.Since(start); took < usersrc.JoinWaitForTest {
		t.Fatalf("the refusal came after %v; want after the %v route wait", took, usersrc.JoinWaitForTest)
	}

	if got := sortedIDs(storeA); !slices.Equal(got, beforeA) {
		t.Errorf("a holds %v; want %v, nothing added", got, beforeA)
	}
	if got := sortedIDs(storeY); !slices.Equal(got, beforeY) {
		t.Errorf("y holds %v; want %v, nothing added", got, beforeY)
	}
	if a.InSwarm(y.Identity()) || y.InSwarm(a.Identity()) {
		t.Error("a and y list each other")
	}
}
