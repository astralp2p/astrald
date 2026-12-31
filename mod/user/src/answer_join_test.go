package user

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// signCall is one call of recordingCrypto.Sign.
type signCall struct {
	key *crypto.PublicKey
	obj crypto.SignableTextObject
}

// recordingCrypto signs as anyone with the marker signature and records each
// call.
type recordingCrypto struct {
	markerCrypto
	calls []signCall
}

func (c *recordingCrypto) Sign(_ *astral.Context, key *crypto.PublicKey, obj crypto.SignableTextObject) (*crypto.Signature, error) {
	c.calls = append(c.calls, signCall{key: key, obj: obj})
	return validSig(), nil
}

// handlerAuth is indexAuth whose Authorize asks the answer handlers of mod.
type handlerAuth struct {
	*indexAuth
	mod *Module
}

func (a handlerAuth) Authorize(ctx *astral.Context, object astral.Object) bool {
	action, ok := object.(auth.Authorizable)
	if !ok {
		return false
	}

	return handlersAllow(a.mod, ctx, action) || a.indexAuth.Authorize(ctx, action)
}

// joinAnswerFixture is a claimed node that holds the user key, in a swarm
// where carrier, a member other than the node, carries the join of joiner.
// Its crypto records every signature, and its auth asks the module's answer
// handlers.
type joinAnswerFixture struct {
	*carryFixture
	crypto  *recordingCrypto
	carrier *astral.Identity
}

func newJoinAnswerFixture(t *testing.T) *joinAnswerFixture {
	t.Helper()
	f := &joinAnswerFixture{carryFixture: newCarryFixture(t), crypto: &recordingCrypto{}}
	f.mod.Crypto = f.crypto
	f.mod.Auth = handlerAuth{indexAuth: f.auth, mod: f.mod}
	f.carrier = f.member(t)
	return f
}

// file adds a join request of the joiner for no powers that the carrier
// carries, filed at filedAt, and returns it.
func (f *joinAnswerFixture) file(t *testing.T, filedAt time.Time) *userapi.SignedJoinRequest {
	t.Helper()
	r := joinRequestAt(f.carrier, f.joiner, "", filedAt)
	f.add(t, r)
	return r
}

// propose adds the proposal that joinProposal builds for the request id as
// if it were asked, issued by the user, and returns it.
func (f *joinAnswerFixture) propose(t *testing.T, id *astral.ObjectID, asked *userapi.JoinRequest) *userapi.SignedContractProposal {
	t.Helper()
	return f.proposeBy(t, f.userID, id, asked)
}

// proposeBy is propose with issuer as the issuer of the membership.
func (f *joinAnswerFixture) proposeBy(t *testing.T, issuer *astral.Identity, id *astral.ObjectID, asked *userapi.JoinRequest) *userapi.SignedContractProposal {
	t.Helper()
	body, err := joinProposal(issuer, id, asked)
	if err != nil {
		t.Fatal(err)
	}
	p := &userapi.SignedContractProposal{ContractProposal: body, ProposedBySig: validSig()}
	f.add(t, p)
	return p
}

// sign adds the signature of signer on the contract of p.
func (f *joinAnswerFixture) sign(t *testing.T, p *userapi.SignedContractProposal, signer *astral.Identity) {
	t.Helper()
	f.add(t, &userapi.ContractSignature{ProposalID: mustID(t, p), Signer: signer, Sig: validSig()})
}

// join files a request at filedAt, proposes its membership and adds the
// joiner's signature on it, as user.carry_join does. It returns the ID of
// the request and the proposal.
func (f *joinAnswerFixture) join(t *testing.T, filedAt time.Time) (*astral.ObjectID, *userapi.SignedContractProposal) {
	t.Helper()
	r := f.file(t, filedAt)
	id := mustID(t, r)
	p := f.propose(t, id, r.JoinRequest)
	f.sign(t, p, f.joiner)
	return id, p
}

// requestStatus returns the status EachRequest gives the request id now, or ""
// when the set holds no request with that ID.
func (f *joinAnswerFixture) requestStatus(id *astral.ObjectID) userapi.RequestStatus {
	var got userapi.RequestStatus
	f.mod.swarmState.EachRequest(time.Now(), func(rid *astral.ObjectID, status userapi.RequestStatus, _ astral.Object) bool {
		if rid.IsEqual(id) {
			got = status
			return false
		}
		return true
	})
	return got
}

