package user

import (
	"bytes"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

var (
	seeNodeStateType = auth.SeeNodeStateAction{}.ObjectType()
	sudoType         = auth.SudoAction{}.ObjectType()
	hostedAppType    = apphost.HostedAppAction{}.ObjectType()
)

// permitRequest returns a stored ContractRequest that a new host files for
// a new app, asking for a permit for each of actions, open for an hour.
func permitRequest(actions ...string) *user.SignedContractRequest {
	var permits []*auth.Permit
	for _, a := range actions {
		permits = append(permits, &auth.Permit{Action: astral.String8(a)})
	}
	return permitsRequest(permits...)
}

// permitsRequest returns a stored ContractRequest that a new host files for
// a new app, asking for permits, open for an hour.
func permitsRequest(permits ...*auth.Permit) *user.SignedContractRequest {
	body := user.NewContractRequest(astral.GenerateIdentity(), astral.GenerateIdentity(), permits)
	return &user.SignedContractRequest{ContractRequest: body, FiledBySig: validSig()}
}

// walkFixture is an answerFixture whose auth is a real walk with the answer,
// network and SeeObjects handlers of the module, and whose node holds a
// Membership from the user and the management permits of powers.
type walkFixture struct {
	*answerFixture
	authority *authsrc.Module
	userID    *astral.Identity
}

func newWalkFixture(t *testing.T, powers []string, entries ...astral.Object) *walkFixture {
	t.Helper()
	return newWalkFixtureOf(t, astral.GenerateIdentity(), powers, entries...)
}

// newWalkFixtureOf is newWalkFixture whose swarm user is userID.
func newWalkFixtureOf(t *testing.T, userID *astral.Identity, powers []string, entries ...astral.Object) *walkFixture {
	t.Helper()
	f := newAnswerFixture(t, true, entries...)
	authority, mod := answerWalk(t, userID, f.nodeID)
	authority.Add(authmod.Func[*auth.SeeObjectsAction](mod.AuthorizeSeeObjects))
	// why a table of its own: the answer kinds of the table call the module
	// they were built for.
	mod.kinds = mod.newSwarmKinds([]core.Module{&kindModule{user: mod}})
	mod.swarmState = f.mod.swarmState
	seedMember(t, mod, userID, f.nodeID, time.Hour, powers...)
	mod.Crypto = f.mod.Crypto
	mod.ready = f.mod.ready
	f.mod, f.auth = mod, nil
	return &walkFixture{answerFixture: f, authority: authority, userID: userID}
}

// file adds to the set of f a request that a filer holding a Membership and
// the management permits of powers files for a new app, asking for a permit
// for each of actions, and returns it.
func (f *walkFixture) file(t *testing.T, powers []string, actions ...string) *user.SignedContractRequest {
	t.Helper()
	return f.fileRequest(t, powers, permitRequest(actions...))
}

// fileRequest adds req to the set of f, its filer holding a Membership and
// the management permits of powers, and returns it.
func (f *walkFixture) fileRequest(t *testing.T, powers []string, req *user.SignedContractRequest) *user.SignedContractRequest {
	t.Helper()
	seedMember(t, f.mod, f.userID, req.FiledBy, time.Hour, powers...)
	if _, err := f.mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}
	return req
}

// react runs the AnswerContract reactor of mod over its SwarmState once, adds
// the entries it returns, and returns them.
func react(t *testing.T, mod *Module) []astral.Object {
	t.Helper()
	ctx := astral.NewContext(nil)
	out, err := usermod.ReactOn(mod.answerContract).React(ctx, swarmView{mod.swarmState, mod.Identity})
	if err != nil {
		t.Fatalf("react: %v", err)
	}
	for _, e := range out {
		if _, err := mod.swarmState.Add(ctx, e); err != nil {
			t.Fatalf("add %v: %v", e.ObjectType(), err)
		}
	}
	return out
}

// requireBatch fails unless objs is the answer of node to the request req,
// in the order the set admits it: an Approval, a proposal of the link from
// node to the filer of req with each permit of req delegable one hop, and the
// signature of node on that link, each signed by key.
func requireBatch(t *testing.T, objs []astral.Object, req *user.SignedContractRequest, key *crypto.PrivateKey) *auth.Contract {
	t.Helper()
	return requireBatchOf(t, objs, req, key, key)
}

