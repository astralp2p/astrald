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
	"github.com/astralp2p/astral-go/api/user"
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

func (a handlerAuth) Authorize(_ *astral.Context, action auth.ActionObject) bool {
	return handlersAllow(a.mod, action)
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

// file adds a join request of the joiner that the carrier carries, filed at
// filedAt, and returns it.
func (f *joinAnswerFixture) file(t *testing.T, filedAt time.Time) *user.SignedJoinRequest {
	t.Helper()
	r := joinRequestAt(f.carrier, f.joiner, filedAt)
	f.add(t, r)
	return r
}

// propose adds the proposal of the Membership that joinProposals builds for
// the request id as if it were asked, and returns it.
func (f *joinAnswerFixture) propose(t *testing.T, id *astral.ObjectID, asked *user.JoinRequest) *user.SignedContractProposal {
	t.Helper()
	p := &user.SignedContractProposal{ContractProposal: membershipBody(t, f.userID, id, asked), ProposedBySig: validSig()}
	f.add(t, p)
	return p
}

// filePowers adds a join request of the joiner that the carrier carries, filed
// now, that asks for powers, and returns it.
func (f *joinAnswerFixture) filePowers(t *testing.T, powers ...string) *user.SignedJoinRequest {
	t.Helper()
	r := joinRequestAt(f.carrier, f.joiner, time.Now())
	r.Powers = nil
	for _, p := range powers {
		r.Powers = append(r.Powers, astral.String8(p))
	}
	f.add(t, r)
	return r
}

// proposeAll adds the proposals that joinProposals builds for the request id
// as if it were asked, Membership first, and returns them.
func (f *joinAnswerFixture) proposeAll(t *testing.T, id *astral.ObjectID, asked *user.JoinRequest) (out []*user.SignedContractProposal) {
	t.Helper()
	bodies, err := joinProposals(f.userID, id, asked)
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range bodies {
		p := &user.SignedContractProposal{ContractProposal: body, ProposedBySig: validSig()}
		f.add(t, p)
		out = append(out, p)
	}
	return out
}

// sign adds the signature of signer on the contract of p.
func (f *joinAnswerFixture) sign(t *testing.T, p *user.SignedContractProposal, signer *astral.Identity) {
	t.Helper()
	f.add(t, &user.ContractSignature{ProposalID: mustID(t, p), Signer: signer, Sig: validSig()})
}

// join files a request at filedAt, proposes its membership and adds the
// joiner's signature on it, as user.carry_join does. It returns the ID of
// the request and the proposal.
func (f *joinAnswerFixture) join(t *testing.T, filedAt time.Time) (*astral.ObjectID, *user.SignedContractProposal) {
	t.Helper()
	r := f.file(t, filedAt)
	id := mustID(t, r)
	p := f.propose(t, id, r.JoinRequest)
	f.sign(t, p, f.joiner)
	return id, p
}

// requestStatus returns the status EachRequest gives the request id now, or ""
// when the set holds no request with that ID.
func (f *joinAnswerFixture) requestStatus(id *astral.ObjectID) user.RequestStatus {
	var got user.RequestStatus
	f.mod.swarmState.EachRequest(time.Now(), func(rid *astral.ObjectID, status user.RequestStatus, _ astral.Object) bool {
		if rid.IsEqual(id) {
			got = status
			return false
		}
		return true
	})
	return got
}

// approve routes user.answer_request approving the request id from the user
// and returns what the op answered.
func (f *joinAnswerFixture) approve(t *testing.T, id *astral.ObjectID) []astral.Object {
	t.Helper()
	q := query.New(f.userID, f.nodeID, user.OpAnswerRequest+"?id="+id.String()+"&answer=approve", nil)
	objs, err := routeOp(t, f.mod.OpAnswerRequest, q, "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireUserSignature fails unless obj is a signature of the user on p.
func (f *joinAnswerFixture) requireUserSignature(t *testing.T, obj astral.Object, p *user.SignedContractProposal) {
	t.Helper()
	s, ok := obj.(*user.ContractSignature)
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
	other := func(t *testing.T, f *joinAnswerFixture, ask func(*user.JoinRequest)) *astral.ObjectID {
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
			return mustID(t, joinRequestAt(f.carrier, f.joiner, now))
		}, swarmstate.ErrNoRequest},
		{"an expired request", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			id, _ := f.join(t, expiredAt())
			return id
		}, usermod.ErrRequestExpired},
		{"a request filed in the future", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			id, _ := f.join(t, now.Add(user.RequestTimeout/2))
			return id
		}, usermod.ErrRequestFromFuture},
		{"an expelled joiner", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			id, _ := f.join(t, now)
			f.add(t, sampleSignedValid(f.userID, f.joiner))
			return id
		}, user.ErrExpelled},
		{"an expelled carrier", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			id, _ := f.join(t, now)
			f.add(t, sampleSignedValid(f.userID, f.carrier))
			return id
		}, user.ErrExpelled},
		{"a proposal of another expiry", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			return other(t, f, func(r *user.JoinRequest) { r.FiledAt = astral.Time(now.Add(time.Minute)) })
		}, usermod.ErrNoJoinProposal},
		{"a proposal of another member", func(t *testing.T, f *joinAnswerFixture) *astral.ObjectID {
			return other(t, f, func(r *user.JoinRequest) { r.Carrier = f.member(t) })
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

// TestApproveJoinOnlyByTheUser: an approval of a join by this node or by any
// other caller but the user answers "no power" and signs nothing.
func TestApproveJoinOnlyByTheUser(t *testing.T) {
	f := newJoinAnswerFixture(t)
	id, _ := f.join(t, time.Now())
	before := SwarmIDsForTest(f.mod.swarmState)

	for _, actor := range []*astral.Identity{f.nodeID, f.carrier, astral.GenerateIdentity()} {
		if _, err := f.mod.AnswerAs(f.mod.ctx, actor, id, true); !errors.Is(err, usermod.ErrNoPower) {
			t.Fatalf("AnswerAs as %v = %v; want %v", actor, err, usermod.ErrNoPower)
		}
	}
	if len(f.crypto.calls) != 0 {
		t.Fatalf("signed %d times; want none", len(f.crypto.calls))
	}
	f.requireUnchanged(t, before)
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

// TestApproveJoinWithPowersSignsEveryContract: the user's approval of a join
// request for powers signs the contract of each proposal once with the user
// key, the Membership first, and adds those signatures alone.
func TestApproveJoinWithPowersSignsEveryContract(t *testing.T) {
	f := newJoinAnswerFixture(t)
	r := f.filePowers(t, "manage_swarm", "manage_user_data")
	id := mustID(t, r)
	proposals := f.proposeAll(t, id, r.JoinRequest)
	for _, p := range proposals {
		f.sign(t, p, f.joiner)
	}
	before := SwarmIDsForTest(f.mod.swarmState)

	objs := f.approve(t, id)

	if len(objs) != 1 || len(f.crypto.calls) != 3 {
		t.Fatalf("answered %v after %d signatures; want the first signature, from three", objs, len(f.crypto.calls))
	}
	f.requireUserSignature(t, objs[0], proposals[0])
	for i, p := range proposals {
		call := f.crypto.calls[i]
		if !secp256k1.Identity(call.key).IsEqual(f.userID) || !mustID(t, call.obj).IsEqual(mustID(t, p.Contract)) {
			t.Fatalf("signature %d is a %v as %v; want the contract of proposal %d as the user", i, call.obj.ObjectType(), secp256k1.Identity(call.key), i)
		}
		if got := signatureOf(f.mod.swarmState, mustID(t, p), f.userID); got == nil {
			t.Fatalf("the set lacks the signature of the user on proposal %d", i)
		}
	}
	if got := len(SwarmIDsForTest(f.mod.swarmState)) - len(before); got != 3 {
		t.Fatalf("the set grew by %d entries; want the three signatures", got)
	}
}

// TestApproveJoinWithPowersNeedsEveryProposalSigned: the approval of a request
// for powers is refused, and signs nothing, while the set lacks a proposal of
// a power or the joiner's signature on one.
func TestApproveJoinWithPowersNeedsEveryProposalSigned(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, f *joinAnswerFixture, id *astral.ObjectID, r *user.JoinRequest)
		want  error
	}{
		{"a proposal of a power the set lacks", func(t *testing.T, f *joinAnswerFixture, id *astral.ObjectID, r *user.JoinRequest) {
			f.sign(t, f.propose(t, id, r), f.joiner)
		}, usermod.ErrNoJoinProposal},
		{"no signature of the joiner on a power", func(t *testing.T, f *joinAnswerFixture, id *astral.ObjectID, r *user.JoinRequest) {
			ps := f.proposeAll(t, id, r)
			f.sign(t, ps[0], f.joiner)
		}, usermod.ErrJoinerNotSigned},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newJoinAnswerFixture(t)
			r := f.filePowers(t, "manage_user_data")
			id := mustID(t, r)
			c.setup(t, f, id, r.JoinRequest)
			before := SwarmIDsForTest(f.mod.swarmState)

			_, err := f.mod.AnswerAs(f.mod.ctx, f.userID, id, true)

			if !errors.Is(err, c.want) || !usermod.IsNotYetAnswerable(err) {
				t.Fatalf("AnswerAs = %v; want %v, which an approver retries", err, c.want)
			}
			if len(f.crypto.calls) != 0 {
				t.Fatalf("signed %d times; want none", len(f.crypto.calls))
			}
			f.requireUnchanged(t, before)
		})
	}
}

