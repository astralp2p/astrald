package user_test

import (
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/mod/crypto"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// note: these tests run a claimed carrier and an unclaimed joiner in one
// process (core/nodetest). The joiner dials the carrier at the tcp endpoint
// AddEndpoint gives it, so user.carry_join answers over a real link.

// TestCarryJoinStreamsRequestAndProposalToJoinerNode: an unclaimed node that
// calls user.carry_join on a claimed node gets the carrier's membership, a
// join request the carrier signed and the proposal of its membership, which
// the carrier holds in its set; its reply to the proposal enters the set as
// its signature. A second call gets the same request and no proposal, and
// ends with the membership the carrier assembles once the user approves the
// request on the carrier, which holds the user's key.
func TestCarryJoinStreamsRequestAndProposalToJoinerNode(t *testing.T) {
	carrier, _, joiner := runCarrierAndJoiner(t)
	store := swarmStoreOf(t, carrier)
	ctx, cancel := netContext()
	defer cancel()

	// why the leave: the call waits on the request until the user answers.
	errLeave := errors.New("leave")
	objs, err := carryJoinOn(ctx, joiner, carrier, func(obj astral.Object) (astral.Object, error) {
		switch o := obj.(type) {
		case *userapi.SignedContractProposal:
			return signAsNode(t, ctx, joiner, o.Contract), nil
		case *userapi.ContractSignature:
			return nil, errLeave
		}
		return nil, nil
	})
	if !errors.Is(err, errLeave) || len(objs) != 4 {
		t.Fatalf("carry_join = %v, got %v; want the membership of the carrier, a request, a proposal and a signature", err, objs)
	}
	if sc, ok := objs[0].(*auth.SignedContract); !ok || !resolveID(t, sc).IsEqual(resolveID(t, activeContractOf(carrier))) {
		t.Fatalf("got %v first; want the membership of the carrier", objs[0])
	}
	r := requireJoinRequest(t, objs[1], carrier.Identity(), joiner.Identity())
	p := requireJoinProposal(t, objs[2], r, carrier.Identity())
	signed := signatureIn(store, resolveID(t, p), joiner.Identity())
	if !store.Has(resolveID(t, r)) || !store.Has(resolveID(t, p)) || signed == nil {
		t.Fatal("the carrier does not hold the request, the proposal and the joiner's signature")
	}

	again, err := carryJoinOn(ctx, joiner, carrier, func(obj astral.Object) (astral.Object, error) {
		if s, ok := obj.(*userapi.ContractSignature); ok && s.Signer.IsEqual(joiner.Identity()) {
			approveAsUser(t, ctx, carrier, carrier.Identity(), resolveID(t, r))
		}
		return nil, nil
	})
	if err != nil {
		t.Fatalf("carry_join again: %v", err)
	}
	if len(again) < 3 || !resolveID(t, again[1]).IsEqual(resolveID(t, r)) || slices.ContainsFunc(again, isProposal) {
		t.Fatalf("the second call got %v; want the same request and no proposal", again)
	}
	m, ok := again[len(again)-1].(*auth.SignedContract)
	if !ok || !m.Subject.IsEqual(joiner.Identity()) || !m.Issuer.IsEqual(carrier.Identity()) || !m.RequestID.IsEqual(resolveID(t, r)) || !store.Has(resolveID(t, m)) {
		t.Fatalf("the second call ended with %v; want the joiner's membership in the carrier's set", again[len(again)-1])
	}
}

// approveAsUser approves the request id on n, which holds the user's key, as
// user.answer_request does for signer: it adds the entries AnswerAs returns.
func approveAsUser(t *testing.T, ctx *astral.Context, n *nodetest.Node, signer *astral.Identity, id *astral.ObjectID) {
	t.Helper()

	entries, err := usersOf(n).AnswerAs(ctx, signer, id, true)
	if err != nil {
		t.Fatalf("approve %v as %v: %v", id, signer, err)
	}
	for _, e := range entries {
		if _, err := usersOf(n).SwarmAdd(ctx, e); err != nil {
			t.Fatalf("add a %v: %v", e.ObjectType(), err)
		}
	}
}

// isProposal reports whether obj is a proposal.
func isProposal(obj astral.Object) bool {
	_, ok := obj.(*userapi.SignedContractProposal)
	return ok
}

// TestCarryJoinRefusesExpelledNodeOverRealLink: a node whose expulsion the
// carrier's set holds gets nothing over a link, and the carrier files nothing.
//
// note: the carrier pushes the ban at the link-up, and the node's answer
// closes the link (AdmitLink), so the refusal is the op's or the link's,
// whichever comes first; TestCarryJoinRefusesMemberAndExpelled proves the
// op's own. The link may also close after the call started and before the
// op's error reaches the node, and the call then ends with
// io.ErrUnexpectedEOF.
func TestCarryJoinRefusesExpelledNodeOverRealLink(t *testing.T) {
	carrier, userID, joiner := runCarrierAndJoiner(t)
	ctx, cancel := netContext()
	defer cancel()

	// why the set: user.expel also pushes the ban to its subject, and the
	// subject's answer closes the link the call needs.
	e := &userapi.Expulsion{Issuer: userID, Subject: joiner.Identity(), ExpelledAt: astral.Now()}
	sig, err := carrier.Modules().Find("crypto").(crypto.Module).Sign(ctx, secp256k1api.FromIdentity(userID), e)
	if err != nil {
		t.Fatalf("sign the expulsion as the user: %v", err)
	}
	if _, err := usersOf(carrier).SwarmAdd(ctx, &userapi.SignedExpulsion{Expulsion: e, IssuerSig: sig}); err != nil {
		t.Fatalf("add the expulsion: %v", err)
	}
	before := sortedIDs(swarmStoreOf(t, carrier))

	objs, err := carryJoinOn(ctx, joiner, carrier, nil)

	var rejected *astral.ErrRejected
	if err == nil || (err.Error() != userapi.ErrExpelled.Error() && !errors.As(err, &rejected) && !errors.Is(err, io.ErrUnexpectedEOF)) {
		t.Fatalf("carry_join = %v; want %v, a rejection or %v", err, userapi.ErrExpelled, io.ErrUnexpectedEOF)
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

// carryJoinOn calls user.carry_join for manage_user_data on carrier from
// joiner, passes got each object it gets when got is set, and returns the
// objects and the end of the call.
func carryJoinOn(ctx *astral.Context, joiner, carrier *nodetest.Node, got func(astral.Object) (astral.Object, error)) (objs []astral.Object, err error) {
	err = clientTo(joiner, carrier).CarryJoin(ctx, "manage_user_data", func(obj astral.Object) (astral.Object, error) {
		objs = append(objs, obj)
		if got == nil {
			return nil, nil
		}
		return got(obj)
	})
	return objs, err
}

// requireJoinRequest fails unless obj is an open join request for
// manage_user_data that carrier carries for joiner and signed with its node
// key.
func requireJoinRequest(t *testing.T, obj astral.Object, carrier, joiner *astral.Identity) *userapi.SignedJoinRequest {
	t.Helper()

	r, ok := obj.(*userapi.SignedJoinRequest)
	if !ok || r.IsNil() || !r.Carrier.IsEqual(carrier) || !r.Joiner.IsEqual(joiner) || r.Powers != "manage_user_data" {
		t.Fatalf("got %v; want a join request for manage_user_data of %v carried by %v", obj, joiner, carrier)
	}
	if !userapi.ValidRequestTimeout(r.FiledAt, r.Timeout) || !time.Now().Before(r.Timeout.Time()) {
		t.Fatalf("the request is open from %v to %v; want open now", r.FiledAt, r.Timeout)
	}
	if err := secp256k1mod.VerifyASN1(secp256k1api.FromIdentity(carrier), r.SignableHash(), r.CarrierSig); err != nil {
		t.Fatalf("the carrier did not sign the request: %v", err)
	}
	return r
}

// requireJoinProposal fails unless obj is the carrier's proposal of the
// membership that answers r: issuer admits the joiner with manage_user_data,
// for r, until a year after r was filed.
func requireJoinProposal(t *testing.T, obj astral.Object, r *userapi.SignedJoinRequest, issuer *astral.Identity) *userapi.SignedContractProposal {
	t.Helper()

	p, ok := obj.(*userapi.SignedContractProposal)
	if !ok || p.IsNil() || !p.ProposedBy.IsEqual(r.Carrier) {
		t.Fatalf("got %v; want a proposal by the carrier %v", obj, r.Carrier)
	}
	c := p.Contract
	switch {
	case !c.Issuer.IsEqual(issuer) || !c.Subject.IsEqual(r.Joiner):
		t.Fatalf("proposed %v -> %v; want %v -> %v", c.Issuer, c.Subject, issuer, r.Joiner)
	case len(c.Clauses) != 2 || !userapi.IsMembership(c) || len(c.HasClause(userapi.SwarmTrustedMemberRole{}.ObjectType())) == 0:
		t.Fatalf("proposed the permits %v; want the member and manage_user_data permits", c.Clauses)
	case c.RequestID == nil || !c.RequestID.IsEqual(resolveID(t, r)):
		t.Fatalf("proposed for the request %v; want %v", c.RequestID, resolveID(t, r))
	case !c.ExpiresAt.Time().Equal(r.FiledAt.Time().Add(usermod.DefaultContractValidity)):
		t.Fatalf("proposed until %v; want a year after %v", c.ExpiresAt, r.FiledAt)
	}
	if err := secp256k1mod.VerifyASN1(secp256k1api.FromIdentity(r.Carrier), p.SignableHash(), p.ProposedBySig); err != nil {
		t.Fatalf("the carrier did not sign the proposal: %v", err)
	}
	return p
}