// requireBatchOf is requireBatch for a link whose issuer is the identity of
// issuerKey: the Approval and the signature on the link are the issuer's,
// signed by issuerKey, and the proposal is the node's, signed by key.
func requireBatchOf(t *testing.T, objs []astral.Object, req *user.SignedContractRequest, key, issuerKey *crypto.PrivateKey) *auth.Contract {
	t.Helper()
	node, id := secp256k1.Identity(secp256k1.PublicKey(key)), mustID(t, req)
	issuer := secp256k1.Identity(secp256k1.PublicKey(issuerKey))
	if len(objs) != 3 {
		t.Fatalf("answered %v; want an Approval, a proposal and a signature", objs)
	}
	a, aok := objs[0].(*user.SignedApproval)
	p, pok := objs[1].(*user.SignedContractProposal)
	s, sok := objs[2].(*user.ContractSignature)
	if !aok || !pok || !sok || a.IsNil() || p.IsNil() || p.Contract == nil {
		t.Fatalf("answered %v; want an Approval, a proposal and a signature", objs)
	}
	if !a.Issuer.IsEqual(issuer) || !a.RequestID.IsEqual(id) {
		t.Errorf("approved %v as %v; want %v as %v", a.RequestID, a.Issuer, id, issuer)
	}
	c := p.Contract
	if !p.ProposedBy.IsEqual(node) || !c.Issuer.IsEqual(issuer) || !c.Subject.IsEqual(req.FiledBy) || !c.RequestID.IsEqual(id) {
		t.Errorf("%v proposed %v → %v for %v; want %v proposing %v → %v for %v", p.ProposedBy, c.Issuer, c.Subject, c.RequestID, node, issuer, req.FiledBy, id)
	}
	if len(c.Permits) != len(req.Permits) {
		t.Fatalf("proposed the permits %v; want those of %v", c.Permits, req.Permits)
	}
	for i, permit := range c.Permits {
		if permit.Action != req.Permits[i].Action || permit.Delegation != 1 {
			t.Errorf("proposed the permit %v:%v; want %v:1", permit.Action, permit.Delegation, req.Permits[i].Action)
		}
	}
	if !s.ProposalID.IsEqual(mustID(t, p)) || !s.Signer.IsEqual(issuer) {
		t.Errorf("signed the proposal %v as %v; want %v as %v", s.ProposalID, s.Signer, mustID(t, p), issuer)
	}
	pub, issuerPub := secp256k1.PublicKey(key), secp256k1.PublicKey(issuerKey)
	for name, sig := range map[string]error{
		"approval": secp256k1mod.VerifyASN1(issuerPub, a.SignableHash(), a.IssuerSig),
		"proposal": secp256k1mod.VerifyASN1(pub, p.SignableHash(), p.ProposedBySig),
		"contract": secp256k1mod.VerifyASN1(issuerPub, c.SignableHash(), s.Sig),
	} {
		if sig != nil {
			t.Errorf("the expected key did not sign the %v: %v", name, sig)
		}
	}
	return c
}

// TestApproverWritesApprovalProposalSignatureTogether: a ManageSwarm node that
// the user asks through user.answer_request to approve the request of a Member
// filer writes its Approval, its proposal of the link to the filer and its
// signature on that link at once, the Approval answered. The link expires
// with the node's membership, which ends before the request's validity. A
// second approval answers the same Approval and writes nothing.
func TestApproverWritesApprovalProposalSignatureTogether(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	req := f.file(t, nil, adminNetworkType, seeObjectsType)
	id, n := mustID(t, req), len(SwarmIDsForTest(f.mod.swarmState))

	first := f.answer(t, f.userID, id, "approve", "")
	after := SwarmIDsForTest(f.mod.swarmState)
	second := f.answer(t, f.userID, id, "approve", "")

	c := requireBatch(t, f.storedAfter(n), req, f.key)
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("answered %v, then %v; want one Approval each", first, second)
	}
	requireEntry(t, first[0], after[n])
	requireEntry(t, second[0], after[n])
	f.requireUnchanged(t, after)

	expires := c.ExpiresAt.Time()
	if !expires.After(time.Now()) || expires.After(time.Now().Add(time.Hour)) {
		t.Errorf("the link expires at %v; want the expiry of the node's membership, within the hour", expires)
	}
}

// TestNodeWithoutOwnPermitDoesNotAnswer: the reactor of a node that may not
// pass on every permit of a request of a ManageSwarm filer writes nothing, and
// user.answer_request called by the user reports "no power" there: a
// ManageSwarm node that does not hold the permit, and a Member, which holds it
// through its node clause on its own node alone. A ManageSwarm node that holds
// every permit answers on its own.
func TestNodeWithoutOwnPermitDoesNotAnswer(t *testing.T) {
	for _, c := range []struct {
		name    string
		powers  []string
		action  string
		answers bool
	}{
		{"a ManageSwarm node without the permit", managesSwarm, seeNodeStateType, false},
		{"a Member holding the permit on its own node", nil, adminNetworkType, false},
		{"a ManageSwarm node holding the permit", managesSwarm, adminNetworkType, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newWalkFixture(t, c.powers)
			req := f.file(t, managesSwarm, c.action)
			before := SwarmIDsForTest(f.mod.swarmState)

			out := react(t, f.mod)

			if c.answers {
				requireBatch(t, out, req, f.key)
				return
			}
			if len(out) != 0 {
				t.Fatalf("the reactor wrote %v; want nothing", out)
			}
			objs := f.answer(t, f.userID, mustID(t, req), "approve", "")
			requireRefusal(t, objs, usermod.ErrNoPower.Error())
			f.requireUnchanged(t, before)
		})
	}
}

