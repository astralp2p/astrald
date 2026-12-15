package user

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// adoptNodeType is the action user.adopt asks for.
var adoptNodeType = user.AdoptNodeAction{}.ObjectType()

// holderAdoptFixture is a carry fixture whose carrier holds
// ManageSwarmAction: its set holds the user's Membership of it, which ends an
// hour from now, and the user's ManageSwarmAction contract to it, ms, which
// ends 50 minutes from now. Its appointed manager is manager.
type holderAdoptFixture struct {
	*carryFixture
	ms      *auth.SignedContract
	manager *astral.Identity
}

func newHolderAdoptFixture(t *testing.T) *holderAdoptFixture {
	t.Helper()
	f := &holderAdoptFixture{carryFixture: newCarryFixture(t), manager: astral.GenerateIdentity()}
	f.mod.Sys = &tokenIssuer{manager: f.manager, state: user.StateClaimed}
	f.ms = marked(powerContract(t, f.userID, f.nodeID, manageSwarmAction, 50*time.Minute))
	f.add(t, f.ms)
	if !f.mod.Holds(f.nodeID, manageSwarmAction) {
		t.Fatal("the carrier does not hold ManageSwarmAction")
	}
	return f
}

// adopting records an adoption of f.joiner on the node-key path, as
// user.adopt by the node or its manager does, until the test ends.
func (f *holderAdoptFixture) adopting(t *testing.T) *pendingAdoption {
	t.Helper()
	p, err := f.mod.newPendingAdoption()
	if err != nil {
		t.Fatalf("new pending adoption: %v", err)
	}
	t.Cleanup(f.mod.adoptions.add(f.joiner, p))
	return p
}

// fileJoin adds a join request this node carries for f.joiner and the
// proposal proposeJoin files for it under adoption, and returns both.
func (f *holderAdoptFixture) fileJoin(t *testing.T, adoption *pendingAdoption) (*user.SignedJoinRequest, *user.SignedContractProposal) {
	t.Helper()
	r := joinRequestAt(f.nodeID, f.joiner, time.Now())
	f.add(t, r)
	p, err := f.mod.proposeJoin(f.mod.ctx, r, adoption)
	if err != nil {
		t.Fatalf("propose the join: %v", err)
	}
	return r, p
}

// joinerSigns adds the joiner's signature on p.
func (f *holderAdoptFixture) joinerSigns(t *testing.T, p *user.SignedContractProposal) {
	t.Helper()
	f.add(t, &user.ContractSignature{ProposalID: mustID(t, p), Signer: f.joiner, Sig: validSig()})
}

// requireIssuerProposal fails unless p proposes a Membership from this node to
// the joiner of r, which this node proposes, ending at want.
func (f *holderAdoptFixture) requireIssuerProposal(t *testing.T, p *user.SignedContractProposal, r *user.SignedJoinRequest, want astral.Time) {
	t.Helper()
	c := p.Contract
	switch {
	case !p.ProposedBy.IsEqual(f.nodeID), !c.Issuer.IsEqual(f.nodeID), !c.Subject.IsEqual(f.joiner),
		!user.IsMembership(c), !c.RequestID.IsEqual(mustID(t, r)):
		t.Fatalf("proposed %+v by %v; want a Membership from %v to %v for the request", c, p.ProposedBy, f.nodeID, f.joiner)
	case !c.ExpiresAt.Time().Equal(want.Time()):
		t.Fatalf("the Membership ends at %v; want %v", c.ExpiresAt, want)
	}
}

