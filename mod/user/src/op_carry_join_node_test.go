package user_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// note: these tests run a claimed carrier and an unclaimed joiner in one
// process (core/nodetest). The joiner dials the carrier at the tcp endpoint
// AddEndpoint gives it, so user.carry_join answers over a real link.

// TestCarryJoinStreamsRequestAndProposalToJoinerNode: an unclaimed node that
// calls user.carry_join on a claimed node gets the carrier's membership, a
// join request the carrier signed and the proposal of its membership, which
// the carrier holds in its set; a second call gets the same two.
func TestCarryJoinStreamsRequestAndProposalToJoinerNode(t *testing.T) {
	carrier, userID, joiner := runCarrierAndJoiner(t)
	ctx, cancel := netContext()
	defer cancel()

	objs, err := carryJoinOn(ctx, joiner, carrier, user.TierTrusted)
	if err != nil {
		t.Fatalf("carry_join: %v", err)
	}
	if len(objs) != 3 {
		t.Fatalf("got %v; want the membership of the carrier, a request and a proposal", objs)
	}
	if sc, ok := objs[0].(*auth.SignedContract); !ok || !resolveID(t, sc).IsEqual(resolveID(t, activeContractOf(carrier))) {
		t.Fatalf("got %v first; want the membership of the carrier", objs[0])
	}
	r := requireJoinRequest(t, objs[1], carrier.Identity(), joiner.Identity())
	p := requireJoinProposal(t, objs[2], r, userID)
	store := swarmStoreOf(t, carrier)
	if !store.Has(resolveID(t, r)) || !store.Has(resolveID(t, p)) {
		t.Fatal("the carrier does not hold the request and the proposal")
	}

	again, err := carryJoinOn(ctx, joiner, carrier, user.TierTrusted)
	if err != nil {
		t.Fatalf("carry_join again: %v", err)
	}
	if len(again) != 3 || !resolveID(t, again[1]).IsEqual(resolveID(t, r)) || !resolveID(t, again[2]).IsEqual(resolveID(t, p)) {
		t.Fatalf("the second call got %v; want the same request and proposal", again)
	}
}

// TestCarryJoinRefusesExpelledNodeOverRealLink: a node whose expulsion the
// carrier's set holds gets nothing over a link, and the carrier files nothing.
//
// note: the carrier pushes the ban at the link-up, and the node's answer
// closes the link (AdmitLink), so the refusal is the op's or the link's,
// whichever comes first; TestCarryJoinRefusesMemberAndExpelled proves the
// op's own.
func TestCarryJoinRefusesExpelledNodeOverRealLink(t *testing.T) {
	carrier, userID, joiner := runCarrierAndJoiner(t)
	ctx, cancel := netContext()
	defer cancel()

	// why the set: user.expel also pushes the ban to its subject, and the
	// subject's answer closes the link the call needs.
	e := &user.Expulsion{Issuer: userID, Subject: joiner.Identity(), ExpelledAt: astral.Now()}
	sig, err := carrier.Modules().Find("crypto").(cryptomod.Module).Sign(ctx, secp256k1.FromIdentity(userID), e)
	if err != nil {
		t.Fatalf("sign the expulsion as the user: %v", err)
	}
	if _, err := usersOf(carrier).SwarmAdd(ctx, &user.SignedExpulsion{Expulsion: e, IssuerSig: sig}); err != nil {
		t.Fatalf("add the expulsion: %v", err)
	}
	before := sortedIDs(swarmStoreOf(t, carrier))

	objs, err := carryJoinOn(ctx, joiner, carrier, user.TierMember)

	var rejected *astral.ErrRejected
	if err == nil || (err.Error() != user.ErrExpelled.Error() && !errors.As(err, &rejected)) {
		t.Fatalf("carry_join = %v; want %v or a rejection", err, user.ErrExpelled)
	}
	if len(objs) != 0 {
		t.Fatalf("got %v; want nothing", objs)
	}
	if after := sortedIDs(swarmStoreOf(t, carrier)); !slices.Equal(after, before) {
		t.Fatalf("the carrier holds %v; want %v, nothing filed", after, before)
	}
}