// TestApproveScopedDiscoveryRequest: a ManageSwarm node may issue a scoped
// ServiceDiscovery permit through its issuer clause, though its discovery
// clause refuses it as the caller. Its reactor writes the batch for the
// request of a ManageSwarm filer, and the user's approval through
// user.answer_request on it writes the batch for a Member filer. A request for
// an unscoped permit is answered by neither.
//
// why: holdsPermit asks the permit at the issuer level (AuthorizeIssuer); at
// the caller level no node approved a ServiceDiscovery permit.
func TestApproveScopedDiscoveryRequest(t *testing.T) {
	scoped := discoveryPermit(t, "player", 0)
	for _, c := range []struct {
		name    string
		powers  []string
		permit  *auth.Permit
		reactor bool
		byUser  bool
	}{
		{"a ManageSwarm filer, by the reactor", managesSwarm, scoped, true, false},
		{"a Member filer, by the user", nil, scoped, false, true},
		{"an unscoped permit", managesSwarm, &auth.Permit{Action: scoped.Action}, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newWalkFixture(t, managesSwarm)
			f.authority.Add(f.mod.serviceDiscoveryAuthorizers()...)
			req := f.fileRequest(t, c.powers, permitsRequest(c.permit))
			before := SwarmIDsForTest(f.mod.swarmState)

			out := react(t, f.mod)
			if c.reactor {
				requireBatch(t, out, req, f.key)
				return
			}
			if len(out) != 0 {
				t.Fatalf("the reactor wrote %v; want nothing", out)
			}
			objs := f.answer(t, f.userID, mustID(t, req), "approve", "")
			if !c.byUser {
				requireRefusal(t, objs, usermod.ErrNoPower.Error())
				f.requireUnchanged(t, before)
				return
			}
			requireBatch(t, f.storedAfter(len(before)), req, f.key)
		})
	}
}

// TestAnswerContractWaitsForFiledAt: the reactor of a ManageSwarm node that
// holds the permit writes nothing and reports no error for a request of a
// ManageSwarm filer filed 200 ms ahead, and a pass after its FiledAt writes the
// batch.
//
// why: a filer whose clock runs ahead files such a request, and AnswerAs
// refuses it until its FiledAt.
func TestAnswerContractWaitsForFiledAt(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	req := permitRequest(adminNetworkType)
	filedAt := time.Now().Add(200 * time.Millisecond)
	req.FiledAt, req.Timeout = astral.Time(filedAt), user.RequestDeadline(astral.Time(filedAt))
	seedMember(t, f.mod, f.userID, req.FiledBy, time.Hour, manageSwarmAction)
	if _, err := f.mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}

	if out := react(t, f.mod); len(out) != 0 {
		t.Fatalf("the reactor wrote %v before the FiledAt; want nothing", out)
	}
	time.Sleep(time.Until(filedAt))
	requireBatch(t, react(t, f.mod), req, f.key)
}

// signCounter signs as nodeKeyCrypto does and counts its signatures.
type signCounter struct {
	nodeKeyCrypto
	signed *atomic.Int32
}

func (c signCounter) Sign(ctx *astral.Context, key *crypto.PublicKey, obj crypto.SignableTextObject) (*crypto.Signature, error) {
	c.signed.Add(1)
	return c.nodeKeyCrypto.Sign(ctx, key, obj)
}

// TestDeniedPermitNeverSigned: a request that asks for a permit of the
// deny-list beside one the node holds is answered by no node, and nothing is
// signed for it: the reactor of a ManageSwarm node writes nothing for a
// ManageSwarm filer, and an approval answers "no power" and writes nothing
// even when auth allows every action, as an external authority may. The
// actions only the user and the node itself hold, which the node clause of
// the answering node passes, and the answer actions are among them.
func TestDeniedPermitNeverSigned(t *testing.T) {
	for _, denied := range []string{
		sudoType, hostedAppType,
		auth.StoreObjectsAction{}.ObjectType(), auth.AdminObjectsAction{}.ObjectType(),
		auth.ServeAppsAction{}.ObjectType(), connectType,
		apphost.ApproveAppRegistrationAction{}.ObjectType(), user.ApproveContractRequestAction{}.ObjectType(),
	} {
		t.Run(denied, func(t *testing.T) {
			requireDeniedNeverSigned(t, managesSwarm, denied)
		})
	}
}

// requireDeniedNeverSigned fails unless a ContractRequest of a filer that
// holds powers, for AdminNetwork and denied, a permit of the deny-list, is
// answered by no node: the reactor of a ManageSwarm node writes nothing, an
// approval answers "no power" for the deny-list and writes nothing even when
// auth allows every action, and nothing is signed.
func requireDeniedNeverSigned(t *testing.T, powers []string, denied string) {
	t.Helper()
	walk := newWalkFixture(t, managesSwarm)
	req := walk.file(t, powers, adminNetworkType, denied)
	allowAll := newAnswerFixture(t, true, req)
	walkBefore, before := SwarmIDsForTest(walk.mod.swarmState), SwarmIDsForTest(allowAll.mod.swarmState)
	var signed atomic.Int32
	for _, f := range []*answerFixture{walk.answerFixture, allowAll} {
		f.mod.Crypto = signCounter{nodeKeyCrypto: f.mod.Crypto.(nodeKeyCrypto), signed: &signed}
	}

	if out := react(t, walk.mod); len(out) != 0 {
		t.Errorf("the reactor wrote %v; want nothing", out)
	}
	objs := allowAll.answer(t, astral.GenerateIdentity(), mustID(t, req), "approve", "")

	want := fmt.Errorf("%w: %w: %v", usermod.ErrNoPower, authmod.ErrNotRequestable, denied)
	requireRefusal(t, objs, want.Error())
	walk.requireUnchanged(t, walkBefore)
	allowAll.requireUnchanged(t, before)
	if n := signed.Load(); n != 0 {
		t.Fatalf("signed %d times for a denied permit; want never", n)
	}
}

