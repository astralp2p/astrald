package user_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
)

// note: these tests run the adopting member and the adopted node in one
// process (core/nodetest). The member dials the node at the tcp endpoint
// AddEndpoint gives it, and the node's user.join calls user.carry_join back
// over that link.

// adoptOn calls user.adopt of target at tier on n as caller, and returns the
// membership it answers.
func adoptOn(ctx *astral.Context, n *nodetest.Node, caller, target *astral.Identity, tier user.Tier) (m *auth.SignedContract, err error) {
	ch, err := clientOn(n, n, caller).QueryChannel(ctx, user.OpAdopt, query.Args{"node": target.String(), "tier": tier})
	if err != nil {
		return nil, err
	}
	defer ch.Close()
	err = ch.Switch(channel.Expect(&m), channel.PassErrors, channel.FailOnEOF(), channel.WithContext(ctx))
	return m, err
}

// requireMembership fails unless m is a membership of subject at tier alone,
// issued by userID.
func requireMembership(t *testing.T, m *auth.SignedContract, userID, subject *astral.Identity, tier user.Tier) {
	t.Helper()
	if m.IsNil() || !m.Issuer.IsEqual(userID) || !m.Subject.IsEqual(subject) || !user.TierOnly(m.Contract, tier) {
		t.Fatalf("got %v; want a membership of %v at %v issued by %v", m, subject, tier, userID)
	}
}

// TestUserAdoptsUnclaimedNodeInOneCall: the user calls user.adopt for a fresh
// node on the member that holds the user key. The call alone claims the
// node: the member's set holds the join request it carries for the node, the
// proposal, the node's signature on it, the user's signature on it, which is
// the user's approval, and the membership the call returns; the node follows
// the member.
func TestUserAdoptsUnclaimedNodeInOneCall(t *testing.T) {
	a := runClaimed(t, "")
	userID := activeContractOf(a).Issuer
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.AddEndpoint(b)

	ctx, cancel := netContext()
	defer cancel()
	m, err := adoptOn(ctx, a, userID, b.Identity(), user.TierTrusted)
	if err != nil {
		t.Fatalf("user.adopt of %v on %v: %v", b.Identity(), a.Identity(), err)
	}
	requireMembership(t, m, userID, b.Identity(), user.TierTrusted)
	if active := activeContractOf(b); !resolveID(t, active).IsEqual(resolveID(t, m)) {
		t.Fatalf("the node's active contract is %v; want the membership user.adopt returned", active)
	}

	store := swarmStoreOf(t, a)
	r, ok := func() (*user.SignedJoinRequest, bool) {
		obj, _ := store.Get(m.RequestID)
		r, ok := obj.(*user.SignedJoinRequest)
		return r, ok
	}()
	if !ok || !r.Carrier.IsEqual(a.Identity()) || !r.Joiner.IsEqual(b.Identity()) {
		t.Fatalf("the membership answers %v; want a join request of %v that %v carries", m.RequestID, b.Identity(), a.Identity())
	}
	p := proposalIn(store, a.Identity(), m.RequestID)
	if p == nil || signatureIn(store, resolveID(t, p), b.Identity()) == nil || signatureIn(store, resolveID(t, p), userID) == nil {
		t.Fatal("the member does not hold the proposal and the signatures of the node and the user on it")
	}
	if !store.Has(resolveID(t, m)) {
		t.Fatal("the member does not hold the membership")
	}

	bStore := swarmStoreOf(t, b)
	nodetest.WaitFor(t, "the node pulls the membership of the member", func() bool {
		return bStore.Has(resolveID(t, activeContractOf(a)))
	})
	settleJoins(t, a, b)
}

// TestAdoptThroughMemberWithoutKeyWaitsForTheUser: the user calls user.adopt
// on a member that does not hold the user key. The node signs the proposal,
// and the request stays open, with no answer of the user, until the user
// approves it on the node that holds the key; user.adopt then returns the
// membership that answer signed.
func TestAdoptThroughMemberWithoutKeyWaitsForTheUser(t *testing.T) {
	a := runClaimed(t, "")
	c := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	c.AddEndpoint(a)
	joinWhileUserAnswers(t, c, a, a)
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	c.AddEndpoint(b)

	requireAdoptWaitsForTheUser(t, c, a, activeContractOf(a).Issuer, b.Identity())
	settleJoins(t, a, c, b)
}

// TestAdoptByAnotherCallerWaitsForTheUser: a caller other than the user, whom
// the member that holds the user key grants the AdminSwarm action, calls
// user.adopt on that member. The member does not sign as the user: the
// request stays open, with no answer of the user, until the user approves it
// with user.answer_request.
//
// why: only the user's own call is the approval; an approval for every
// caller that passes AdminSwarm would give a delegate the user's signature
// on a membership of its choosing.
func TestAdoptByAnotherCallerWaitsForTheUser(t *testing.T) {
	a := runClaimed(t, "")
	delegate := astral.GenerateIdentity()
	authOf(a).Add(authmod.Func[*user.AdminSwarmAction](func(_ *astral.Context, action *user.AdminSwarmAction) bool {
		return action.Actor().IsEqual(delegate)
	}))
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.AddEndpoint(b)

	requireAdoptWaitsForTheUser(t, a, a, delegate, b.Identity())
	settleJoins(t, a, b)
}