// TestAuthorizeAdoptNodeAllowsNodeManagerUserOnly: on a claimed node the
// user, this node and its appointed manager may adopt a node; another app, a
// ManageSwarmAction holder other than this node and the zero identity may
// not, and on an unclaimed node nobody may (c4_rolepath).
func TestAuthorizeAdoptNodeAllowsNodeManagerUserOnly(t *testing.T) {
	f := newHolderAdoptFixture(t)
	holder := astral.GenerateIdentity()
	f.add(t, nodeContract(f.userID, holder))
	f.add(t, marked(powerContract(t, f.userID, holder, manageSwarmAction, 50*time.Minute)))
	if !f.mod.Holds(holder, manageSwarmAction) {
		t.Fatal("the other node does not hold ManageSwarmAction")
	}
	target := astral.GenerateIdentity()
	adopt := func(actor *astral.Identity) bool {
		return f.mod.AuthorizeAdoptNode(astral.NewContext(nil), &user.AdoptNodeAction{Action: auth.NewAction(actor), Subject: target})
	}

	for _, c := range []struct {
		who   string
		actor *astral.Identity
		want  bool
	}{
		{"the user", f.userID, true},
		{"this node", f.nodeID, true},
		{"the manager", f.manager, true},
		{"another app", astral.GenerateIdentity(), false},
		{"a ManageSwarmAction holder", holder, false},
		{"the zero identity", astral.Anyone, false},
	} {
		if got := adopt(c.actor); got != c.want {
			t.Errorf("%v may adopt = %v; want %v", c.who, got, c.want)
		}
	}

	if err := f.mod.config.ActiveContract.Clear(f.mod.ctx); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []*astral.Identity{f.userID, f.nodeID, f.manager} {
		if adopt(actor) {
			t.Errorf("%v may adopt on an unclaimed node", actor)
		}
	}
}

// TestAdoptNodeActionIsNodeLocal: the handler of AdoptNodeAction is
// NodeLocal, so neither a contract from the user nor one from this node
// gives its subject the action, though the walk allows both issuers
// (c4_actname).
func TestAdoptNodeActionIsNodeLocal(t *testing.T) {
	userID, nodeID, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	h := mod.adoptNodeAuthorizer()
	if _, ok := h.(interface{ NodeLocal() }); !ok {
		t.Fatal("the AdoptNodeAction handler is not NodeLocal")
	}
	authority.Add(h)
	indexPermit(t, authority, userID, app, adoptNodeType, 1)
	indexPermit(t, authority, nodeID, app, adoptNodeType, 1)

	adopt := func(actor *astral.Identity) bool {
		return authority.Authorize(astral.NewContext(nil), &user.AdoptNodeAction{Action: auth.NewAction(actor), Subject: astral.GenerateIdentity()})
	}
	if !adopt(userID) || !adopt(nodeID) {
		t.Fatal("the walk refuses the user or this node")
	}
	if adopt(app) {
		t.Fatal("a contract from the user or this node gives its subject AdoptNodeAction")
	}
}

// TestCarryJoinWithoutPendingAdoptionProposesUserIssued: a joiner that
// carries its own join through a ManageSwarmAction holder, with no
// user.adopt of the holder's node or manager running for it, gets the user's
// proposal, and the holder sends its Membership alone, no ManageSwarmAction
// contract (c4_origin).
func TestCarryJoinWithoutPendingAdoptionProposesUserIssued(t *testing.T) {
	f := newHolderAdoptFixture(t)

	r, p := f.requireFiled(t, f.carry(t, f.joiner), f.joiner)

	if !p.Contract.Issuer.IsEqual(f.userID) {
		t.Fatalf("the proposal of %v is from %v; want the user", r.Joiner, p.Contract.Issuer)
	}
}

// TestMemberCarryJoinOnHolderGetsItsOwnMembership: a member that calls
// user.carry_join on a ManageSwarmAction holder gets its own Membership from
// the user back, and the holder files and signs nothing.
func TestMemberCarryJoinOnHolderGetsItsOwnMembership(t *testing.T) {
	f := newHolderAdoptFixture(t)
	own := nodeContract(f.userID, f.joiner)
	f.add(t, own)
	crypto := &recordingCrypto{}
	f.mod.Crypto = crypto
	before := SwarmIDsForTest(f.mod.swarmState)

	objs := f.carry(t, f.joiner)

	if len(objs) != 3 {
		t.Fatalf("answered %v; want the carrier's Membership, the member's own and an end", objs)
	}
	f.requireCarrierMembership(t, objs[0])
	if sc, ok := objs[1].(*auth.SignedContract); !ok || !mustID(t, sc).IsEqual(mustID(t, own)) {
		t.Fatalf("handed over %v; want the member's own Membership", objs[1])
	}
	f.requireUnchanged(t, before)
	if len(crypto.calls) != 0 {
		t.Fatalf("signed %d times; want none", len(crypto.calls))
	}
}