// approve routes user.answer_request approving the request id from the user,
// as the user, and returns what the op answered.
func (f *joinAnswerFixture) approve(t *testing.T, id *astral.ObjectID) []astral.Object {
	t.Helper()
	return f.approveAs(t, id, "user")
}

// approveAs is approve with the as argument; "" leaves it out.
func (f *joinAnswerFixture) approveAs(t *testing.T, id *astral.ObjectID, as string) []astral.Object {
	t.Helper()
	q := query.New(f.userID, f.nodeID, userapi.OpAnswerRequest+"?id="+id.String()+"&answer=approve&as="+as, nil)
	objs, err := routeOp(t, f.mod.OpAnswerRequest, q, "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireUserSignature fails unless obj is a signature of the user on p.
func (f *joinAnswerFixture) requireUserSignature(t *testing.T, obj astral.Object, p *userapi.SignedContractProposal) {
	t.Helper()
	s, ok := obj.(*userapi.ContractSignature)
	if !ok || !s.Signer.IsEqual(f.userID) || !s.ProposalID.IsEqual(mustID(t, p)) {
		t.Fatalf("answered %v; want the user's signature on the proposal %v", obj, mustID(t, p))
	}
}

// TestApproveJoinChecks: the user's approval of a join request that fails a
// check is refused and signs and writes nothing; an approval the set holds is
// answered again and signs nothing.
func TestApproveJoinChecks(t *testing.T) {
	now := time.Now()
	// other files a request and proposes its membership as asked, and the
	// joiner signs that proposal.
	other := func(t *testing.T, f *joinAnswerFixture, ask func(*userapi.JoinRequest)) *astral.ObjectID {
		r := f.file(t, now)
		id := mustID(t, r)
		asked := *r.JoinRequest
		ask(&asked)
		f.sign(t, f.propose(t, id, &asked), f.joiner)
		return id
	}
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID
		want  error
	}{
		{"a request the set lacks", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			return mustID(t, joinRequestAt(f.carrier, f.joiner, "", now))
		}, swarmstate.ErrNoRequest},
		{"an expired request", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			id, _ := f.join(t, expiredAt())
			return id
		}, usermod.ErrRequestExpired},
		{"a request filed in the future", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			id, _ := f.join(t, now.Add(userapi.RequestTimeout/2))
			return id
		}, usermod.ErrRequestFromFuture},
		{"an expelled joiner", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			id, _ := f.join(t, now)
			f.add(t, sampleSignedValid(f.userID, f.joiner))
			return id
		}, userapi.ErrExpelled},
		{"an expelled carrier", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			id, _ := f.join(t, now)
			f.add(t, sampleSignedValid(f.userID, f.carrier))
			return id
		}, userapi.ErrExpelled},
		{"a proposal of other powers", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			return other(t, f, func(r *userapi.JoinRequest) { r.Powers = "manage_user_data" })
		}, usermod.ErrNoJoinProposal},
		{"a proposal of another member", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			return other(t, f, func(r *userapi.JoinRequest) { r.Carrier = f.member(t) })
		}, usermod.ErrNoJoinProposal},
		{"no signature of the joiner", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			r := f.file(t, now)
			f.propose(t, mustID(t, r), r.JoinRequest)
			return mustID(t, r)
		}, usermod.ErrJoinerNotSigned},
		{"a signature of the user in the set", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			id, p := f.join(t, now)
			f.sign(t, p, f.userID)
			return id
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newJoinAnswerFixture(t)
			id := c.setup(t, f)
			before := SwarmIDsForTest(f.mod.swarmState)

			objs, err := f.mod.AnswerAs(f.mod.ctx, f.userID, id, true)

			if !errors.Is(err, c.want) {
				t.Fatalf("AnswerAs = %v; want %v", err, c.want)
			}
			if c.want == nil && (len(objs) != 1 || !f.mod.swarmState.Has(mustID(t, objs[0]))) {
				t.Fatalf("answered %v; want the signature the set holds", objs)
			}
			if len(f.crypto.calls) != 0 {
				t.Fatalf("signed %d times; want none", len(f.crypto.calls))
			}
			f.requireUnchanged(t, before)
		})
	}
}

