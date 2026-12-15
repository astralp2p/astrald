package swarmstate

import (
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
)

// sign returns the hash signature of k on body.
func sign(t *testing.T, k key, body crypto.SignableObject) *crypto.Signature {
	t.Helper()
	sig, err := secp256k1sig.SignASN1(k.priv, body.SignableHash())
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

// requestOpenFor returns a contract request filer files and signs for
// identity, open for d.
func requestOpenFor(t *testing.T, filer key, identity *astral.Identity, d time.Duration) *user.SignedContractRequest {
	t.Helper()
	r := user.NewContractRequest(filer.id, identity, []*auth.Permit{{Action: astral.String8(otherAction)}})
	r.Timeout = astral.Time(r.FiledAt.Time().Add(d))
	return &user.SignedContractRequest{ContractRequest: r, FiledBySig: sign(t, filer, r)}
}

func contractRequest(t *testing.T, filer key) *user.SignedContractRequest {
	t.Helper()
	return requestOpenFor(t, filer, newKey().id, user.RequestTimeout)
}

func expelRequest(t *testing.T, filer key, subject *astral.Identity) *user.SignedExpelRequest {
	t.Helper()
	r := user.NewExpelRequest(filer.id, subject)
	return &user.SignedExpelRequest{ExpelRequest: r, FiledBySig: sign(t, filer, r)}
}

// joinRequest returns the request carrier files and signs for joiner.
func joinRequest(t *testing.T, carrier key, joiner *astral.Identity) *user.SignedJoinRequest {
	t.Helper()
	now := astral.Now()
	r := &user.JoinRequest{Joiner: joiner, Carrier: carrier.id, FiledAt: now, Timeout: user.RequestDeadline(now)}
	return &user.SignedJoinRequest{JoinRequest: r, CarrierSig: sign(t, carrier, r)}
}

func approval(t *testing.T, issuer key, requestID *astral.ObjectID) *user.SignedApproval {
	t.Helper()
	a := user.NewApproval(issuer.id, requestID)
	return &user.SignedApproval{Approval: a, IssuerSig: sign(t, issuer, a)}
}

func decline(t *testing.T, issuer key, requestID *astral.ObjectID) *user.SignedDecline {
	t.Helper()
	d := user.NewDecline(issuer.id, requestID)
	return &user.SignedDecline{Decline: d, IssuerSig: sign(t, issuer, d)}
}

// proposedContract returns an unsigned contract from issuer to subject.
func proposedContract(issuer, subject key) *auth.Contract {
	return &auth.Contract{
		Issuer:    issuer.id,
		Subject:   subject.id,
		Permits:   []*auth.Permit{{Action: astral.String8(otherAction)}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}
}

func proposal(t *testing.T, proposer key, c *auth.Contract) *user.SignedContractProposal {
	t.Helper()
	p := &user.ContractProposal{Contract: c, ProposedBy: proposer.id}
	return &user.SignedContractProposal{ContractProposal: p, ProposedBySig: sign(t, proposer, p)}
}

// partySig returns the signature of signer on the contract p proposes.
func partySig(t *testing.T, signer key, p *user.SignedContractProposal) *user.ContractSignature {
	t.Helper()
	return &user.ContractSignature{ProposalID: mustID(t, p), Signer: signer.id, Sig: sign(t, signer, p.Contract)}
}

// requestCases cover the request kinds of the user module and of a module,
// which rest on their signer, the filer or the carrier of a JoinRequest, as a
// member.
func requestCases(t *testing.T, u, m key) []anchorCase {
	x := newKey()
	inSet := []astral.Object{membership(t, u, m)}
	return []anchorCase{
		{"ContractRequestFiledByMember", inSet, contractRequest(t, m), Accept},
		{"ContractRequestFiledByNonMemberNotYet", inSet, contractRequest(t, x), NotYet},
		{"ExpelRequestFiledByMember", inSet, expelRequest(t, m, x.id), Accept},
		{"ExpelRequestFiledByNonMemberNotYet", inSet, expelRequest(t, x, m.id), NotYet},
		{"ModuleRequestFiledByMember", inSet, moduleRequest(t, m), Accept},
		{"ModuleRequestFiledByNonMemberNotYet", inSet, moduleRequest(t, x), NotYet},
		{"JoinRequestCarriedByMember", inSet, joinRequest(t, m, x.id), Accept},
		// why: the joiner is named and does not sign, so a member as joiner
		// anchors nothing.
		{"JoinRequestOfMemberCarriedByNonMemberNotYet", inSet, joinRequest(t, x, m.id), NotYet},
		{"JoinRequestCarriedByItsJoinerRejected", inSet, joinRequest(t, m, m.id), Reject},
		{"RequestOpenPastRequestTimeoutRejected", inSet, requestOpenFor(t, m, newKey().id, 2*user.RequestTimeout), Reject},
		{"RequestTimingOutBeforeFilingRejected", inSet, requestOpenFor(t, m, newKey().id, -time.Minute), Reject},
		{"RequestWithoutBodyRejected", inSet, &user.SignedExpelRequest{}, Reject},
		{"RequestWithNilPermitRejected", inSet, requestWithNilPermit(t, m), Reject},
	}
}

// requestWithNilPermit returns a contract request filer files and signs with
// a nil entry among its permits.
func requestWithNilPermit(t *testing.T, filer key) *user.SignedContractRequest {
	t.Helper()
	r := user.NewContractRequest(filer.id, newKey().id, []*auth.Permit{{Action: astral.String8(otherAction)}, nil})
	return &user.SignedContractRequest{ContractRequest: r, FiledBySig: sign(t, filer, r)}
}

// answerCases cover Approval and Decline, which rest on the user or a member,
// and ContractProposal, which rests on a member.
func answerCases(t *testing.T, u, m key) []anchorCase {
	x := newKey()
	inSet := []astral.Object{membership(t, u, m)}
	requestID := mustID(t, contractRequest(t, m))
	nilPermit := &auth.Contract{Issuer: m.id, Subject: x.id, Permits: []*auth.Permit{nil}}
	return []anchorCase{
		{"ApprovalByUser", nil, approval(t, u, requestID), Accept},
		{"ApprovalByMember", inSet, approval(t, m, requestID), Accept},
		{"ApprovalByNonMemberNotYet", inSet, approval(t, x, requestID), NotYet},
		{"DeclineByUser", nil, decline(t, u, requestID), Accept},
		{"DeclineByMember", inSet, decline(t, m, requestID), Accept},
		{"DeclineByNonMemberNotYet", inSet, decline(t, x, requestID), NotYet},
		{"ApprovalWithoutBodyRejected", inSet, &user.SignedApproval{}, Reject},
		{"ProposalByMember", inSet, proposal(t, m, proposedContract(m, x)), Accept},
		{"ProposalByNonMemberNotYet", inSet, proposal(t, x, proposedContract(m, x)), NotYet},
		{"ProposalWithoutContractRejected", inSet, &user.SignedContractProposal{
			ContractProposal: &user.ContractProposal{ProposedBy: m.id}}, Reject},
		{"ProposalWithNilPermitRejected", inSet, &user.SignedContractProposal{
			ContractProposal: &user.ContractProposal{Contract: nilPermit, ProposedBy: m.id}}, Reject},
	}
}

// signatureCases cover ContractSignature, which rests on its proposal and is
// the one entry whose signature admission verifies.
func signatureCases(t *testing.T, u, m key) []anchorCase {
	x := newKey()
	member := membership(t, u, m)
	p := proposal(t, m, proposedContract(m, x))
	withProposal := []astral.Object{member, p}
	forged := &user.ContractSignature{ProposalID: mustID(t, p), Signer: m.id, Sig: sign(t, x, p.Contract)}
	onMembership := &user.ContractSignature{ProposalID: mustID(t, member), Signer: m.id, Sig: sign(t, m, p.Contract)}
	return []anchorCase{
		{"SignatureOfIssuer", withProposal, partySig(t, m, p), Accept},
		// note: the subject need not be a member; the proposal anchors it.
		{"SignatureOfSubject", withProposal, partySig(t, x, p), Accept},
		{"SignatureBeforeProposalNotYet", []astral.Object{member}, partySig(t, m, p), NotYet},
		{"ForgedSignatureRejected", withProposal, forged, Reject},
		{"SignatureOfNonPartyRejected", withProposal, partySig(t, newKey(), p), Reject},
		{"SignatureOnEntryNotProposalRejected", withProposal, onMembership, Reject},
		{"SignatureWithoutSigRejected", withProposal,
			&user.ContractSignature{ProposalID: mustID(t, p), Signer: m.id}, Reject},
	}
}

// anchoredStore returns a store of the swarm of u that verifies entries as the
// user module does and holds the membership of m.
func anchoredStore(t *testing.T, u, m key) *Store {
	t.Helper()
	s := New(newMemFiles(), testKinds(), verifyEntry, AdmitAnchored(testKinds(), u.id, verifySig))
	if _, err := s.Add(astral.NewContext(nil), membership(t, u, m)); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSignatureBeforeProposalIsNotYet(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	s := anchoredStore(t, u, m)
	ctx := astral.NewContext(nil)
	p := proposal(t, m, proposedContract(m, x))
	sig := partySig(t, x, p)

	if _, err := s.Add(ctx, sig); !errors.Is(err, ErrNotYet) {
		t.Fatalf("Add before the proposal: %v, want ErrNotYet", err)
	}
	if s.Head() != 1 {
		t.Fatalf("head %v, want 1", s.Head())
	}

	if _, err := s.Add(ctx, p); err != nil {
		t.Fatal(err)
	}
	id, err := s.Add(ctx, sig)
	if err != nil {
		t.Fatalf("Add after the proposal: %v", err)
	}
	if !s.Has(id) {
		t.Error("signature not in the set")
	}
}

func TestSignatureBySignerNotAPartyRejected(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	s := anchoredStore(t, u, m)
	ctx := astral.NewContext(nil)
	p := proposal(t, m, proposedContract(m, x))
	if _, err := s.Add(ctx, p); err != nil {
		t.Fatal(err)
	}

	// note: the signer is a member and its signature on the body verifies;
	// only the party check refuses it.
	if _, err := s.Add(ctx, partySig(t, newKey(), p)); !errors.Is(err, ErrRejected) {
		t.Errorf("Add of a non-party's signature: %v, want ErrRejected", err)
	}
	other := newKey()
	if _, err := s.Add(ctx, membership(t, u, other)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, partySig(t, other, p)); !errors.Is(err, ErrRejected) {
		t.Errorf("Add of a member's signature on a contract it is not party to: %v, want ErrRejected", err)
	}
	if s.Head() != 3 {
		t.Errorf("head %v, want 3", s.Head())
	}
}

// TestApprovalFromNonMemberDropped checks that the store keeps nothing of an
// approval no member signs, and keeps the approval of any member, whatever
// auth later says of its power.
func TestApprovalFromNonMemberDropped(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	files := newMemFiles()
	s := New(files, testKinds(), verifyEntry, AdmitAnchored(testKinds(), u.id, verifySig))
	hooks := &added{}
	s.OnAdded(hooks.hook)
	ctx := astral.NewContext(nil)
	if _, err := s.Add(ctx, membership(t, u, m)); err != nil {
		t.Fatal(err)
	}
	requestID, err := s.Add(ctx, contractRequest(t, m))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Add(ctx, approval(t, x, requestID)); !errors.Is(err, ErrNotYet) {
		t.Fatalf("Add of a non-member's approval: %v, want ErrNotYet", err)
	}
	if n := len(files.snapshot()); s.Head() != 2 || n != 2 || hooks.count() != 2 {
		t.Fatalf("head %v, files %v, hooks %v; want 2, 2, 2", s.Head(), n, hooks.count())
	}

	if _, err := s.Add(ctx, approval(t, m, requestID)); err != nil {
		t.Errorf("Add of a member's approval: %v", err)
	}
}

// TestEntrySignedByAnotherKeyRejected checks that SigningOf pairs each kind
// with the key whose signature it carries: the same entry signed by another
// key, a JoinRequest's joiner included, fails the store's checks.
func TestEntrySignedByAnotherKeyRejected(t *testing.T) {
	u, m, x := newKey(), newKey(), newKey()
	requestID := mustID(t, contractRequest(t, m))
	entries := []astral.Object{
		contractRequest(t, m), expelRequest(t, m, x.id), moduleRequest(t, m), joinRequest(t, m, x.id),
		approval(t, m, requestID), decline(t, m, requestID), proposal(t, m, proposedContract(m, x)),
	}

	for _, obj := range entries {
		s := anchoredStore(t, u, m)
		if _, err := s.Add(astral.NewContext(nil), signedBy(t, obj, x)); !errors.Is(err, ErrRejected) {
			t.Errorf("%v signed by another key: %v, want ErrRejected", obj.ObjectType(), err)
		}
		if _, err := s.Add(astral.NewContext(nil), obj); err != nil {
			t.Errorf("%v signed by its signer: %v", obj.ObjectType(), err)
		}
	}
}

// signedBy returns obj, a singly signed entry, with the signature of k on its
// body in place of its own.
func signedBy(t *testing.T, obj astral.Object, k key) astral.Object {
	t.Helper()
	s, _ := testKinds().SigningOf(obj)
	sig := sign(t, k, s.Body)
	switch e := obj.(type) {
	case *user.SignedContractRequest:
		return &user.SignedContractRequest{ContractRequest: e.ContractRequest, FiledBySig: sig}
	case *user.SignedExpelRequest:
		return &user.SignedExpelRequest{ExpelRequest: e.ExpelRequest, FiledBySig: sig}
	case *testRequest:
		return &testRequest{ModuleBody: e.ModuleBody, Sig: sig}
	case *user.SignedJoinRequest:
		return &user.SignedJoinRequest{JoinRequest: e.JoinRequest, CarrierSig: sig}
	case *user.SignedApproval:
		return &user.SignedApproval{Approval: e.Approval, IssuerSig: sig}
	case *user.SignedDecline:
		return &user.SignedDecline{Decline: e.Decline, IssuerSig: sig}
	case *user.SignedContractProposal:
		return &user.SignedContractProposal{ContractProposal: e.ContractProposal, ProposedBySig: sig}
	}
	t.Fatalf("%v is not singly signed", obj.ObjectType())
	return nil
}

// TestAnyPullOrderConverges adds the same entries in many orders, as pulls
// and loads deliver them, and checks that every order ends with the same set:
// each entry with its anchors, and none of the entries that rest on no anchor
// or carry a bad signature.
func TestAnyPullOrderConverges(t *testing.T) {
	u := newKey()
	entries, want := swarmEntries(t, u)
	admit := AdmitAnchored(testKinds(), u.id, verifySig)
	rng := rand.New(rand.NewPCG(1, 2))

	for run := range 16 {
		order := slices.Clone(entries)
		rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		if got := pullAll(t, admit, order); !slices.Equal(got, want) {
			t.Errorf("run %v: pulled set %v, want %v", run, got, want)
		}
		if got := loadAll(t, admit, order); !slices.Equal(got, want) {
			t.Errorf("run %v: loaded set %v, want %v", run, got, want)
		}
	}
}

// swarmEntries returns entries of every kind, some of them never admissible,
// and the sorted IDs of the set they converge to. A management chain runs
// from the user through four holders, and a holder issues a Membership whose
// subject files a request: the fourth node-issued link is one beyond
// MaxNodeLinks (c9_grant), so it never enters.
func swarmEntries(t *testing.T, u key) ([]astral.Object, []string) {
	m, x, y := newKey(), newKey(), newKey()
	a, b, c, d, e := newKey(), newKey(), newKey(), newKey(), newKey()
	until := time.Now().Add(30 * time.Minute)
	request := contractRequest(t, m)
	requestID := mustID(t, request)
	p := proposal(t, m, proposedContract(m, x))
	modReq := moduleRequest(t, m)
	admitted := []astral.Object{
		membership(t, u, m), expulsion(t, u, m.id), request, approval(t, u, requestID),
		decline(t, m, requestID), expelRequest(t, m, x.id), modReq, moduleResult(t, m, mustID(t, modReq)),
		joinRequest(t, m, x.id), p, partySig(t, m, p), partySig(t, x, p),
		membership(t, u, a), membership(t, u, b), membership(t, u, c), membership(t, u, d),
		membership(t, u, e),
		management(t, u, a, manageSwarmAction, until), management(t, a, b, manageSwarmAction, until),
		management(t, b, c, manageSwarmAction, until), management(t, c, d, manageSwarmAction, until),
		membershipUntil(t, c, y, until), contractRequest(t, y),
	}
	never := []astral.Object{
		contractRequest(t, x), approval(t, x, requestID), partySig(t, newKey(), p),
		&user.ContractSignature{ProposalID: mustID(t, p), Signer: m.id, Sig: sign(t, x, p.Contract)},
		// why never: m holds no ManageSwarmAction, e's power is ManageUserData
		// alone, no Membership of m lasts two hours, d's grant is a fourth
		// node-issued link, and m issues a Membership without
		// ManageSwarmAction.
		management(t, m, a, manageUserDataAction, until), management(t, e, m, manageUserDataAction, until),
		management(t, u, m, manageSwarmAction, time.Now().Add(2*time.Hour)),
		withPermits(t, u, x, until, memberAction, manageSwarmAction),
		management(t, d, e, manageUserDataAction, until), membershipUntil(t, m, x, until),
	}

	var want []string
	for _, obj := range admitted {
		want = append(want, mustID(t, obj).String())
	}
	slices.Sort(want)
	return append(admitted, never...), want
}

// pullAll adds entries to a new store as a pull does: it adds them again
// after each pass while the pass admits any. It returns the sorted IDs.
func pullAll(t *testing.T, admit Admit, entries []astral.Object) []string {
	t.Helper()
	s := New(newMemFiles(), testKinds(), verifyEntry, admit)
	for pending := entries; ; {
		var notYet []astral.Object
		for _, obj := range pending {
			if _, err := s.Add(astral.NewContext(nil), obj); errors.Is(err, ErrNotYet) {
				notYet = append(notYet, obj)
			}
		}
		if len(notYet) == len(pending) {
			return sortedIDs(s)
		}
		pending = notYet
	}
}

// loadAll writes entries as files listed in their order and loads a new store
// over them. It returns the sorted IDs.
func loadAll(t *testing.T, admit Admit, entries []astral.Object) []string {
	t.Helper()
	files := &orderedFiles{memFiles: newMemFiles()}
	for _, obj := range entries {
		files.names = append(files.names, Name(*putEntry(t, files.memFiles, obj), obj))
	}
	s := New(files, testKinds(), verifyEntry, admit)
	if err := s.Load(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	return sortedIDs(s)
}

func sortedIDs(s *Store) []string {
	var ids []string
	for _, id := range idsOf(s) {
		ids = append(ids, id.String())
	}
	slices.Sort(ids)
	return ids
}