// TestCarryJoinOfPendingAdoptionProposesNodeIssued: while user.adopt of the
// node or its manager runs for the joiner on a ManageSwarmAction holder,
// user.carry_join sends the holder's Membership and ManageSwarmAction
// contract, each once, and the proposal of a Membership from the holder that
// ends with the holder's ManageSwarmAction contract; a joiner reads the
// stream and signs that proposal (c4_rolepath, c4_chain).
func TestCarryJoinOfPendingAdoptionProposesNodeIssued(t *testing.T) {
	f := newHolderAdoptFixture(t)
	f.adopting(t)

	objs := f.carry(t, f.joiner)

	if len(objs) != 5 {
		t.Fatalf("answered %v; want the Membership, the ManageSwarmAction contract, a request, a proposal and an end", objs)
	}
	f.requireCarrierMembership(t, objs[0])
	if sc, ok := objs[1].(*auth.SignedContract); !ok || !mustID(t, sc).IsEqual(mustID(t, f.ms)) {
		t.Fatalf("sent %v after the Membership; want the ManageSwarmAction contract", objs[1])
	}
	r, ok := objs[2].(*user.SignedJoinRequest)
	if !ok {
		t.Fatalf("sent %v; want the join request", objs[2])
	}
	p, ok := objs[3].(*user.SignedContractProposal)
	if !ok {
		t.Fatalf("sent %v; want the proposal", objs[3])
	}
	f.requireIssuerProposal(t, p, r, f.ms.ExpiresAt)

	joiner := &Module{Deps: Deps{Auth: &indexAuth{}, Crypto: &recordingCrypto{}}, node: &identityNode{id: f.joiner}, log: log.New(f.joiner)}
	joiner.bans.Store(&banSet{})
	s := &joinSession{mod: joiner, carrier: f.nodeID}
	for i, obj := range objs[:3] {
		if _, err := s.receive(astral.NewContext(nil), obj); err != nil {
			t.Fatalf("the joiner refused object %d: %v", i, err)
		}
	}
	if reply, err := s.receive(astral.NewContext(nil), p); err != nil || reply == nil {
		t.Fatalf("the joiner answered the proposal with %v, %v; want its signature", reply, err)
	}
}

// TestAdoptBoundsExpiryByIssuerContracts: the bound of an adoption on the
// node-key path is the end of the holder's Membership and ManageSwarmAction
// contract, here the contract, and the Membership it proposes ends there,
// before the year of a join; a node without ManageSwarmAction records no
// adoption (c9_end).
func TestAdoptBoundsExpiryByIssuerContracts(t *testing.T) {
	f := newHolderAdoptFixture(t)

	p := f.adopting(t)
	if !p.bound.Time().Equal(f.ms.ExpiresAt.Time()) {
		t.Fatalf("bound = %v; want the end of the ManageSwarmAction contract %v", p.bound, f.ms.ExpiresAt)
	}
	r, proposal := f.fileJoin(t, p)
	f.requireIssuerProposal(t, proposal, r, f.ms.ExpiresAt)

	plain := newCarryFixture(t)
	if _, err := plain.mod.newPendingAdoption(); !errors.Is(err, usermod.ErrNoPower) {
		t.Fatalf("a node without ManageSwarmAction records an adoption: %v; want %v", err, usermod.ErrNoPower)
	}
}

// TestHolderAdoptsWithItsNodeKey: once the joiner signed the holder's
// proposal, the holder signs it as its issuer with the node key, and the
// Membership the two signatures assemble is from the holder, bears no
// signature of the user, ends with the holder's ManageSwarmAction contract,
// and counts. A second call returns the stored signature and signs nothing.
func TestHolderAdoptsWithItsNodeKey(t *testing.T) {
	f := newHolderAdoptFixture(t)
	r, p := f.fileJoin(t, f.adopting(t))
	rid := mustID(t, r)
	recording := &recordingCrypto{}
	f.mod.Crypto = recording

	if _, err := f.mod.signJoinAsIssuer(f.mod.ctx, rid); !errors.Is(err, usermod.ErrJoinerNotSigned) {
		t.Fatalf("sign before the joiner = %v; want %v", err, usermod.ErrJoinerNotSigned)
	}
	f.joinerSigns(t, p)
	s, err := f.mod.signJoinAsIssuer(f.mod.ctx, rid)
	if err != nil {
		t.Fatalf("sign as the issuer: %v", err)
	}
	if !s.Signer.IsEqual(f.nodeID) || !s.ProposalID.IsEqual(mustID(t, p)) || !f.mod.swarmState.Has(mustID(t, s)) {
		t.Fatalf("signed %+v; want the node's stored signature on the proposal", s)
	}
	if len(recording.calls) != 1 || !secp256k1.Identity(recording.calls[0].key).IsEqual(f.nodeID) ||
		!mustID(t, recording.calls[0].obj).IsEqual(mustID(t, p.Contract)) {
		t.Fatalf("signed %v; want the contract of the proposal with the node key, once", recording.calls)
	}
	if signatureOf(f.mod.swarmState, mustID(t, p), f.userID) != nil {
		t.Fatal("the set holds a signature of the user")
	}
	again, err := f.mod.signJoinAsIssuer(f.mod.ctx, rid)
	if err != nil || !mustID(t, again).IsEqual(mustID(t, s)) || len(recording.calls) != 1 {
		t.Fatalf("second call = %v, %v after %d signatures; want the stored signature and no new one", again, err, len(recording.calls))
	}

	m := user.AssembleContract(p, []*user.ContractSignature{signatureOf(f.mod.swarmState, mustID(t, p), f.joiner), s})
	if m == nil || !m.Issuer.IsEqual(f.nodeID) || !m.ExpiresAt.Time().Equal(f.ms.ExpiresAt.Time()) {
		t.Fatalf("assembled %v; want a Membership from the holder that ends with its ManageSwarmAction contract", m)
	}
	f.add(t, m)
	if !f.mod.IsSwarmMember(f.joiner) {
		t.Fatal("the joiner does not count as a member")
	}
}