// TestApproveJoinOnlyByTheUser: an approval of a join signed by this node or
// by any other identity but the user answers "no power" and signs nothing, and
// so does the user's call as the node, which is the default.
func TestApproveJoinOnlyByTheUser(t *testing.T) {
	f := newJoinAnswerFixture(t)
	id, _ := f.join(t, time.Now())
	before := SwarmIDsForTest(f.mod.swarmState)

	for _, actor := range []*astral.Identity{f.nodeID, f.carrier, astral.GenerateIdentity()} {
		if _, err := f.mod.AnswerAs(f.mod.ctx, actor, id, true); !errors.Is(err, usermod.ErrNoPower) {
			t.Fatalf("AnswerAs as %v = %v; want %v", actor, err, usermod.ErrNoPower)
		}
	}
	for _, as := range []string{"", "node"} {
		requireRefusal(t, f.approveAs(t, id, as), usermod.ErrNoPower.Error())
	}
	if len(f.crypto.calls) != 0 {
		t.Fatalf("signed %d times; want none", len(f.crypto.calls))
	}
	f.requireUnchanged(t, before)
}

// TestApproveJoinByManagerNode: this node, holding the manage_swarm power,
// approves a join with its own key when the proposal names it the issuer, and
// finds none when only the user's proposal is in the set. The user finds only
// the user's proposal.
func TestApproveJoinByManagerNode(t *testing.T) {
	f := newJoinAnswerFixture(t)
	f.auth.managers = []*astral.Identity{f.nodeID}
	r := f.file(t, time.Now())
	id := mustID(t, r)
	f.sign(t, f.propose(t, id, r.JoinRequest), f.joiner)

	if _, err := f.mod.AnswerAs(f.mod.ctx, f.nodeID, id, true); !errors.Is(err, usermod.ErrNoJoinProposal) {
		t.Fatalf("AnswerAs as the node = %v; want %v", err, usermod.ErrNoJoinProposal)
	}

	p := f.proposeBy(t, f.nodeID, id, r.JoinRequest)
	f.sign(t, p, f.joiner)
	objs, err := f.mod.AnswerAs(f.mod.ctx, f.nodeID, id, true)
	if err != nil || len(objs) != 1 {
		t.Fatalf("AnswerAs as the node = %v, %v; want one signature", objs, err)
	}
	if s, ok := objs[0].(*userapi.ContractSignature); !ok || !s.Signer.IsEqual(f.nodeID) || !s.ProposalID.IsEqual(mustID(t, p)) {
		t.Fatalf("answered %v; want the node's signature on its proposal", objs[0])
	}
	call := f.crypto.calls[len(f.crypto.calls)-1]
	if !secp256k1.Identity(call.key).IsEqual(f.nodeID) {
		t.Fatalf("signed as %v; want the node key", secp256k1.Identity(call.key))
	}
}

// TestApproveSignsExactlyOneObject: the user's approval of a join signs the
// contract of the proposal once, with the user key, and adds that signature
// alone, with no Approval.
func TestApproveSignsExactlyOneObject(t *testing.T) {
	f := newJoinAnswerFixture(t)
	id, p := f.join(t, time.Now())
	before := SwarmIDsForTest(f.mod.swarmState)

	objs := f.approve(t, id)

	if len(objs) != 1 {
		t.Fatalf("answered %v; want the user's signature", objs)
	}
	f.requireUserSignature(t, objs[0], p)
	if n := len(f.crypto.calls); n != 1 {
		t.Fatalf("signed %d times; want once", n)
	}
	call := f.crypto.calls[0]
	if !secp256k1.Identity(call.key).IsEqual(f.userID) || !mustID(t, call.obj).IsEqual(mustID(t, p.Contract)) {
		t.Fatalf("signed a %v as %v; want the contract of the proposal as the user", call.obj.ObjectType(), secp256k1.Identity(call.key))
	}
	f.requireUnchanged(t, append(before, mustID(t, objs[0])))
}

// pausingCrypto pauses for its pause before each signature and gives each
// call a signature of its own that its Verify accepts, as a randomized ASN.1
// signature is. It counts its signatures in signed.
type pausingCrypto struct {
	markerCrypto
	pause  time.Duration
	signed atomic.Uint64
}