// TestTwoManageSwarmAnswerDifferentlyBothStored: two ManageSwarm nodes whose
// sets sync answer one request of a ManageSwarm filer as the user asks them,
// the first with an approval, the second with a Decline. The set holds both
// answers, and a later pass of either reactor writes nothing: each node has
// answered.
func TestTwoManageSwarmAnswerDifferentlyBothStored(t *testing.T) {
	first, second := newWalkFixture(t, managesSwarm), newWalkFixture(t, managesSwarm)
	req := first.file(t, managesSwarm, adminNetworkType)
	id := mustID(t, req)
	second.mod.swarmState = first.mod.swarmState
	// why the node again: newWalkFixture seeded it in the set second drops.
	seedMember(t, second.mod, second.userID, second.nodeID, time.Hour, managesSwarm...)
	seedMember(t, second.mod, second.userID, req.FiledBy, time.Hour, manageSwarmAction)
	n := len(SwarmIDsForTest(first.mod.swarmState))

	approved := first.answer(t, first.userID, id, "approve", "")
	declined := second.answer(t, second.userID, id, "decline", "")
	after := SwarmIDsForTest(first.mod.swarmState)

	if len(approved) != 1 || len(declined) != 1 {
		t.Fatalf("answered %v and %v; want one answer each", approved, declined)
	}
	requireEntry(t, approved[0], after[n])
	d, ok := declined[0].(*user.SignedDecline)
	if !ok || d.IsNil() || !d.Issuer.IsEqual(second.nodeID) {
		t.Fatalf("the second node answered %v; want its Decline", declined[0])
	}
	if len(after) != n+4 || !after[n+3].IsEqual(mustID(t, d)) {
		t.Fatalf("the set holds %v; want the request, the batch of the first node and the Decline", after)
	}
	for _, f := range []*walkFixture{first, second} {
		if out := react(t, f.mod); len(out) != 0 {
			t.Errorf("the reactor of %v wrote %v after it answered; want nothing", f.nodeID, out)
		}
	}
	first.requireUnchanged(t, after)
}

// TestApprovalByDepoweredIssuerNotActedOn: the batch of a ManageSwarm node that
// approved a request stays in the set once the node is expelled, and the
// filer neither signs its link nor builds a contract from it. With no
// expulsion, the same entries make the contract.
func TestApprovalByDepoweredIssuerNotActedOn(t *testing.T) {
	for _, expelled := range []bool{true, false} {
		t.Run(fmt.Sprintf("expelled %v", expelled), func(t *testing.T) {
			hostKey, userID := secp256k1.New(), astral.GenerateIdentity()
			host := secp256k1.Identity(secp256k1.PublicKey(hostKey))
			body := user.NewContractRequest(host, astral.GenerateIdentity(), []*auth.Permit{{Action: astral.String8(adminNetworkType)}})
			req := &user.SignedContractRequest{ContractRequest: body, FiledBySig: validSig()}
			f := newAnswerFixture(t, true, req)
			batch, err := f.mod.AnswerAs(astral.NewContext(nil), f.nodeID, mustID(t, req), true, usermod.AnswerAsDefault)
			if err != nil {
				t.Fatalf("approve: %v", err)
			}
			if expelled {
				batch = append(batch, &user.SignedExpulsion{Expulsion: &user.Expulsion{Issuer: userID, Subject: f.nodeID}})
			}
			store := f.mod.swarmState
			for _, e := range batch {
				if _, err := store.Add(nil, e); err != nil {
					t.Fatalf("add %v: %v", e.ObjectType(), err)
				}
			}

			reactors := newSwarmReactors(silentLog(host), time.Now, time.After)
			signer := &subjectSigner{node: host, sign: (&nodeKey{key: hostKey}).sign}
			reactors.attach("subject_signer", usermod.ReactOn(signer.react))
			reactors.attach("assembler", assembler{})
			for range 2 {
				reactors.pass(astral.NewContext(nil), swarmView{store, func() *astral.Identity { return userID }}, store.Add)
			}

			proposalID := mustID(t, batch[1])
			contract := findEntry(store, func(sc *auth.SignedContract) bool { return !sc.IsNil() })
			switch signedByHost := signatureOf(store, proposalID, host) != nil; {
			case expelled && (signedByHost || contract != nil):
				t.Fatalf("the host signed: %v, and built %v; want neither for an expelled approver", signedByHost, contract)
			case !expelled && (!signedByHost || contract == nil || !contract.Issuer.IsEqual(f.nodeID)):
				t.Fatalf("the host signed: %v, and built %v; want the contract of %v", signedByHost, contract, f.nodeID)
			}
		})
	}
}