// TestJoinerCollectsHolderIssuedMembershipAfterAdoption: a joiner that calls
// user.carry_join on the holder after the adoption ended, with its Membership
// from the holder in force, gets the holder's ManageSwarmAction contract
// before that Membership, so it takes the Membership and claims it with the
// chain (c4_chain).
func TestJoinerCollectsHolderIssuedMembershipAfterAdoption(t *testing.T) {
	f := newHolderAdoptFixture(t)
	p, err := f.mod.newPendingAdoption()
	if err != nil {
		t.Fatal(err)
	}
	r, proposal := f.fileJoin(t, p)
	f.joinerSigns(t, proposal)
	s, err := f.mod.signJoinAsIssuer(f.mod.ctx, mustID(t, r))
	if err != nil {
		t.Fatalf("sign as the issuer: %v", err)
	}
	m := user.AssembleContract(proposal, []*user.ContractSignature{signatureOf(f.mod.swarmState, mustID(t, proposal), f.joiner), s})
	f.add(t, m)

	objs := f.carry(t, f.joiner)

	if len(objs) != 4 {
		t.Fatalf("answered %v; want the Membership, the ManageSwarmAction contract, the joiner's Membership and an end", objs)
	}
	f.requireCarrierMembership(t, objs[0])
	if sc, ok := objs[1].(*auth.SignedContract); !ok || !mustID(t, sc).IsEqual(mustID(t, f.ms)) {
		t.Fatalf("sent %v after the Membership; want the ManageSwarmAction contract", objs[1])
	}
	joiner := &Module{Deps: Deps{Auth: &indexAuth{}, Crypto: &recordingCrypto{}}, node: &identityNode{id: f.joiner}, log: log.New(f.joiner)}
	joiner.bans.Store(&banSet{})
	session := &joinSession{mod: joiner, carrier: f.nodeID}
	for i, obj := range objs[:3] {
		if _, err := session.receive(astral.NewContext(nil), obj); err != nil {
			t.Fatalf("the joiner refused object %d: %v", i, err)
		}
	}
	if session.membership == nil || !mustID(t, session.membership).IsEqual(mustID(t, m)) || len(session.claimChain()) != 2 {
		t.Fatalf("the joiner took %v with the chain %v; want the holder's Membership with its two links", session.membership, session.claimChain())
	}
}

