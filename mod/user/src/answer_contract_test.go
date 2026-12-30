package user

import (
	"bytes"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
	objectsapi "github.com/astralp2p/astral-go/api/objects"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/services"
	shellapi "github.com/astralp2p/astral-go/api/shell"
	userapi "github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

var (
	readObjectType     = objectsapi.ReadObjectAction{}.ObjectType()
	searchObjectType   = objectsapi.SearchObjectAction{}.ObjectType()
	registerSignerType = authapi.RegisterSignerAction{}.ObjectType()
)

// clauseRequest returns a stored ContractRequest that a new host files for
// a new app, asking for a clause for each of actions, open for an hour.
func clauseRequest(actions ...string) *userapi.SignedContractRequest {
	var clauses []*authapi.Clause
	for _, a := range actions {
		clauses = append(clauses, &authapi.Clause{Type: astral.String8(a)})
	}
	return clausesRequest(clauses...)
}

// clausesRequest returns a stored ContractRequest that a new host files for
// a new app, asking for clauses, open for an hour.
func clausesRequest(clauses ...*authapi.Clause) *userapi.SignedContractRequest {
	body := userapi.NewContractRequest(astral.GenerateIdentity(), astral.GenerateIdentity(), clauses)
	return &userapi.SignedContractRequest{ContractRequest: body, FiledBySig: validSig()}
}

// answerIDs returns the IDs of the entries of store in insertion order,
// leaving out the memberships the walk adds when a test indexes them
// (authWalk).
func answerIDs(store *swarmstate.Store) (ids []*astral.ObjectID) {
	store.Each(func(id *astral.ObjectID, obj astral.Object) bool {
		if sc, ok := obj.(*authapi.SignedContract); !ok || !userapi.IsMembership(sc.Contract) {
			ids = append(ids, id)
		}
		return true
	})
	return ids
}

// walkFixture is an answerFixture whose auth is a real walk with the
// Authorizers and the answer handler of the module, and whose node holds a
// Membership from the user that carries the clauses of powers.
type walkFixture struct {
	*answerFixture
	authority *authsrc.Module
	userID    *astral.Identity
	userKey   *cryptoapi.PrivateKey
}

func newWalkFixture(t *testing.T, powers []string, entries ...astral.Object) *walkFixture {
	t.Helper()
	f := newAnswerFixture(t, true, entries...)
	userKey := secp256k1api.New()
	userID := secp256k1api.Identity(secp256k1api.PublicKey(userKey))
	authority, mod := answerWalk(t, userID, f.nodeID)
	// why the set first: the membership the walk indexes goes to the set the
	// module reads (authWalk).
	mod.swarmState = f.mod.swarmState
	seedMember(t, authority, userID, f.nodeID, time.Hour, powers...)
	// why: the links of the node expire with its Membership.
	if err := setActive(mod, userID, &authapi.SignedContract{Contract: membershipOf(t, userID, f.nodeID, time.Hour)}); err != nil {
		t.Fatalf("seed active contract: %v", err)
	}
	// why a table of its own: the answer kinds of the table call the module
	// they were built for.
	mod.kinds = mod.newSwarmKinds([]core.Module{&kindModule{}})
	mod.Crypto = f.mod.Crypto
	mod.ready = f.mod.ready
	f.mod, f.auth = mod, nil
	return &walkFixture{answerFixture: f, authority: authority, userID: userID, userKey: userKey}
}

// holdUserKey has the node of f hold the user key beside its own.
func (f *walkFixture) holdUserKey() {
	f.mod.Crypto = partyKeys{keys: []*cryptoapi.PrivateKey{f.key, f.userKey}}
}

// file adds to the set of f a request that a filer holding a Membership with
// the clauses of powers files for a new app, asking for a clause for each of
// actions, and returns it.
func (f *walkFixture) file(t *testing.T, powers []string, actions ...string) *userapi.SignedContractRequest {
	t.Helper()
	return f.fileRequest(t, powers, clauseRequest(actions...))
}

// fileRequest adds req to the set of f, its filer holding a Membership with
// the clauses of powers, and returns it.
func (f *walkFixture) fileRequest(t *testing.T, powers []string, req *userapi.SignedContractRequest) *userapi.SignedContractRequest {
	t.Helper()
	seedMember(t, f.authority, f.userID, req.FiledBy, time.Hour, powers...)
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

// requireBatch fails unless objs is the answer of the node of key to the
// request req, in the order the set admits it: an Approval, a proposal of the
// link from the node to the filer of req with each clause of req delegable one
// hop, and the signature of the node on that link, each signed by key.
func requireBatch(t *testing.T, objs []astral.Object, req *userapi.SignedContractRequest, key *cryptoapi.PrivateKey) *authapi.Contract {
	t.Helper()
	return requireBatchAs(t, objs, req, key, key)
}

// requireBatchAs is requireBatch for the answer of the signer of signerKey: the
// signer's Approval and signature on the link, and the proposal of the link
// from the signer, which the node of nodeKey proposes and signs.
func requireBatchAs(t *testing.T, objs []astral.Object, req *userapi.SignedContractRequest, nodeKey, signerKey *cryptoapi.PrivateKey) *authapi.Contract {
	t.Helper()
	node, signer, id := secp256k1api.Identity(secp256k1api.PublicKey(nodeKey)), secp256k1api.Identity(secp256k1api.PublicKey(signerKey)), mustID(t, req)
	if len(objs) != 3 {
		t.Fatalf("answered %v; want an Approval, a proposal and a signature", objs)
	}
	a, aok := objs[0].(*userapi.SignedApproval)
	p, pok := objs[1].(*userapi.SignedContractProposal)
	s, sok := objs[2].(*userapi.ContractSignature)
	if !aok || !pok || !sok || a.IsNil() || p.IsNil() || p.Contract == nil {
		t.Fatalf("answered %v; want an Approval, a proposal and a signature", objs)
	}
	if !a.Issuer.IsEqual(signer) || !a.RequestID.IsEqual(id) {
		t.Errorf("approved %v as %v; want %v as %v", a.RequestID, a.Issuer, id, signer)
	}
	c := p.Contract
	if !p.ProposedBy.IsEqual(node) || !c.Issuer.IsEqual(signer) || !c.Subject.IsEqual(req.FiledBy) || !c.RequestID.IsEqual(id) {
		t.Errorf("%v proposed %v → %v for %v; want %v → %v for %v", p.ProposedBy, c.Issuer, c.Subject, c.RequestID, signer, req.FiledBy, id)
	}
	if len(c.Clauses) != len(req.Permits) {
		t.Fatalf("proposed the permits %v; want those of %v", c.Clauses, req.Permits)
	}
	for i, clause := range c.Clauses {
		if clause.Type != req.Permits[i].Type || clause.Delegation != 1 {
			t.Errorf("proposed the permit %v:%v; want %v:1", clause.Type, clause.Delegation, req.Permits[i].Type)
		}
	}
	if !s.ProposalID.IsEqual(mustID(t, p)) || !s.Signer.IsEqual(signer) {
		t.Errorf("signed the proposal %v as %v; want %v as %v", s.ProposalID, s.Signer, mustID(t, p), signer)
	}
	nodePub, signerPub := secp256k1api.PublicKey(nodeKey), secp256k1api.PublicKey(signerKey)
	for name, sig := range map[string]error{
		"approval": secp256k1mod.VerifyASN1(signerPub, a.SignableHash(), a.IssuerSig),
		"proposal": secp256k1mod.VerifyASN1(nodePub, p.SignableHash(), p.ProposedBySig),
		"contract": secp256k1mod.VerifyASN1(signerPub, c.SignableHash(), s.Sig),
	} {
		if sig != nil {
			t.Errorf("the key of the %v did not sign the %v: %v", name, name, sig)
		}
	}
	return c
}

// TestApproverWritesApprovalProposalSignatureTogether: a Privileged node that
// the user asks through userapi.answer_request to approve the request of a Member
// filer writes its Approval, its proposal of the link to the filer and its
// signature on that link at once, the Approval answered. The link expires
// with the node's membership, which ends before the request's validity. A
// second approval answers the same Approval and writes nothing.
func TestApproverWritesApprovalProposalSignatureTogether(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	req := f.file(t, nil, readObjectType, searchObjectType)
	id := mustID(t, req)

	first := f.answer(t, f.userID, id, "approve", "")
	after := answerIDs(f.mod.swarmState)
	second := f.answer(t, f.userID, id, "approve", "")

	var stored []astral.Object
	for _, eid := range after[1:] {
		obj, _ := f.mod.swarmState.Get(eid)
		stored = append(stored, obj)
	}
	c := requireBatch(t, stored, req, f.key)
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("answered %v, then %v; want one Approval each", first, second)
	}
	requireEntry(t, first[0], after[1])
	requireEntry(t, second[0], after[1])
	f.requireUnchanged(t, after)

	expires := c.ExpiresAt.Time()
	if !expires.After(time.Now()) || expires.After(time.Now().Add(time.Hour)) {
		t.Errorf("the link expires at %v; want the expiry of the node's membership, within the hour", expires)
	}
}

// TestNodeWithoutOwnClauseDoesNotAnswer: the reactor of a node that may not
// pass on every clause of a request of a Privileged filer writes nothing, and
// userapi.answer_request called by the user reports "no power" there: a
// Privileged node that does not hold the clause, and a Member, which holds it
// through its node clause on its own node alone. A Privileged node that holds
// every clause answers on its own.
func TestNodeWithoutOwnClauseDoesNotAnswer(t *testing.T) {
	for _, c := range []struct {
		name    string
		powers  []string
		action  string
		answers bool
	}{
		{"a Privileged node without the permit", managesSwarm, registerSignerType, false},
		{"a Member holding the permit on its own node", nil, readObjectType, false},
		{"a Privileged node holding the permit", managesSwarm, readObjectType, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newWalkFixture(t, c.powers)
			req := f.file(t, managesSwarm, c.action)
			before := answerIDs(f.mod.swarmState)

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

// TestNoNodeApprovesADiscoveryRequest: a Privileged node holds DiscoverService
// by its manager role, which is no chain root, so it issues no clause of it:
// its reactor writes nothing for a Privileged filer, and the user's approval
// on it answers "no power" for a Member filer. A request for an unscoped
// clause, which ValidateClause refuses, is answered by neither.
func TestNoNodeApprovesADiscoveryRequest(t *testing.T) {
	scoped := discoveryClause(t, "player", 0)
	for _, c := range []struct {
		name   string
		powers []string
		clause *authapi.Clause
	}{
		{"a Privileged filer", managesSwarm, scoped},
		{"a Member filer", nil, scoped},
		{"an unscoped permit", managesSwarm, &authapi.Clause{Type: scoped.Type}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newWalkFixture(t, managesSwarm)
			f.authority.Add(authmod.ByRole[*userapi.SwarmManagerRole, *services.DiscoverServiceAction]())
			req := f.fileRequest(t, c.powers, clausesRequest(c.clause))
			before := answerIDs(f.mod.swarmState)

			if out := react(t, f.mod); len(out) != 0 {
				t.Fatalf("the reactor wrote %v; want nothing", out)
			}
			requireRefusal(t, f.answer(t, f.userID, mustID(t, req), "approve", ""), usermod.ErrNoPower.Error())
			f.requireUnchanged(t, before)
		})
	}
}

// TestOnlyTheUserApprovesAVFSWrite: a manager node writes nothing on its own
// for a manager filer's request for a VFS write, and answers "no power" as
// itself, though the user lent it a delegable write of the same VFS. The
// approval as the user writes the link from the user, for the requested VFS.
func TestOnlyTheUserApprovesAVFSWrite(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	vfsID := astral.GenerateIdentity()
	indexReads(t, f.authority, f.userID, f.nodeID, vfsID, 1)
	vfses := astral.NewBundle()
	if err := vfses.Append(vfsID); err != nil {
		t.Fatalf("list the VFS: %v", err)
	}
	clause := &authapi.Clause{Type: astral.String8(vfsapi.WriteAction{}.ObjectType()), Constraints: vfses}
	req := f.fileRequest(t, managesSwarm, clausesRequest(clause))
	id, before := mustID(t, req), answerIDs(f.mod.swarmState)

	if out := react(t, f.mod); len(out) != 0 {
		t.Fatalf("the reactor wrote %v; want nothing", out)
	}
	requireRefusal(t, f.answerAs(t, f.userID, id, "approve", "node", ""), usermod.ErrNoPower.Error())
	f.requireUnchanged(t, before)

	f.holdUserKey()
	if objs := f.answerAs(t, f.userID, id, "approve", "user", ""); len(objs) != 1 {
		t.Fatalf("the approval as the user answered %v; want the Approval", objs)
	}
	c := requireBatchAs(t, f.storedAfter(len(before)), req, f.key, f.userKey)
	lent := &vfsapi.WriteAction{Check: authapi.NewCheck(req.FiledBy), VFSID: vfsID}
	if !c.Clauses[0].Allows(lent) {
		t.Errorf("the link carries %v; want the write of the requested VFS", c.Clauses[0])
	}
	lent.VFSID = astral.GenerateIdentity()
	if c.Clauses[0].Allows(lent) {
		t.Error("the link covers a VFS the request does not name")
	}
}

// TestTheUserApprovesNoVFSWriteWithoutAVFS: the approval as the user of a
// request for a VFS write whose clause names no VFS answers "no power".
func TestTheUserApprovesNoVFSWriteWithoutAVFS(t *testing.T) {
	zero := astral.NewBundle()
	if err := zero.Append(&astral.Identity{}); err != nil {
		t.Fatalf("list the zero identity: %v", err)
	}
	for name, constraints := range map[string]*astral.Bundle{
		"no constraints": nil, "an empty bundle": astral.NewBundle(), "the zero identity": zero,
	} {
		t.Run(name, func(t *testing.T) {
			f := newWalkFixture(t, managesSwarm)
			f.holdUserKey()
			clause := &authapi.Clause{Type: astral.String8(vfsapi.WriteAction{}.ObjectType()), Constraints: constraints}
			req := f.fileRequest(t, nil, clausesRequest(clause))
			before := answerIDs(f.mod.swarmState)

			requireRefusal(t, f.answerAs(t, f.userID, mustID(t, req), "approve", "user", ""), usermod.ErrNoPower.Error())
			f.requireUnchanged(t, before)
		})
	}
}

// TestAnswerContractWaitsForFiledAt: the reactor of a Privileged node that
// holds the clause writes nothing and reports no error for a request of a
// Privileged filer filed 200 ms ahead, and a pass after its FiledAt writes the
// batch.
//
// why: a filer whose clock runs ahead files such a request, and AnswerAs
// refuses it until its FiledAt.
func TestAnswerContractWaitsForFiledAt(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	req := clauseRequest(readObjectType)
	filedAt := time.Now().Add(200 * time.Millisecond)
	req.FiledAt, req.Timeout = astral.Time(filedAt), userapi.RequestDeadline(astral.Time(filedAt))
	seedMember(t, f.authority, f.userID, req.FiledBy, time.Hour, managerRole)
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

func (c signCounter) Sign(ctx *astral.Context, key *cryptoapi.PublicKey, obj cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	c.signed.Add(1)
	return c.nodeKeyCrypto.Sign(ctx, key, obj)
}

// TestDeniedClauseNeverSigned: a request that asks for an action no chain-root
// role backs beside one the node holds is answered by no node, and nothing is
// signed for it: the reactor of a Privileged node writes nothing for a
// Privileged filer, and the user's approval answers "no power". With the same
// action carrying constraints it takes not, an approval answers "no power"
// and writes nothing even when auth allows every action, as an external
// authority may for the caller.
func TestDeniedClauseNeverSigned(t *testing.T) {
	for _, denied := range []string{
		shellapi.SudoAction{}.ObjectType(), objectsapi.StoreObjectAction{}.ObjectType(),
		apphost.HoldObjectAction{}.ObjectType(), objectsapi.DeleteObjectAction{}.ObjectType(),
		apphost.RegisterHandlerAction{}.ObjectType(), nodes.ResolveEndpointsAction{}.ObjectType(),
		apphost.ApproveAppRegistrationAction{}.ObjectType(), userapi.ApproveContractRequestAction{}.ObjectType(),
		userapi.AnswerRequestAction{}.ObjectType(),
	} {
		t.Run(denied, func(t *testing.T) {
			walk := newWalkFixture(t, managesSwarm)
			req := walk.file(t, managesSwarm, readObjectType, denied)
			constrained := &authapi.Clause{Type: astral.String8(denied), Constraints: astral.NewBundle()}
			if err := constrained.Constraints.Append(&astral.Ack{}); err != nil {
				t.Fatal(err)
			}
			invalid := clausesRequest(&authapi.Clause{Type: astral.String8(readObjectType)}, constrained)
			allowAll := newAnswerFixture(t, true, invalid)
			before, beforeInvalid := answerIDs(walk.mod.swarmState), answerIDs(allowAll.mod.swarmState)
			var signed atomic.Int32
			for _, f := range []*answerFixture{walk.answerFixture, allowAll} {
				f.mod.Crypto = signCounter{nodeKeyCrypto: f.mod.Crypto.(nodeKeyCrypto), signed: &signed}
			}

			if out := react(t, walk.mod); len(out) != 0 {
				t.Errorf("the reactor wrote %v; want nothing", out)
			}
			requireRefusal(t, walk.answer(t, walk.userID, mustID(t, req), "approve", ""), usermod.ErrNoPower.Error())
			walk.requireUnchanged(t, before)

			objs := allowAll.answer(t, astral.GenerateIdentity(), mustID(t, invalid), "approve", "")
			want := fmt.Errorf("%w: %w: %v: takes no constraints", usermod.ErrNoPower, authapi.ErrInvalidClause, denied)
			requireRefusal(t, objs, want.Error())
			allowAll.requireUnchanged(t, beforeInvalid)
			if n := signed.Load(); n != 0 {
				t.Fatalf("signed %d times for a denied permit; want never", n)
			}
		})
	}
}

// TestTwoPrivilegedAnswerDifferentlyBothStored: two Privileged nodes whose
// sets sync answer one request of a Privileged filer as the user asks them,
// the first with an approval, the second with a Decline. The set holds both
// answers, and a later pass of either reactor writes nothing: each node has
// answered.
func TestTwoPrivilegedAnswerDifferentlyBothStored(t *testing.T) {
	first, second := newWalkFixture(t, managesSwarm), newWalkFixture(t, managesSwarm)
	req := first.file(t, managesSwarm, readObjectType)
	id := mustID(t, req)
	second.mod.swarmState = first.mod.swarmState
	seedMember(t, second.authority, second.userID, req.FiledBy, time.Hour, managerRole)

	approved := first.answer(t, first.userID, id, "approve", "")
	declined := second.answer(t, second.userID, id, "decline", "")
	after := answerIDs(first.mod.swarmState)

	if len(approved) != 1 || len(declined) != 1 {
		t.Fatalf("answered %v and %v; want one answer each", approved, declined)
	}
	requireEntry(t, approved[0], after[1])
	d, ok := declined[0].(*userapi.SignedDecline)
	if !ok || d.IsNil() || !d.Issuer.IsEqual(second.nodeID) {
		t.Fatalf("the second node answered %v; want its Decline", declined[0])
	}
	if len(after) != 5 || !after[4].IsEqual(mustID(t, d)) {
		t.Fatalf("the set holds %v; want the request, the batch of the first node and the Decline", after)
	}
	for _, f := range []*walkFixture{first, second} {
		if out := react(t, f.mod); len(out) != 0 {
			t.Errorf("the reactor of %v wrote %v after it answered; want nothing", f.nodeID, out)
		}
	}
	first.requireUnchanged(t, after)
}

// TestApprovalByDepoweredIssuerNotActedOn: the batch of a Privileged node that
// approved a request stays in the set once the node is expelled, and the
// filer neither signs its link nor builds a contract from it. With no
// expulsion, the same entries make the contract.
func TestApprovalByDepoweredIssuerNotActedOn(t *testing.T) {
	for _, expelled := range []bool{true, false} {
		t.Run(fmt.Sprintf("expelled %v", expelled), func(t *testing.T) {
			hostKey, userID := secp256k1api.New(), astral.GenerateIdentity()
			host := secp256k1api.Identity(secp256k1api.PublicKey(hostKey))
			body := userapi.NewContractRequest(host, astral.GenerateIdentity(), []*authapi.Clause{{Type: astral.String8(readObjectType)}})
			req := &userapi.SignedContractRequest{ContractRequest: body, FiledBySig: validSig()}
			f := newAnswerFixture(t, true, req)
			batch, err := f.mod.AnswerAs(astral.NewContext(nil), f.nodeID, mustID(t, req), true)
			if err != nil {
				t.Fatalf("approve: %v", err)
			}
			if expelled {
				batch = append(batch, &userapi.SignedExpulsion{Expulsion: &userapi.Expulsion{Issuer: userID, Subject: f.nodeID}})
			}
			store := f.mod.swarmState
			for _, e := range batch {
				if _, err := store.Add(nil, e); err != nil {
					t.Fatalf("add %v: %v", e.ObjectType(), err)
				}
			}

			reactors := newSwarmReactors(silentLog(host))
			signer := &subjectSigner{node: host, sign: (&nodeKey{key: hostKey}).sign}
			reactors.attach("subject_signer", usermod.ReactOn(signer.react))
			reactors.attach("assembler", assembler{})
			for range 2 {
				reactors.pass(astral.NewContext(nil), swarmView{store, func() *astral.Identity { return userID }}, store.Add)
			}

			proposalID := mustID(t, batch[1])
			contract := findEntry(store, func(sc *authapi.SignedContract) bool { return !sc.IsNil() })
			switch signedByHost := signatureOf(store, proposalID, host) != nil; {
			case expelled && (signedByHost || contract != nil):
				t.Fatalf("the host signed: %v, and built %v; want neither for an expelled approver", signedByHost, contract)
			case !expelled && (!signedByHost || contract == nil || !contract.Issuer.IsEqual(f.nodeID)):
				t.Fatalf("the host signed: %v, and built %v; want the contract of %v", signedByHost, contract, f.nodeID)
			}
		})
	}
}

// TestAnswerIgnoresStoredAnswerWithoutRequestID: an Approval and a Decline of
// this node and of the user, and a proposal of this node, that name no request
// stay in the set and answer no request: the approval and decline as the user
// of a request of a module's kind write new entries, and the reactor still
// answers the contract request of a Privileged filer.
//
// why: a member may sign an entry with a nil RequestID, and a lookup that
// compared it panicked.
func TestAnswerIgnoresStoredAnswerWithoutRequestID(t *testing.T) {
	other := newKindRequest(astral.GenerateIdentity())
	f := newWalkFixture(t, managesSwarm, other)
	contract := f.file(t, managesSwarm, readObjectType)
	noRequest := &authapi.Contract{Issuer: f.nodeID, Subject: astral.GenerateIdentity()}
	entries := []astral.Object{
		&userapi.SignedContractProposal{ContractProposal: &userapi.ContractProposal{Contract: noRequest, ProposedBy: f.nodeID}, ProposedBySig: validSig()},
	}
	for _, issuer := range []*astral.Identity{f.nodeID, f.userID} {
		entries = append(entries,
			&userapi.SignedApproval{Approval: userapi.NewApproval(issuer, nil), IssuerSig: validSig()},
			&userapi.SignedDecline{Decline: userapi.NewDecline(issuer, nil), IssuerSig: validSig()})
	}
	for _, e := range entries {
		if _, err := f.mod.swarmState.Add(nil, e); err != nil {
			t.Fatalf("add %v: %v", e.ObjectType(), err)
		}
	}

	f.holdUserKey()
	for _, word := range []string{"approve", "decline"} {
		objs := f.answerAs(t, f.userID, mustID(t, other), word, "user", "")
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
			if f.authority.Authorize(astral.NewContext(nil), contractRequestAction(actor, id, nil)) {
				t.Errorf("%v may approve %v; want no contract request to approve", actor, id)
			}
		}
	}
}

// TestFilerMayNotApproveItsOwnContractRequest: a Privileged node that filed a
// request, and holds every clause it asks for, may not approve it, while the
// user may.
func TestFilerMayNotApproveItsOwnContractRequest(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	body := userapi.NewContractRequest(f.nodeID, astral.GenerateIdentity(), []*authapi.Clause{{Type: astral.String8(readObjectType)}})
	req := &userapi.SignedContractRequest{ContractRequest: body, FiledBySig: validSig()}
	if _, err := f.mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}
	id := mustID(t, req)

	if f.authority.Authorize(astral.NewContext(nil), contractRequestAction(f.nodeID, id, nil)) {
		t.Error("the filer may approve its own request; want refused")
	}
	if !f.authority.Authorize(astral.NewContext(nil), contractRequestAction(f.userID, id, nil)) {
		t.Error("the user may not approve the request; want allowed")
	}
	if out := react(t, f.mod); len(out) != 0 {
		t.Errorf("the reactor of the filer wrote %v; want nothing", out)
	}
}

// TestReactorLeavesMemberFilerToTheUser: the reactor of a Privileged node that
// holds SearchObject writes nothing for the request of a Member or a Trusted
// filer that asks for it, and the user's approval through
// userapi.answer_request on that node writes the batch.
//
// why: the link names the filer with delegation 1, so an automatic answer
// would give the filer the Privileged row, the user's key object included.
func TestReactorLeavesMemberFilerToTheUser(t *testing.T) {
	for name, powers := range map[string][]string{"member": nil, "trusted": {trustedRole}} {
		t.Run(name, func(t *testing.T) {
			f := newWalkFixture(t, managesSwarm)
			req := f.file(t, powers, searchObjectType)
			before := answerIDs(f.mod.swarmState)

			if out := react(t, f.mod); len(out) != 0 {
				t.Fatalf("the reactor wrote %v; want nothing", out)
			}
			f.requireUnchanged(t, before)

			if objs := f.answer(t, f.userID, mustID(t, req), "approve", ""); len(objs) != 1 {
				t.Fatalf("the user's approval answered %v; want the Approval", objs)
			}
			var stored []astral.Object
			for _, eid := range answerIDs(f.mod.swarmState)[1:] {
				obj, _ := f.mod.swarmState.Get(eid)
				stored = append(stored, obj)
			}
			requireBatch(t, stored, req, f.key)
		})
	}
}

// TestApproveRefusesFilerWithoutActiveMembership: neither the user nor a
// Privileged node that holds the clause may approve the request of a filer
// whose membership expired, or of a filer that was never a member. The
// reactor of the node writes nothing, and the user's approval answers "no
// power" and writes nothing.
func TestApproveRefusesFilerWithoutActiveMembership(t *testing.T) {
	for _, c := range []struct {
		name     string
		validity time.Duration
	}{
		{"an expired Privileged membership", -time.Minute},
		{"no membership", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newWalkFixture(t, managesSwarm)
			req := clauseRequest(readObjectType)
			if c.validity != 0 {
				seedMember(t, f.authority, f.userID, req.FiledBy, c.validity, managerRole)
			}
			if _, err := f.mod.swarmState.Add(nil, req); err != nil {
				t.Fatalf("add the request: %v", err)
			}
			id, before := mustID(t, req), answerIDs(f.mod.swarmState)

			for _, actor := range []*astral.Identity{f.userID, f.nodeID} {
				if f.authority.Authorize(astral.NewContext(nil), contractRequestAction(actor, id, nil)) {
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
// A Privileged node that approved the request of a Member host as the user
// asked passes that check while the host's membership is active, and fails it
// once the membership lapses, so the host links no app through it.
func TestHostIgnoresLinkForLapsedFiler(t *testing.T) {
	const membership = 500 * time.Millisecond
	f := newWalkFixture(t, managesSwarm)
	req := clauseRequest(searchObjectType)
	seedMember(t, f.authority, f.userID, req.FiledBy, membership)
	lapsed := time.Now().Add(membership)
	if _, err := f.mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}
	id := mustID(t, req)

	if objs := f.answer(t, f.userID, id, "approve", ""); len(objs) != 1 {
		t.Fatalf("the user's approval answered %v; want the Approval", objs)
	}
	if !f.authority.Authorize(astral.NewContext(nil), contractRequestAction(f.nodeID, id, nil)) {
		t.Fatal("the host refuses the issuer of its host link while it is a member; want allowed")
	}
	time.Sleep(time.Until(lapsed))
	if f.authority.Authorize(astral.NewContext(nil), contractRequestAction(f.nodeID, id, nil)) {
		t.Fatal("the host allows the issuer of its host link after its membership lapsed; want refused")
	}
}

// TestAnswerContractSkipsExpelledFilerAndExpiredRequest: the reactor of a
// Privileged node that holds the clause writes nothing for the request of a
// Privileged filer whose Expulsion the set holds, or for a request whose
// Timeout has passed.
func TestAnswerContractSkipsExpelledFilerAndExpiredRequest(t *testing.T) {
	t.Run("expelled filer", func(t *testing.T) {
		f := newWalkFixture(t, managesSwarm)
		req := f.file(t, managesSwarm, readObjectType)
		expulsion := &userapi.SignedExpulsion{Expulsion: &userapi.Expulsion{Issuer: f.userID, Subject: req.FiledBy}, IssuerSig: validSig()}
		if _, err := f.mod.swarmState.Add(nil, expulsion); err != nil {
			t.Fatalf("add the expulsion: %v", err)
		}
		before := answerIDs(f.mod.swarmState)

		if out := react(t, f.mod); len(out) != 0 {
			t.Fatalf("the reactor wrote %v for an expelled filer; want nothing", out)
		}
		f.requireUnchanged(t, before)
	})
	t.Run("expired request", func(t *testing.T) {
		f := newWalkFixture(t, managesSwarm)
		req := clauseRequest(readObjectType)
		filedAt := astral.Time(time.Now().Add(-2 * userapi.RequestTimeout))
		req.FiledAt, req.Timeout = filedAt, userapi.RequestDeadline(filedAt)
		seedMember(t, f.authority, f.userID, req.FiledBy, time.Hour, managerRole)
		if _, err := f.mod.swarmState.Add(nil, req); err != nil {
			t.Fatalf("add the request: %v", err)
		}
		before := answerIDs(f.mod.swarmState)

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
	req := f.file(t, managesSwarm, readObjectType)
	batch, err := f.mod.AnswerAs(astral.NewContext(nil), f.nodeID, mustID(t, req), true)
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
// and accepts every signature as acceptingVerifier does.
type partyKeys struct {
	acceptingVerifier
	keys []*cryptoapi.PrivateKey
}

func (h partyKeys) Sign(_ *astral.Context, key *cryptoapi.PublicKey, obj cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	for _, k := range h.keys {
		if bytes.Equal(key.Key, secp256k1api.PublicKey(k).Key) {
			return secp256k1mod.SignASN1(k, obj.SignableHash())
		}
	}
	return nil, &cryptomod.ErrKeyNotHeld{Key: key}
}

// storedAfter returns the entries the set of f holds after its first n.
func (f *walkFixture) storedAfter(n int) (out []astral.Object) {
	for _, id := range answerIDs(f.mod.swarmState)[n:] {
		obj, _ := f.mod.swarmState.Get(id)
		out = append(out, obj)
	}
	return out
}

// TestFilerNodeApprovesItsOwnRequestAsTheUser: the reactor of a Privileged
// node writes nothing for a request the node filed, and userapi.answer_request
// as the node answers "no power", since the filer may not approve its own
// request. As the user, it answers the user's Approval, the node's proposal of
// the link from the user to the node, which no expiry of the node's membership
// bounds, and the user's signature on it; the node signs as the subject, and
// the contract assembles.
//
// why the user key: the proposal is the node's, and the Approval and the
// contract carry the user's signatures.
func TestFilerNodeApprovesItsOwnRequestAsTheUser(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	body := userapi.NewContractRequest(f.nodeID, astral.GenerateIdentity(), []*authapi.Clause{{Type: astral.String8(readObjectType)}})
	req := &userapi.SignedContractRequest{ContractRequest: body, FiledBySig: validSig()}
	if _, err := f.mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}
	id, before := mustID(t, req), answerIDs(f.mod.swarmState)

	if out := react(t, f.mod); len(out) != 0 {
		t.Fatalf("the reactor wrote %v for the node's own request; want nothing", out)
	}
	requireRefusal(t, f.answerAs(t, f.userID, id, "approve", "node", ""), usermod.ErrNoPower.Error())
	f.mod.Crypto = partyKeys{keys: []*cryptoapi.PrivateKey{f.key}}
	noKey := fmt.Errorf("sign the answer: %w", &cryptomod.ErrKeyNotHeld{Key: secp256k1api.FromIdentity(f.userID)})
	requireRefusal(t, f.answerAs(t, f.userID, id, "approve", "user", ""), noKey.Error())
	f.requireUnchanged(t, before)

	f.holdUserKey()
	if objs := f.answerAs(t, f.userID, id, "approve", "user", ""); len(objs) != 1 {
		t.Fatalf("the approval as the user answered %v; want the Approval", objs)
	}
	c := requireBatchAs(t, f.storedAfter(1), req, f.key, f.userKey)
	if expires := c.ExpiresAt.Time(); expires.Before(time.Now().Add(24 * time.Hour)) {
		t.Errorf("the link expires at %v; want no bound from the node's membership, which ends within the hour", expires)
	}

	store := f.mod.swarmState
	reactors := newSwarmReactors(silentLog(f.nodeID))
	signer := &subjectSigner{node: f.nodeID, sign: (&nodeKey{key: f.key}).sign}
	reactors.attach("subject_signer", usermod.ReactOn(signer.react))
	reactors.attach("assembler", assembler{})
	for range 2 {
		reactors.pass(astral.NewContext(nil), swarmView{store, f.mod.Identity}, store.Add)
	}
	contract := findEntry(store, func(sc *authapi.SignedContract) bool { return !sc.IsNil() })
	if contract == nil || !contract.Issuer.IsEqual(f.userID) || !contract.Subject.IsEqual(f.nodeID) {
		t.Fatalf("assembled %v; want the contract from the user to the node", contract)
	}
}

// TestDeclineAsTheUserEndsTheAnswerContractRule: a Decline signed by the user
// key ends the rule of the reactor of a Privileged node for a request of a
// Privileged filer, as a Decline of the node does, and a pass with no Decline
// writes the batch.
func TestDeclineAsTheUserEndsTheAnswerContractRule(t *testing.T) {
	for _, as := range []string{"", "node", "user"} {
		t.Run("declined as "+as, func(t *testing.T) {
			f := newWalkFixture(t, managesSwarm)
			f.holdUserKey()
			req := f.file(t, managesSwarm, readObjectType)

			if as != "" {
				objs := f.answerAs(t, f.userID, mustID(t, req), "decline", as, "")
				d, ok := objs[0].(*userapi.SignedDecline)
				if len(objs) != 1 || !ok || d.IsNil() || !d.RequestID.IsEqual(mustID(t, req)) {
					t.Fatalf("answered %v; want a Decline of the request", objs)
				}
				key := f.key
				if as == "user" {
					key = f.userKey
				}
				if !d.Issuer.IsEqual(secp256k1api.Identity(secp256k1api.PublicKey(key))) {
					t.Fatalf("declined as %v; want the %v", d.Issuer, as)
				}
				if err := secp256k1mod.VerifyASN1(secp256k1api.PublicKey(key), d.SignableHash(), d.IssuerSig); err != nil {
					t.Fatalf("the key of the %v did not sign the Decline: %v", as, err)
				}
			}

			out := react(t, f.mod)

			if as == "" {
				requireBatch(t, out, req, f.key)
			} else if len(out) != 0 {
				t.Fatalf("the reactor wrote %v after a Decline as the %v; want nothing", out, as)
			}
		})
	}
}