// TestAnswerIgnoresStoredAnswerWithoutRequestID: an Approval, a Decline and a
// proposal of this node that name no request stay in the set and answer no
// request: the user's approval and decline of a request of a module's kind
// write new entries, and the reactor still answers the contract request of a
// ManageSwarm filer.
//
// why: a member may sign an entry with a nil RequestID, and a lookup that
// compared it panicked.
func TestAnswerIgnoresStoredAnswerWithoutRequestID(t *testing.T) {
	other := newKindRequest(astral.GenerateIdentity())
	f := newWalkFixture(t, managesSwarm, other)
	contract := f.file(t, managesSwarm, adminNetworkType)
	noRequest := &auth.Contract{Issuer: f.nodeID, Subject: astral.GenerateIdentity()}
	for _, e := range []astral.Object{
		&user.SignedApproval{Approval: user.NewApproval(f.nodeID, nil), IssuerSig: validSig()},
		&user.SignedDecline{Decline: user.NewDecline(f.nodeID, nil), IssuerSig: validSig()},
		&user.SignedContractProposal{ContractProposal: &user.ContractProposal{Contract: noRequest, ProposedBy: f.nodeID}, ProposedBySig: validSig()},
	} {
		if _, err := f.mod.swarmState.Add(nil, e); err != nil {
			t.Fatalf("add %v: %v", e.ObjectType(), err)
		}
	}

	for _, word := range []string{"approve", "decline"} {
		objs := f.answer(t, f.userID, mustID(t, other), word, "")
		if len(objs) != 1 {
			t.Fatalf("%v answered %v; want one entry", word, objs)
		}
		if _, isErr := objs[0].(astral.Error); isErr {
			t.Fatalf("%v answered %v; want an entry", word, objs[0])
		}
	}
	requireBatch(t, react(t, f.mod), contract, f.key)
}

// TestApproveContractRequestUnknownRequest: the handler refuses a request ID
// the set does not hold and the ID of a request of another kind, for the user
// too.
func TestApproveContractRequestUnknownRequest(t *testing.T) {
	other := newKindRequest(astral.GenerateIdentity())
	f := newWalkFixture(t, managesSwarm, other)
	for _, id := range []*astral.ObjectID{nil, mustID(t, astral.NewString8("never stored")), mustID(t, other)} {
		for _, actor := range []*astral.Identity{f.userID, f.nodeID} {
			if f.authority.Authorize(astral.NewContext(nil), contractRequestAction(actor, id)) {
				t.Errorf("%v may approve %v; want no contract request to approve", actor, id)
			}
		}
	}
}

// TestFilerMayNotApproveItsOwnContractRequest: a ManageSwarm node that filed a
// request, and holds every permit it asks for, may not approve it, while the
// user may.
func TestFilerMayNotApproveItsOwnContractRequest(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	body := user.NewContractRequest(f.nodeID, astral.GenerateIdentity(), []*auth.Permit{{Action: astral.String8(adminNetworkType)}})
	req := &user.SignedContractRequest{ContractRequest: body, FiledBySig: validSig()}
	if _, err := f.mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}
	id := mustID(t, req)

	if f.authority.Authorize(astral.NewContext(nil), contractRequestAction(f.nodeID, id)) {
		t.Error("the filer may approve its own request; want refused")
	}
	if !f.authority.Authorize(astral.NewContext(nil), contractRequestAction(f.userID, id)) {
		t.Error("the user may not approve the request; want allowed")
	}
	if out := react(t, f.mod); len(out) != 0 {
		t.Errorf("the reactor of the filer wrote %v; want nothing", out)
	}
}

// TestReactorLeavesMemberFilerToTheUser: the reactor of a ManageSwarm node that
// holds SeeObjects writes nothing for the request of a Member or a ManageUserData
// filer that asks for it, and the user's approval through
// user.answer_request on that node writes the batch.
//
// why: the link names the filer with delegation 1, so an automatic answer
// would give the filer every object of this node, the user's key object included.
func TestReactorLeavesMemberFilerToTheUser(t *testing.T) {
	for _, c := range []struct {
		name   string
		powers []string
	}{
		{"member", nil},
		{"trusted", []string{manageUserDataAction}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newWalkFixture(t, managesSwarm)
			req := f.file(t, c.powers, seeObjectsType)
			before := SwarmIDsForTest(f.mod.swarmState)

			if out := react(t, f.mod); len(out) != 0 {
				t.Fatalf("the reactor wrote %v; want nothing", out)
			}
			f.requireUnchanged(t, before)

			if objs := f.answer(t, f.userID, mustID(t, req), "approve", ""); len(objs) != 1 {
				t.Fatalf("the user's approval answered %v; want the Approval", objs)
			}
			requireBatch(t, f.storedAfter(len(before)), req, f.key)
		})
	}
}

// TestApproveRefusesFilerWithoutActiveMembership: neither the user nor a
// ManageSwarm node that holds the permit may approve the request of a filer
// whose membership expired, or of a filer that was never a member. The
// reactor of the node writes nothing, and the user's approval answers "no
// power" and writes nothing.
func TestApproveRefusesFilerWithoutActiveMembership(t *testing.T) {
	for _, c := range []struct {
		name     string
		validity time.Duration
	}{
		{"an expired membership", -time.Minute},
		{"no membership", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newWalkFixture(t, managesSwarm)
			req := permitRequest(adminNetworkType)
			if c.validity != 0 {
				seedMember(t, f.mod, f.userID, req.FiledBy, c.validity, manageSwarmAction)
			}
			if _, err := f.mod.swarmState.Add(nil, req); err != nil {
				t.Fatalf("add the request: %v", err)
			}
			id, before := mustID(t, req), SwarmIDsForTest(f.mod.swarmState)

			for _, actor := range []*astral.Identity{f.userID, f.nodeID} {
				if f.authority.Authorize(astral.NewContext(nil), contractRequestAction(actor, id)) {
					t.Errorf("%v may approve the request; want refused", actor)
				}
			}
			if out := react(t, f.mod); len(out) != 0 {
				t.Errorf("the reactor wrote %v; want nothing", out)
			}
			requireRefusal(t, f.answer(t, f.userID, id, "approve", ""), usermod.ErrNoPower.Error())
			f.requireUnchanged(t, before)
		})
	}
}