// TestApproveJoinWithPowersCompletesASignedMembership: once the user signed
// the Membership and it is in force, an approval signs the management
// contracts still unsigned and answers the signature the set holds for the
// Membership, so a press that failed on a later contract can be repeated.
func TestApproveJoinWithPowersCompletesASignedMembership(t *testing.T) {
	f := newJoinAnswerFixture(t)
	r := f.filePowers(t, "manage_swarm", "manage_user_data")
	id := mustID(t, r)
	proposals := f.proposeAll(t, id, r.JoinRequest)
	for _, p := range proposals {
		f.sign(t, p, f.joiner)
	}
	f.sign(t, proposals[0], f.userID)
	f.add(t, nodeContract(f.userID, f.joiner))

	objs, err := f.mod.AnswerAs(f.mod.ctx, f.userID, id, true)

	if err != nil || len(objs) != 3 {
		t.Fatalf("AnswerAs = %v, %v; want three signatures", objs, err)
	}
	if got := signatureOf(f.mod.swarmState, mustID(t, proposals[0]), f.userID); !mustID(t, got).IsEqual(mustID(t, objs[0])) {
		t.Fatal("the first answer is not the signature of the user on the Membership that the set holds")
	}
	if n := len(f.crypto.calls); n != 2 {
		t.Fatalf("signed %d times; want the two management contracts", n)
	}
}