func (c *pausingCrypto) Sign(*astral.Context, *crypto.PublicKey, crypto.SignableTextObject) (*crypto.Signature, error) {
	time.Sleep(c.pause)
	n := c.signed.Add(1)
	return &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16(fmt.Sprintf("%v-%v", validSigData, n))}, nil
}

func (c *pausingCrypto) Verify(_ *crypto.PublicKey, sig *crypto.Signature, _ crypto.SignableTextObject) error {
	if sig == nil || !strings.HasPrefix(string(sig.Data), validSigData) {
		return errors.New("invalid signature")
	}
	return nil
}

// TestConcurrentApprovalsSignOnce: two approvals of one join that run at once
// while the user key takes 20 ms to sign store one signature of the user, and
// both answer it.
//
// why: each approval looked up the user's signature before the other added
// it, so both signed, and a second signature can assemble a second
// membership.
func TestConcurrentApprovalsSignOnce(t *testing.T) {
	f := newJoinAnswerFixture(t)
	id, p := f.join(t, time.Now())
	c := &pausingCrypto{pause: 20 * time.Millisecond}
	f.mod.Crypto = c

	answers := make([][]astral.Object, 2)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = f.approve(t, id)
		}()
	}
	wg.Wait()

	var stored []*userapi.ContractSignature
	f.mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if s, ok := obj.(*userapi.ContractSignature); ok && s.Signer.IsEqual(f.userID) {
			stored = append(stored, s)
		}
		return true
	})
	if len(stored) != 1 || c.signed.Load() != 1 {
		t.Fatalf("the set holds %d signatures of the user after %d signings; want one of one", len(stored), c.signed.Load())
	}
	for _, objs := range answers {
		if len(objs) != 1 {
			t.Fatalf("answered %v; want the user's signature", objs)
		}
		f.requireUserSignature(t, objs[0], p)
		requireEntry(t, objs[0], mustID(t, stored[0]))
	}
}

// TestCrashAfterSignBeforeAddWritesNothing: a signature the user gave that no
// add followed leaves the set and the request as they were, and the next
// approval signs again and adds its signature.
//
// why AnswerAs alone: it signs and returns the signature, and the op adds it,
// so a crash between the two loses the signature.
func TestCrashAfterSignBeforeAddWritesNothing(t *testing.T) {
	f := newJoinAnswerFixture(t)
	id, p := f.join(t, time.Now())
	before := SwarmIDsForTest(f.mod.swarmState)

	lost, err := f.mod.AnswerAs(f.mod.ctx, f.userID, id, true)
	if err != nil || len(lost) != 1 {
		t.Fatalf("AnswerAs = %v, %v; want one signature", lost, err)
	}
	f.requireUnchanged(t, before)
	if status := f.requestStatus(id); status != userapi.RequestOpen {
		t.Fatalf("the request is %q; want %v", status, userapi.RequestOpen)
	}

	objs := f.approve(t, id)

	if len(objs) != 1 || len(f.crypto.calls) != 2 {
		t.Fatalf("answered %v after %d signatures; want a second signature", objs, len(f.crypto.calls))
	}
	f.requireUserSignature(t, objs[0], p)
	f.requireUnchanged(t, append(before, mustID(t, objs[0])))
}

// TestAssemblerFinishesOnAnyNode: once the user's signature is added and the
// node stops before it assembles, any node that holds the same entries
// assembles the same membership of the joiner for the request, and the set
// admits it and fulfills the request.
func TestAssemblerFinishesOnAnyNode(t *testing.T) {
	f := newJoinAnswerFixture(t)
	id, _ := f.join(t, time.Now())
	f.approve(t, id)

	var synced []astral.Object
	f.mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		synced = append(synced, obj)
		return true
	})
	other := readModule(t, newMemFiles(), synced...)

	ctx := astral.NewContext(nil)
	theirs, err := assembler{}.React(ctx, swarmView{other.swarmState, f.mod.Identity})
	if err != nil || len(theirs) != 1 {
		t.Fatalf("another node assembled %v, %v; want one membership", theirs, err)
	}
	m, ok := theirs[0].(*auth.SignedContract)
	switch {
	case !ok:
		t.Fatalf("assembled a %v; want a contract", theirs[0].ObjectType())
	case !m.Issuer.IsEqual(f.userID) || !m.Subject.IsEqual(f.joiner):
		t.Fatalf("assembled %v -> %v; want %v -> %v", m.Issuer, m.Subject, f.userID, f.joiner)
	case !userapi.IsMembership(m.Contract) || len(m.Clauses) != 1 || !m.RequestID.IsEqual(id):
		t.Fatalf("assembled %v for %v; want the member permit alone for %v", m.Clauses, m.RequestID, id)
	}
	mine, err := assembler{}.React(ctx, swarmView{f.mod.swarmState, f.mod.Identity})
	if err != nil || len(mine) != 1 || !mustID(t, mine[0]).IsEqual(mustID(t, m)) {
		t.Fatalf("this node assembled %v, %v; want the same membership", mine, err)
	}

	f.add(t, m)
	if status := f.requestStatus(id); status != userapi.RequestFulfilled {
		t.Fatalf("the request is %q; want %v", status, userapi.RequestFulfilled)
	}
}