// TestHostIgnoresLinkForLapsedFiler: the host asks ApproveContractRequestAction
// of the issuer of its host link when it reads that link (apphost hostLink).
// A ManageSwarm node that approved the request of a Member host as the user
// asked passes that check while the host's membership is active, and fails it
// once the membership lapses, so the host links no app through it.
func TestHostIgnoresLinkForLapsedFiler(t *testing.T) {
	const membership = 500 * time.Millisecond
	f := newWalkFixture(t, managesSwarm)
	req := permitRequest(seeObjectsType)
	seedMembership(t, f.mod, f.userID, req.FiledBy, membership)
	lapsed := time.Now().Add(membership)
	if _, err := f.mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}
	id := mustID(t, req)

	if objs := f.answer(t, f.userID, id, "approve", ""); len(objs) != 1 {
		t.Fatalf("the user's approval answered %v; want the Approval", objs)
	}
	if !f.authority.Authorize(astral.NewContext(nil), contractRequestAction(f.nodeID, id)) {
		t.Fatal("the host refuses the issuer of its host link while it is a member; want allowed")
	}
	time.Sleep(time.Until(lapsed))
	if f.authority.Authorize(astral.NewContext(nil), contractRequestAction(f.nodeID, id)) {
		t.Fatal("the host allows the issuer of its host link after its membership lapsed; want refused")
	}
}

// TestAnswerContractSkipsExpelledFilerAndExpiredRequest: the reactor of a
// ManageSwarm node that holds the permit writes nothing for the request of a
// ManageSwarm filer whose Expulsion the set holds, or for a request whose
// Timeout has passed.
func TestAnswerContractSkipsExpelledFilerAndExpiredRequest(t *testing.T) {
	t.Run("expelled filer", func(t *testing.T) {
		f := newWalkFixture(t, managesSwarm)
		req := f.file(t, managesSwarm, adminNetworkType)
		expulsion := &user.SignedExpulsion{Expulsion: &user.Expulsion{Issuer: f.userID, Subject: req.FiledBy}, IssuerSig: validSig()}
		if _, err := f.mod.swarmState.Add(nil, expulsion); err != nil {
			t.Fatalf("add the expulsion: %v", err)
		}
		before := SwarmIDsForTest(f.mod.swarmState)

		if out := react(t, f.mod); len(out) != 0 {
			t.Fatalf("the reactor wrote %v for an expelled filer; want nothing", out)
		}
		f.requireUnchanged(t, before)
	})
	t.Run("expired request", func(t *testing.T) {
		f := newWalkFixture(t, managesSwarm)
		req := permitRequest(adminNetworkType)
		filedAt := astral.Time(time.Now().Add(-2 * user.RequestTimeout))
		req.FiledAt, req.Timeout = filedAt, user.RequestDeadline(filedAt)
		seedMember(t, f.mod, f.userID, req.FiledBy, time.Hour, manageSwarmAction)
		if _, err := f.mod.swarmState.Add(nil, req); err != nil {
			t.Fatalf("add the request: %v", err)
		}
		before := SwarmIDsForTest(f.mod.swarmState)

		if out := react(t, f.mod); len(out) != 0 {
			t.Fatalf("the reactor wrote %v for an expired request; want nothing", out)
		}
		f.requireUnchanged(t, before)
	})
}

// TestAnswerContractFinishesCutBatch: a set that holds this node's Approval
// and proposal for a request, without its signature on the proposal, as a
// restart that cut the batch short leaves it, makes the reactor return the
// stored Approval and proposal and the missing signature.
//
// why the stored ones: an ASN.1 signature is randomized, so a new Approval or
// proposal would be a second entry, and the filer would sign both proposals.
func TestAnswerContractFinishesCutBatch(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	req := f.file(t, managesSwarm, adminNetworkType)
	batch, err := f.mod.AnswerAs(astral.NewContext(nil), f.nodeID, mustID(t, req), true, usermod.AnswerAsDefault)
	if err != nil || len(batch) != 3 {
		t.Fatalf("approve: %v, %v; want a batch of three", batch, err)
	}
	for _, e := range batch[:2] {
		if _, err := f.mod.swarmState.Add(nil, e); err != nil {
			t.Fatalf("add %v: %v", e.ObjectType(), err)
		}
	}

	out := react(t, f.mod)

	requireBatch(t, out, req, f.key)
	for i, e := range batch[:2] {
		if !mustID(t, out[i]).IsEqual(mustID(t, e)) {
			t.Errorf("the reactor returned a new %v; want the stored one", e.ObjectType())
		}
	}
}