// TestApproveJoinWithPowersOfMemberRefused: a request for powers of a joiner
// that holds a Membership in force is refused, so a join gives a member no
// power it did not hold.
func TestApproveJoinWithPowersOfMemberRefused(t *testing.T) {
	f := newJoinAnswerFixture(t)
	joiner := f.member(t)
	r := joinRequestAt(f.carrier, joiner, time.Now())
	r.Powers = []astral.String8{"manage_swarm"}
	id := f.add(t, r)
	for _, p := range f.proposeAll(t, id, r.JoinRequest) {
		f.sign(t, p, joiner)
	}
	before := SwarmIDsForTest(f.mod.swarmState)

	requireRefusal(t, f.approve(t, id), usermod.ErrNodeAlreadyMember.Error())

	if len(f.crypto.calls) != 0 {
		t.Fatalf("signed %d times; want none", len(f.crypto.calls))
	}
	f.requireUnchanged(t, before)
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

	var stored []*user.ContractSignature
	f.mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if s, ok := obj.(*user.ContractSignature); ok && s.Signer.IsEqual(f.userID) {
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
	if status := f.requestStatus(id); status != user.RequestOpen {
		t.Fatalf("the request is %q; want %v", status, user.RequestOpen)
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
	case !user.IsMembership(m.Contract) || !m.RequestID.IsEqual(id):
		t.Fatalf("assembled %v for %v; want the member permit alone for %v", m.Permits, m.RequestID, id)
	}
	mine, err := assembler{}.React(ctx, swarmView{f.mod.swarmState, f.mod.Identity})
	if err != nil || len(mine) != 1 || !mustID(t, mine[0]).IsEqual(mustID(t, m)) {
		t.Fatalf("this node assembled %v, %v; want the same membership", mine, err)
	}

	f.add(t, m)
	if status := f.requestStatus(id); status != user.RequestFulfilled {
		t.Fatalf("the request is %q; want %v", status, user.RequestFulfilled)
	}
}

// TestApproveJoinOfMemberRefused: the user's approval of a join request whose
// joiner holds a Membership in force answers "node is already a swarm
// member", and signs and writes nothing, so the joiner keeps its one
// Membership.
//
// why: one Membership in force per node; a member that wrote its own request,
// proposal and signature into the set would only grow the set.
func TestApproveJoinOfMemberRefused(t *testing.T) {
	f := newJoinAnswerFixture(t)
	joiner := f.member(t)
	r := joinRequestAt(f.carrier, joiner, time.Now())
	id := f.add(t, r)
	f.sign(t, f.propose(t, id, r.JoinRequest), joiner)
	before := SwarmIDsForTest(f.mod.swarmState)

	requireRefusal(t, f.approve(t, id), usermod.ErrNodeAlreadyMember.Error())

	if len(f.crypto.calls) != 0 {
		t.Fatalf("signed %d times; want none", len(f.crypto.calls))
	}
	f.requireUnchanged(t, before)
}

// TestSelfCarriedJoinRequestNeverEntersTheSet: a member's join request that
// names the member as both carrier and joiner, the scenario of the report, is
// rejected by admission, so no node holds it and nobody can approve it.
func TestSelfCarriedJoinRequestNeverEntersTheSet(t *testing.T) {
	f := newJoinAnswerFixture(t)
	joiner := f.member(t)
	before := SwarmIDsForTest(f.mod.swarmState)

	_, err := f.mod.swarmState.Add(f.mod.ctx, joinRequestAt(joiner, joiner, time.Now()))

	if !errors.Is(err, swarmstate.ErrRejected) {
		t.Fatalf("Add = %v; want %v", err, swarmstate.ErrRejected)
	}
	f.requireUnchanged(t, before)
}

// TestJoinRequestWithInvalidPowersNeverEntersTheSet: admission rejects a join
// request whose Powers name a word that is no power, or a power twice, since
// no approval can answer it.
func TestJoinRequestWithInvalidPowersNeverEntersTheSet(t *testing.T) {
	for _, powers := range [][]astral.String8{{"trusted"}, {"member"}, {"manage_swarm", "manage_swarm"}, {""}} {
		f := newJoinAnswerFixture(t)
		before := SwarmIDsForTest(f.mod.swarmState)
		r := joinRequestAt(f.carrier, f.joiner, time.Now())
		r.Powers = powers

		if _, err := f.mod.swarmState.Add(f.mod.ctx, r); !errors.Is(err, swarmstate.ErrRejected) {
			t.Fatalf("%v: Add = %v; want %v", powers, err, swarmstate.ErrRejected)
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