// requireAdoptWaitsForTheUser calls user.adopt of target at the member tier
// on carrier as caller. It fails unless target signs the proposal of its
// membership on carrier, the request then stays open with no answer of the
// user until the user approves it on keyNode, and user.adopt returns the
// membership that answer signed.
func requireAdoptWaitsForTheUser(t *testing.T, carrier, keyNode *nodetest.Node, caller, target *astral.Identity) {
	t.Helper()
	userID := activeContractOf(keyNode).Issuer

	ctx, cancel := netContext()
	defer cancel()
	type adopted struct {
		m   *auth.SignedContract
		err error
	}
	result := make(chan adopted, 1)
	go func() {
		m, err := adoptOn(ctx, carrier, caller, target, user.TierMember)
		result <- adopted{m, err}
	}()

	store := swarmStoreOf(t, carrier)
	var proposal *astral.ObjectID
	nodetest.WaitFor(t, "the node signs the proposal of its membership on the member", func() bool {
		ids := joinRequestsOf(store, target)
		if len(ids) != 1 {
			return false
		}
		if p := proposalIn(store, carrier.Identity(), ids[0]); p != nil {
			proposal = resolveID(t, p)
		}
		return proposal != nil && signatureIn(store, proposal, target) != nil
	})
	select {
	case r := <-result:
		t.Fatalf("user.adopt returned %v, %v before the user answered", r.m, r.err)
	case <-time.After(500 * time.Millisecond):
	}
	if signatureIn(store, proposal, userID) != nil {
		t.Fatal("the member signed as the user before the user answered")
	}

	answer, ok := keyNode.AnswerAsUser(userID, target, user.TierMember, true).(*user.ContractSignature)
	if !ok {
		t.Fatalf("the user answered %v; want a signature", answer)
	}
	r := <-result
	if r.err != nil {
		t.Fatalf("user.adopt of %v on %v: %v", target, carrier.Identity(), r.err)
	}
	requireMembership(t, r.m, userID, target, user.TierMember)
	if !bytes.Equal(r.m.IssuerSig.Data, answer.Sig.Data) {
		t.Fatal("the membership does not carry the signature the user answered with")
	}
}

// TestAdoptOfExpelledNodeIsRefused: a node that holds its own expulsion by
// the user refuses the invitation of a member that lacks the ban, once the
// member shows its membership. The node signs nothing and stays unclaimed,
// so no membership of it can be assembled.
//
// note: the node was claimed from the user's words and expelled while the
// member never saw it, so the member holds neither its membership nor its
// ban; a member that holds the ban refuses the adoption itself
// (TestAdoptRefusesTargetThatIsAlreadyAMember).
// note: the member files its request and proposal before it shows its
// membership, as user.carry_join does for every joiner.
func TestAdoptOfExpelledNodeIsRefused(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	waitActiveContract(t, a)
	b := runClaimed(t, string(claim.Mnemonic))

	ctx, cancel := netContext()
	defer cancel()
	e := &user.Expulsion{Issuer: claim.Identity, Subject: b.Identity(), ExpelledAt: astral.Now()}
	sig, err := b.Modules().Find("crypto").(cryptomod.Module).Sign(ctx, secp256k1.FromIdentity(claim.Identity), e)
	if err != nil {
		t.Fatalf("sign the expulsion as the user: %v", err)
	}
	if _, err := usersOf(b).SwarmAdd(ctx, &user.SignedExpulsion{Expulsion: e, IssuerSig: sig}); err != nil {
		t.Fatalf("add the expulsion: %v", err)
	}
	nodetest.WaitFor(t, "the node leaves the swarm", func() bool { return activeContractOf(b) == nil })
	a.AddEndpoint(b)

	_, err = adoptOn(ctx, a, claim.Identity, b.Identity(), user.TierMember)
	if err == nil || !strings.Contains(err.Error(), user.ErrExpelled.Error()) {
		t.Fatalf("user.adopt = %v; want %v", err, user.ErrExpelled)
	}
	if active := activeContractOf(b); active != nil {
		t.Fatalf("the node is claimed with %v; want unclaimed", active)
	}
	store := swarmStoreOf(t, a)
	if n, m := signaturesOf(store, b.Identity()), membershipsOf(store, b.Identity()); n != 0 || m != 0 {
		t.Fatalf("the member holds %d signatures and %d memberships of the node; want none", n, m)
	}
}

// TestAdoptOfClaimedNodeIsRefused: a node claimed by another user answers the
// invitation user.ErrAlreadyClaimed, and the member files nothing for it.
func TestAdoptOfClaimedNodeIsRefused(t *testing.T) {
	a := runClaimed(t, "")
	userID := activeContractOf(a).Issuer
	b := runClaimed(t, "")
	before := activeContractOf(b)
	a.AddEndpoint(b)

	ctx, cancel := netContext()
	defer cancel()
	_, err := adoptOn(ctx, a, userID, b.Identity(), user.TierMember)
	if err == nil || !strings.Contains(err.Error(), user.ErrAlreadyClaimed.Error()) {
		t.Fatalf("user.adopt = %v; want %v", err, user.ErrAlreadyClaimed)
	}
	if after := activeContractOf(b); !resolveID(t, after).IsEqual(resolveID(t, before)) {
		t.Fatalf("the node's active contract is %v; want %v", after, before)
	}
	if ids := joinRequestsOf(swarmStoreOf(t, a), b.Identity()); len(ids) != 0 {
		t.Fatalf("the member filed %v; want nothing", ids)
	}
}