// partyKeys signs with each of keys, answers ErrKeyNotHeld for any other key,
// and accepts every signature as connectVerifier does.
type partyKeys struct {
	connectVerifier
	keys []*crypto.PrivateKey
}

func (h partyKeys) Sign(_ *astral.Context, key *crypto.PublicKey, obj crypto.SignableTextObject) (*crypto.Signature, error) {
	for _, k := range h.keys {
		if bytes.Equal(key.Key, secp256k1.PublicKey(k).Key) {
			return secp256k1mod.SignASN1(k, obj.SignableHash())
		}
	}
	return nil, &cryptomod.ErrKeyNotHeld{Key: key}
}

// fileOwn adds to the set of f a request that the node of f files for app,
// asking for permits, and returns it. The auth of f signs with the node key
// and with each of keys.
func (f *walkFixture) fileOwn(t *testing.T, app *astral.Identity, keys []*crypto.PrivateKey, permits ...*auth.Permit) *user.SignedContractRequest {
	t.Helper()
	f.authority.Crypto = partyKeys{keys: append([]*crypto.PrivateKey{f.key}, keys...)}
	f.authority.Add(f.mod.serveObjectsAuthorizers()...)
	body := user.NewContractRequest(f.nodeID, app, permits)
	req := &user.SignedContractRequest{ContractRequest: body, FiledBySig: validSig()}
	if _, err := f.mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}
	return req
}

// ownPermits returns unconstrained permits for SeeObjects and ServeObjects,
// the permits an object-provider app asks its host for.
func ownPermits() []*auth.Permit {
	return []*auth.Permit{
		{Action: astral.String8(seeObjectsType)},
		{Action: astral.String8(auth.ServeObjectsAction{}.ObjectType())},
	}
}

// storedAfter returns the entries the set of f holds after its first n.
func (f *walkFixture) storedAfter(n int) (out []astral.Object) {
	for _, id := range SwarmIDsForTest(f.mod.swarmState)[n:] {
		obj, _ := f.mod.swarmState.Get(id)
		out = append(out, obj)
	}
	return out
}

// requireAppLink fails unless objs is the answer of the node of f to its own
// request req: its Approval, and the contract from the node to the app of
// req that names req, carries each permit of req undelegable, expires within
// the hour of the node's membership, and is signed by the node key and
// appKey.
func requireAppLink(t *testing.T, f *walkFixture, objs []astral.Object, req *user.SignedContractRequest, appKey *crypto.PrivateKey) {
	t.Helper()
	id := mustID(t, req)
	if len(objs) != 2 {
		t.Fatalf("answered %v; want an Approval and the app link", objs)
	}
	a, aok := objs[0].(*user.SignedApproval)
	link, lok := objs[1].(*auth.SignedContract)
	if !aok || !lok || a.IsNil() || link.IsNil() {
		t.Fatalf("answered %v; want an Approval and the app link", objs)
	}
	if !a.Issuer.IsEqual(f.nodeID) || !a.RequestID.IsEqual(id) {
		t.Errorf("approved %v as %v; want %v as %v", a.RequestID, a.Issuer, id, f.nodeID)
	}
	if !link.Issuer.IsEqual(f.nodeID) || !link.Subject.IsEqual(req.Identity) || !link.RequestID.IsEqual(id) {
		t.Errorf("linked %v → %v for %v; want %v → %v for %v", link.Issuer, link.Subject, link.RequestID, f.nodeID, req.Identity, id)
	}
	if len(link.Permits) != len(req.Permits) {
		t.Fatalf("linked the permits %v; want those of %v", link.Permits, req.Permits)
	}
	for i, p := range link.Permits {
		if p.Action != req.Permits[i].Action || p.Delegation != 0 {
			t.Errorf("linked the permit %v:%v; want %v:0", p.Action, p.Delegation, req.Permits[i].Action)
		}
	}
	if expires := link.ExpiresAt.Time(); !expires.After(time.Now()) || expires.After(time.Now().Add(time.Hour)) {
		t.Errorf("the link expires at %v; want the expiry of the node's membership, within the hour", expires)
	}
	for name, sig := range map[string]error{
		"approval as the node": secp256k1mod.VerifyASN1(secp256k1.PublicKey(f.key), a.SignableHash(), a.IssuerSig),
		"link as the node":     secp256k1mod.VerifyASN1(secp256k1.PublicKey(f.key), link.SignableHash(), link.IssuerSig),
		"link as the app":      secp256k1mod.VerifyASN1(secp256k1.PublicKey(appKey), link.SignableHash(), link.SubjectSig),
	} {
		if sig != nil {
			t.Errorf("the %v does not verify: %v", name, sig)
		}
	}
}