// runCarrierAndJoiner runs a claimed carrier and an unclaimed joiner that
// knows the tcp endpoint of the carrier. It returns the carrier, its user and
// the joiner.
func runCarrierAndJoiner(t *testing.T) (carrier *nodetest.Node, userID *astral.Identity, joiner *nodetest.Node) {
	t.Helper()

	carrier = nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	userID = carrier.Bootstrap("").Identity
	waitActiveContract(t, carrier)
	joiner = nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	joiner.AddEndpoint(carrier)
	return carrier, userID, joiner
}

// carryJoinOn calls user.carry_join at tier on carrier from joiner, and
// returns the objects it got and the end of the call.
func carryJoinOn(ctx *astral.Context, joiner, carrier *nodetest.Node, tier user.Tier) (objs []astral.Object, err error) {
	err = clientTo(joiner, carrier).CarryJoin(ctx, tier, func(obj astral.Object) (astral.Object, error) {
		objs = append(objs, obj)
		return nil, nil
	})
	return objs, err
}

// requireJoinRequest fails unless obj is an open trusted join request that
// carrier carries for joiner and signed with its node key.
func requireJoinRequest(t *testing.T, obj astral.Object, carrier, joiner *astral.Identity) *user.SignedJoinRequest {
	t.Helper()

	r, ok := obj.(*user.SignedJoinRequest)
	if !ok || r.IsNil() || !r.Carrier.IsEqual(carrier) || !r.Joiner.IsEqual(joiner) || r.Tier != user.TierTrusted {
		t.Fatalf("got %v; want a trusted join request of %v carried by %v", obj, joiner, carrier)
	}
	if !user.ValidRequestTimeout(r.FiledAt, r.Timeout) || !time.Now().Before(r.Timeout.Time()) {
		t.Fatalf("the request is open from %v to %v; want open now", r.FiledAt, r.Timeout)
	}
	if err := secp256k1sig.VerifyASN1(secp256k1.FromIdentity(carrier), r.SignableHash(), r.CarrierSig); err != nil {
		t.Fatalf("the carrier did not sign the request: %v", err)
	}
	return r
}

// requireJoinProposal fails unless obj is the carrier's proposal of the
// membership that answers r: userID admits the joiner as trusted alone, for
// r, until a year after r was filed.
func requireJoinProposal(t *testing.T, obj astral.Object, r *user.SignedJoinRequest, userID *astral.Identity) *user.SignedContractProposal {
	t.Helper()

	p, ok := obj.(*user.SignedContractProposal)
	if !ok || p.IsNil() || !p.ProposedBy.IsEqual(r.Carrier) {
		t.Fatalf("got %v; want a proposal by the carrier %v", obj, r.Carrier)
	}
	c := p.Contract
	switch {
	case !c.Issuer.IsEqual(userID) || !c.Subject.IsEqual(r.Joiner):
		t.Fatalf("proposed %v -> %v; want %v -> %v", c.Issuer, c.Subject, userID, r.Joiner)
	case !user.TierOnly(c, user.TierTrusted):
		t.Fatalf("proposed the permits %v; want trusted alone", c.Permits)
	case c.RequestID == nil || !c.RequestID.IsEqual(resolveID(t, r)):
		t.Fatalf("proposed for the request %v; want %v", c.RequestID, resolveID(t, r))
	case !c.ExpiresAt.Time().Equal(r.FiledAt.Time().Add(usermod.DefaultContractValidity)):
		t.Fatalf("proposed until %v; want a year after %v", c.ExpiresAt, r.FiledAt)
	}
	if err := secp256k1sig.VerifyASN1(secp256k1.FromIdentity(r.Carrier), p.SignableHash(), p.ProposedBySig); err != nil {
		t.Fatalf("the carrier did not sign the proposal: %v", err)
	}
	return p
}