// TestApproveJoinOfMemberRefused: the user's approval of a join request whose
// joiner holds a membership in force answers "node is already a swarm member",
// signs and writes nothing, so the joiner gains no power.
//
// why: a member that wrote its own request, proposal and signature into the
// set was promoted by an approval that looked like a routine join.
func TestApproveJoinOfMemberRefused(t *testing.T) {
	for _, powers := range []string{"manage_user_data", "manage_swarm"} {
		t.Run(powers, func(t *testing.T) {
			f := newJoinAnswerFixture(t)
			joiner := f.member(t)
			r := joinRequestAt(f.carrier, joiner, powers, time.Now())
			id := f.add(t, r)
			f.sign(t, f.propose(t, id, r.JoinRequest), joiner)
			before := SwarmIDsForTest(f.mod.swarmState)

			requireRefusal(t, f.approve(t, id), usermod.ErrNodeAlreadyMember.Error())

			if len(f.crypto.calls) != 0 {
				t.Fatalf("signed %d times; want none", len(f.crypto.calls))
			}
			f.requireUnchanged(t, before)
		})
	}
}

// TestSelfCarriedJoinRequestNeverEntersTheSet: a member's join request that
// names the member as both carrier and joiner, the scenario of the report, is
// rejected by admission, so no node holds it and nobody can approve it.
func TestSelfCarriedJoinRequestNeverEntersTheSet(t *testing.T) {
	f := newJoinAnswerFixture(t)
	joiner := f.member(t)
	before := SwarmIDsForTest(f.mod.swarmState)

	_, err := f.mod.swarmState.Add(f.mod.ctx, joinRequestAt(joiner, joiner, "manage_swarm", time.Now()))

	if !errors.Is(err, swarmstate.ErrRejected) {
		t.Fatalf("Add = %v; want %v", err, swarmstate.ErrRejected)
	}
	f.requireUnchanged(t, before)
}

// TestJoinRequestWithInvalidPowersNeverEntersTheSet: admission rejects a join
// request whose Powers name no power, name one twice or are not in canonical
// order, since no approval can answer it.
func TestJoinRequestWithInvalidPowersNeverEntersTheSet(t *testing.T) {
	for _, powers := range []string{"trusted", "manage_swarm,manage_swarm", "manage_user_data,manage_swarm", ","} {
		f := newJoinAnswerFixture(t)
		before := SwarmIDsForTest(f.mod.swarmState)

		if _, err := f.mod.swarmState.Add(f.mod.ctx, joinRequestAt(f.carrier, f.joiner, powers, time.Now())); !errors.Is(err, swarmstate.ErrRejected) {
			t.Fatalf("%q: Add = %v; want %v", powers, err, swarmstate.ErrRejected)
		}
		f.requireUnchanged(t, before)
	}
}

// TestApproveJoinAfterMembershipExpired: the user's approval of a join request
// whose joiner's only membership has expired signs the membership it asks
// for.
func TestApproveJoinAfterMembershipExpired(t *testing.T) {
	f := newJoinAnswerFixture(t)
	expired := nodeContract(f.userID, f.joiner)
	expired.ExpiresAt = astral.Time(time.Now().Add(-time.Minute))
	f.add(t, expired)
	id, p := f.join(t, time.Now())

	objs := f.approve(t, id)

	if len(objs) != 1 {
		t.Fatalf("answered %v; want the user's signature", objs)
	}
	f.requireUserSignature(t, objs[0], p)
}