// TestUserApprovesServeObjectsOnFilingHost: a ManageSwarm host files a request
// for SeeObjects and ServeObjects for an app whose key it holds. The user's
// approval through user.answer_request on the host writes the host's
// Approval and the link from the host to the app, each permit undelegable
// and signed by the host and the app key, and answers the Approval. A second
// approval answers the same Approval and writes nothing.
//
// why ServeObjects: the host grants it only as the issuer of the app link
// (AuthorizeServeObjectsAsIssuer), and the filer's request had no answerer.
func TestUserApprovesServeObjectsOnFilingHost(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	appKey := secp256k1.New()
	req := f.fileOwn(t, secp256k1.Identity(secp256k1.PublicKey(appKey)), []*crypto.PrivateKey{appKey}, ownPermits()...)
	id, n := mustID(t, req), len(SwarmIDsForTest(f.mod.swarmState))

	first := f.answer(t, f.userID, id, "approve", "")
	after := SwarmIDsForTest(f.mod.swarmState)
	second := f.answer(t, f.userID, id, "approve", "")

	requireAppLink(t, f, f.storedAfter(n), req, appKey)
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("answered %v, then %v; want one Approval each", first, second)
	}
	requireEntry(t, first[0], after[n])
	requireEntry(t, second[0], after[n])
	f.requireUnchanged(t, after)
}

// TestReactorNeverApprovesOwnRequest: the reactor of a ManageSwarm host writes
// nothing for a request the host filed for an app whose key it holds, and
// user.answer_request called by the host's own identity answers "no power"
// and writes nothing. Once the user approves the request, a pass of the
// reactor still writes nothing.
//
// why: the handler refuses the filer as the actor, so the direct link to the
// app needs the user's consent.
func TestReactorNeverApprovesOwnRequest(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	appKey := secp256k1.New()
	req := f.fileOwn(t, secp256k1.Identity(secp256k1.PublicKey(appKey)), []*crypto.PrivateKey{appKey}, ownPermits()...)
	id, before := mustID(t, req), SwarmIDsForTest(f.mod.swarmState)

	if out := react(t, f.mod); len(out) != 0 {
		t.Fatalf("the reactor wrote %v for the host's own request; want nothing", out)
	}
	requireRefusal(t, f.answer(t, f.nodeID, id, "approve", ""), usermod.ErrNoPower.Error())
	f.requireUnchanged(t, before)

	if objs := f.answer(t, f.userID, id, "approve", ""); len(objs) != 1 {
		t.Fatalf("the user's approval answered %v; want the Approval", objs)
	}
	after := SwarmIDsForTest(f.mod.swarmState)
	if out := react(t, f.mod); len(out) != 0 {
		t.Fatalf("the reactor wrote %v after the user's approval; want nothing", out)
	}
	f.requireUnchanged(t, after)
}

// TestOwnRequestOfMemberHostStaysUnanswerable: the user's approval through
// user.answer_request on the host that filed a request answers "no power" and
// writes nothing on a Member or a ManageUserData host, on a ManageSwarm host that may
// not issue a permit the request asks for, and on a ManageSwarm host that does
// not hold the app's key. The reactor of the host writes nothing either.
//
// why a Member or a ManageUserDataAction holder host: approveOwnRequest
// links the app directly only from a ManageSwarmAction holder, the power that
// approving a request needs (AuthorizeApproveContractRequest).
// why a permit only the user may issue: the handler admits the user's
// approval, so the refusal is approveOwnRequest's, because the host issues
// the link. A permit nobody may issue is refused at the handler.
func TestOwnRequestOfMemberHostStaysUnanswerable(t *testing.T) {
	appKey := secp256k1.New()
	app := secp256k1.Identity(secp256k1.PublicKey(appKey))
	notHeld := fmt.Errorf("%w: sign as subject: %w", usermod.ErrNoPower, &cryptomod.ErrKeyNotHeld{Key: secp256k1.FromIdentity(app)})
	// userIssues lets the user, and not the host, issue SeeNodeState.
	userIssues := func(f *walkFixture) {
		f.authority.Add(authmod.Func[*auth.SeeNodeStateAction](func(_ *astral.Context, a *auth.SeeNodeStateAction) bool {
			return a.Actor().IsEqual(f.userID)
		}))
	}
	for _, c := range []struct {
		name   string
		powers []string
		action string
		grant  func(*walkFixture)
		keys   []*crypto.PrivateKey
		want   string
	}{
		{"a Member host", nil, seeObjectsType, nil, []*crypto.PrivateKey{appKey}, usermod.ErrNoPower.Error()},
		{"a ManageUserData host", []string{manageUserDataAction}, seeObjectsType, nil, []*crypto.PrivateKey{appKey}, usermod.ErrNoPower.Error()},
		{"a ManageSwarm host and a permit only the user may issue", managesSwarm, seeNodeStateType, userIssues, []*crypto.PrivateKey{appKey}, usermod.ErrNoPower.Error()},
		{"a ManageSwarm host and a permit nobody may issue", managesSwarm, seeNodeStateType, nil, []*crypto.PrivateKey{appKey}, usermod.ErrNoPower.Error()},
		{"a ManageSwarm host without the app key", managesSwarm, seeObjectsType, nil, nil, notHeld.Error()},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newWalkFixture(t, c.powers)
			if c.grant != nil {
				c.grant(f)
			}
			req := f.fileOwn(t, app, c.keys, &auth.Permit{Action: astral.String8(c.action)})
			before := SwarmIDsForTest(f.mod.swarmState)

			if out := react(t, f.mod); len(out) != 0 {
				t.Fatalf("the reactor wrote %v; want nothing", out)
			}
			requireRefusal(t, f.answer(t, f.userID, mustID(t, req), "approve", ""), c.want)
			f.requireUnchanged(t, before)
		})
	}
}