// TestIssuerApprovalRefusals: the holder signs nothing for a request it does
// not carry, without a proposal, for an expelled joiner, for a joiner whose
// Membership in force the set holds, for a proposal that outlives its power,
// or once its ManageSwarmAction contract has ended.
func TestIssuerApprovalRefusals(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, f *holderAdoptFixture) *astral.ObjectID
		want  error
	}{
		{"a request of another carrier", func(t *testing.T, f *holderAdoptFixture) *astral.ObjectID {
			carrier := f.member(t)
			return f.add(t, joinRequestAt(carrier, f.joiner, time.Now()))
		}, swarmstate.ErrNoRequest},
		{"no proposal", func(t *testing.T, f *holderAdoptFixture) *astral.ObjectID {
			return f.add(t, joinRequestAt(f.nodeID, f.joiner, time.Now()))
		}, usermod.ErrNoJoinProposal},
		{"a user-issued proposal", func(t *testing.T, f *holderAdoptFixture) *astral.ObjectID {
			r, p := f.fileJoin(t, nil)
			f.joinerSigns(t, p)
			return mustID(t, r)
		}, usermod.ErrNoJoinProposal},
		{"an expelled joiner", func(t *testing.T, f *holderAdoptFixture) *astral.ObjectID {
			r, p := f.fileJoin(t, f.adopting(t))
			f.joinerSigns(t, p)
			f.add(t, sampleSignedValid(f.userID, f.joiner))
			return mustID(t, r)
		}, user.ErrExpelled},
		{"a joiner with a Membership in force", func(t *testing.T, f *holderAdoptFixture) *astral.ObjectID {
			r, p := f.fileJoin(t, f.adopting(t))
			f.joinerSigns(t, p)
			f.add(t, nodeContract(f.userID, f.joiner))
			return mustID(t, r)
		}, usermod.ErrNodeAlreadyMember},
		{"a proposal outliving the power", func(t *testing.T, f *holderAdoptFixture) *astral.ObjectID {
			r, p := f.fileJoin(t, &pendingAdoption{bound: astral.Time(time.Now().Add(2 * time.Hour))})
			f.joinerSigns(t, p)
			return mustID(t, r)
		}, usermod.ErrNoPower},
		{"an ended ManageSwarmAction", func(t *testing.T, f *holderAdoptFixture) *astral.ObjectID {
			r, p := f.fileJoin(t, f.adopting(t))
			f.joinerSigns(t, p)
			f.mod.now = func() time.Time { return time.Now().Add(55 * time.Minute) }
			return mustID(t, r)
		}, usermod.ErrNoPower},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newHolderAdoptFixture(t)
			rid := c.setup(t, f)
			recording := &recordingCrypto{}
			f.mod.Crypto = recording
			before := SwarmIDsForTest(f.mod.swarmState)

			if _, err := f.mod.signJoinAsIssuer(f.mod.ctx, rid); !errors.Is(err, c.want) {
				t.Fatalf("sign as the issuer = %v; want %v", err, c.want)
			}
			f.requireUnchanged(t, before)
			if len(recording.calls) != 0 {
				t.Fatalf("signed %d times; want none", len(recording.calls))
			}
		})
	}
}

// TestIssuerSignsRecordedProposalAfterRenewal: the holder signs the proposal
// the joiner signed, filed under the bound of its first ManageSwarmAction
// contract, after the user renewed its Membership and ManageSwarmAction
// contract, which moves the bound of a new adoption.
func TestIssuerSignsRecordedProposalAfterRenewal(t *testing.T) {
	f := newHolderAdoptFixture(t)
	r, p := f.fileJoin(t, f.adopting(t))
	f.joinerSigns(t, p)

	f.add(t, marked(membershipContract(t, f.userID, f.nodeID, 3*time.Hour)))
	renewed := marked(powerContract(t, f.userID, f.nodeID, manageSwarmAction, 2*time.Hour))
	f.add(t, renewed)
	if next, err := f.mod.newPendingAdoption(); err != nil || !next.bound.Time().Equal(renewed.ExpiresAt.Time()) {
		t.Fatalf("the bound after the renewal = %v, %v; want %v", next, err, renewed.ExpiresAt)
	}

	s, err := f.mod.signJoinAsIssuer(f.mod.ctx, mustID(t, r))
	if err != nil || !s.ProposalID.IsEqual(mustID(t, p)) {
		t.Fatalf("sign as the issuer = %v, %v; want the signature on the recorded proposal", s, err)
	}
}

// TestSelfFiledManagementRequestHasNoPower: a member's ContractRequest for a
// Membership, a management permit or AdoptNodeAction is answered by no
// ManageSwarmAction holder, and nothing is signed for it, so a member gets no
// second Membership and no power from a holder by filing (child 4).
func TestSelfFiledManagementRequestHasNoPower(t *testing.T) {
	for _, denied := range []string{memberAction, manageSwarmAction, manageUserDataAction, adoptNodeType} {
		t.Run(denied, func(t *testing.T) {
			requireDeniedNeverSigned(t, nil, denied)
		})
	}
}
