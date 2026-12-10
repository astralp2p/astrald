package user

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// nodeKeyCrypto signs with key, the node key, and holds no other key.
type nodeKeyCrypto struct {
	cryptomod.Module
	key *crypto.PrivateKey
}

func (c nodeKeyCrypto) Sign(_ *astral.Context, key *crypto.PublicKey, obj crypto.SignableTextObject) (*crypto.Signature, error) {
	if !bytes.Equal(key.Key, secp256k1.PublicKey(c.key).Key) {
		return nil, errors.New("key not held")
	}
	return secp256k1mod.SignASN1(c.key, obj.SignableHash())
}

// answerFixture is a module whose node signs with key, whose auth answers
// every action with one verdict, and whose SwarmState admits every entry.
type answerFixture struct {
	mod    *Module
	auth   *recordingAuth
	key    *crypto.PrivateKey
	nodeID *astral.Identity
}

func newAnswerFixture(t *testing.T, verdict bool, entries ...astral.Object) *answerFixture {
	t.Helper()
	key := secp256k1.New()
	f := &answerFixture{
		mod:    readModule(t, newMemFiles(), entries...),
		auth:   &recordingAuth{verdict: verdict},
		key:    key,
		nodeID: secp256k1.Identity(secp256k1.PublicKey(key)),
	}
	f.mod.Auth = f.auth
	f.mod.Crypto = nodeKeyCrypto{key: key}
	f.mod.node = &identityNode{id: f.nodeID}
	return f
}

// answer routes user.answer_request for the request id with the word answer
// from caller with origin, and returns what the op answered.
func (f *answerFixture) answer(t *testing.T, caller *astral.Identity, id *astral.ObjectID, answer, origin string) []astral.Object {
	t.Helper()
	q := query.New(caller, f.nodeID, user.OpAnswerRequest+"?id="+id.String()+"&answer="+answer, nil)
	objs, err := routeOp(t, f.mod.OpAnswerRequest, q, origin, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireUnchanged fails unless the set holds the entries ids, in order.
func (f *answerFixture) requireUnchanged(t *testing.T, ids []*astral.ObjectID) {
	t.Helper()
	if got := SwarmIDsForTest(f.mod.swarmState); !slices.EqualFunc(got, ids, (*astral.ObjectID).IsEqual) {
		t.Fatalf("the set holds %v; want %v, nothing written", got, ids)
	}
}

// answerRequests returns a stored signed request of each kind, open for an
// hour.
func answerRequests() []astral.Object {
	return answerRequestsFiledAt(astral.Now())
}

// answerRequestsFiledAt returns a stored signed request of each kind, filed
// at filedAt and open for an hour from then.
func answerRequestsFiledAt(filedAt astral.Time) []astral.Object {
	filer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	contract := user.NewContractRequest(filer, subject, nil)
	contract.FiledAt, contract.Timeout = filedAt, user.RequestDeadline(filedAt)
	expel := user.NewExpelRequest(filer, subject)
	expel.FiledAt, expel.Timeout = filedAt, user.RequestDeadline(filedAt)
	return []astral.Object{
		&user.SignedContractRequest{ContractRequest: contract, FiledBySig: validSig()},
		&user.SignedExpelRequest{ExpelRequest: expel, FiledBySig: validSig()},
		&user.SignedJoinRequest{JoinRequest: &user.JoinRequest{
			Joiner: subject, Carrier: filer, Tier: user.TierMember, FiledAt: filedAt, Timeout: user.RequestDeadline(filedAt),
		}, CarrierSig: validSig()},
		&user.SignedApphostRegisterIdentityRequest{ApphostRegisterIdentityRequest: &user.ApphostRegisterIdentityRequest{
			FiledBy: filer, Name: "app", FiledAt: filedAt, Timeout: user.RequestDeadline(filedAt),
		}, FiledBySig: validSig()},
	}
}

// expiredExpelRequest returns an expel request whose Timeout passed an hour
// ago.
func expiredExpelRequest() *user.SignedExpelRequest {
	body := user.NewExpelRequest(astral.GenerateIdentity(), astral.GenerateIdentity())
	body.FiledAt = astral.Time(time.Now().Add(-2 * user.RequestTimeout))
	body.Timeout = user.RequestDeadline(body.FiledAt)
	return &user.SignedExpelRequest{ExpelRequest: body, FiledBySig: validSig()}
}

// stubKind approves a request with an Approval this node signs, under
// ApproveExpelAction, and counts its calls in calls.
func stubKind(calls *int) answerKind {
	return answerKind{
		action: func(actor *astral.Identity, id *astral.ObjectID) auth.ActionObject {
			return &user.ApproveExpelAction{Action: auth.NewAction(actor), RequestID: id}
		},
		approve: func(mod *Module, ctx *astral.Context, id *astral.ObjectID, _ astral.Object) ([]astral.Object, error) {
			*calls++
			a := user.NewApproval(mod.node.Identity(), id)
			sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(a.Issuer), a)
			if err != nil {
				return nil, err
			}
			return []astral.Object{&user.SignedApproval{Approval: a, IssuerSig: sig}}, nil
		},
	}
}

// withAnswerKinds replaces the dispatch table with kinds until the test ends.
func withAnswerKinds(t *testing.T, kinds map[string]answerKind) {
	t.Helper()
	saved := answerKinds
	answerKinds = kinds
	t.Cleanup(func() { answerKinds = saved })
}

// requireAsked fails unless a asked auth once, for an action of the type
// want with actor as the actor.
func requireAsked(t *testing.T, a *recordingAuth, actor *astral.Identity, want string) {
	t.Helper()
	actions := a.recorded()
	if len(actions) != 1 || actions[0].ObjectType() != want || !actions[0].Actor().IsEqual(actor) {
		t.Fatalf("asked auth for %v; want one %v of %v", actions, want, actor)
	}
}

// TestDeclineAsksTheKindAction: a decline of a request of any kind asks auth
// once for the answer action of its kind, with the caller as actor. A caller
// that auth refuses gets "no power" and the set stays as it was; a caller that
// auth allows, such as the user, gets a Decline of the request that the node
// key signs, and the set holds it.
func TestDeclineAsksTheKindAction(t *testing.T) {
	for _, req := range answerRequests() {
		t.Run(req.ObjectType(), func(t *testing.T) {
			kind, ok := answerKinds[req.ObjectType()]
			if !ok {
				t.Fatalf("no answer kind for %v", req.ObjectType())
			}
			id, caller := mustID(t, req), astral.GenerateIdentity()
			want := kind.action(caller, id).ObjectType()

			refused := newAnswerFixture(t, false, req)
			before := SwarmIDsForTest(refused.mod.swarmState)
			requireRefusal(t, refused.answer(t, caller, id, "decline", ""), usermod.ErrNoPower.Error())
			refused.requireUnchanged(t, before)
			requireAsked(t, refused.auth, caller, want)

			f := newAnswerFixture(t, true, req)
			objs := f.answer(t, caller, id, "decline", "")
			requireAsked(t, f.auth, caller, want)
			if len(objs) != 1 {
				t.Fatalf("answered %v; want one decline", objs)
			}
			d, ok := objs[0].(*user.SignedDecline)
			if !ok || d.IsNil() {
				t.Fatalf("answered %v; want a %v", objs[0], user.SignedDecline{}.ObjectType())
			}
			if !d.Issuer.IsEqual(f.nodeID) || !d.RequestID.IsEqual(id) {
				t.Fatalf("declined %v as %v; want %v as the node %v", d.RequestID, d.Issuer, id, f.nodeID)
			}
			if err := secp256k1mod.VerifyASN1(secp256k1.PublicKey(f.key), d.SignableHash(), d.IssuerSig); err != nil {
				t.Fatalf("the node key did not sign the decline: %v", err)
			}
			if _, stored := f.mod.swarmState.Get(mustID(t, d)); !stored {
				t.Fatal("the set does not hold the decline")
			}
		})
	}
}

// TestRefusedDeclineLeavesTheAutoAnswer: a decline by a caller with no power
// over a contract request of a Privileged filer writes no Decline of this
// node, so the AnswerContract reactor of a Privileged node that holds the
// permit still writes its batch.
//
// why: this node's Decline ends its auto-answer rules, so a decline that
// asked no action let any local caller veto them.
func TestRefusedDeclineLeavesTheAutoAnswer(t *testing.T) {
	f := newWalkFixture(t, user.TierPrivilegedMember)
	req := f.file(t, user.TierPrivilegedMember, adminNetworkType)

	objs := f.answer(t, astral.GenerateIdentity(), mustID(t, req), "decline", "")

	requireRefusal(t, objs, usermod.ErrNoPower.Error())
	requireBatch(t, react(t, f.mod), req, f.key)
}

// TestApproveRefusesFutureRequestOfEveryKind: an approval of a request of any
// kind filed later than now answers "request filed in the future", before
// auth is asked, and writes nothing.
func TestApproveRefusesFutureRequestOfEveryKind(t *testing.T) {
	calls := 0
	requests := answerRequestsFiledAt(astral.Time(time.Now().Add(user.RequestTimeout / 2)))
	kinds := map[string]answerKind{}
	for _, req := range requests {
		kinds[req.ObjectType()] = stubKind(&calls)
	}
	withAnswerKinds(t, kinds)

	for _, req := range requests {
		t.Run(req.ObjectType(), func(t *testing.T) {
			f := newAnswerFixture(t, true, req)
			before := SwarmIDsForTest(f.mod.swarmState)

			objs := f.answer(t, astral.GenerateIdentity(), mustID(t, req), "approve", "")

			requireRefusal(t, objs, usermod.ErrRequestFromFuture.Error())
			f.requireUnchanged(t, before)
			if actions := f.auth.recorded(); len(actions) != 0 {
				t.Fatalf("asked auth for %v; want no action", actions)
			}
		})
	}
	if calls != 0 {
		t.Fatalf("approved a request from the future %d times", calls)
	}
}

// loadLater adds entries to the set of mod and then closes ready, as Run
// does, once quiet has passed. The test ends after it.
func loadLater(t *testing.T, mod *Module, entries ...astral.Object) {
	mod.ready = make(chan struct{})
	loaded := make(chan struct{})
	t.Cleanup(func() { <-loaded })
	go func() {
		defer close(loaded)
		time.Sleep(quiet)
		for _, e := range entries {
			if _, err := mod.swarmState.Add(nil, e); err != nil {
				t.Errorf("add %v: %v", e.ObjectType(), err)
			}
		}
		close(mod.ready)
	}()
}

// TestAnswerRequestAndSwarmRequestsWaitForReady: both ops called before Run
// closes ready wait for it, so a request that Run loads is answered and
// listed, not refused as unknown or left out of a bare eos.
func TestAnswerRequestAndSwarmRequestsWaitForReady(t *testing.T) {
	t.Run(user.OpAnswerRequest, func(t *testing.T) {
		req := answerRequests()[1]
		f := newAnswerFixture(t, true)
		loadLater(t, f.mod, req)

		objs := f.answer(t, astral.GenerateIdentity(), mustID(t, req), "decline", "")

		if len(objs) != 1 {
			t.Fatalf("answered %v; want one decline", objs)
		}
		if d, ok := objs[0].(*user.SignedDecline); !ok || d.IsNil() || !d.RequestID.IsEqual(mustID(t, req)) {
			t.Fatalf("answered %v; want the Decline of %v", objs[0], mustID(t, req))
		}
	})
	t.Run(user.OpSwarmRequests, func(t *testing.T) {
		req := answerRequests()[1]
		mod := readModule(t, newMemFiles())
		loadLater(t, mod, req)
		caller := astral.GenerateIdentity()

		objs, err := routeOp(t, mod.OpSwarmRequests, query.New(caller, caller, user.OpSwarmRequests, nil), "", nil)

		if err != nil {
			t.Fatalf("route: %v", err)
		}
		if len(objs) != 4 {
			t.Fatalf("answered %v; want the request's triple and eos", objs)
		}
		requireEntry(t, objs[2], mustID(t, req))
	})
}

// TestAnswerRefusesNetworkOrigin: a query of network origin is refused before
// any check, for either answer, and writes nothing.
func TestAnswerRefusesNetworkOrigin(t *testing.T) {
	calls := 0
	req := answerRequests()[1]
	withAnswerKinds(t, map[string]answerKind{req.ObjectType(): stubKind(&calls)})
	f := newAnswerFixture(t, true, req)
	before := SwarmIDsForTest(f.mod.swarmState)

	for _, word := range []string{"approve", "decline"} {
		objs := f.answer(t, astral.GenerateIdentity(), mustID(t, req), word, astral.OriginNetwork)
		requireRefusal(t, objs, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error())
	}
	f.requireUnchanged(t, before)
	if actions := f.auth.recorded(); len(actions) != 0 || calls != 0 {
		t.Fatalf("asked auth for %v and approved %d times; want neither", actions, calls)
	}
}

// TestAnswerRefusesInvalidAnswer: an answer other than approve or decline is
// refused before any check, and writes nothing.
func TestAnswerRefusesInvalidAnswer(t *testing.T) {
	calls := 0
	req := answerRequests()[1]
	withAnswerKinds(t, map[string]answerKind{req.ObjectType(): stubKind(&calls)})
	f := newAnswerFixture(t, true, req)
	before := SwarmIDsForTest(f.mod.swarmState)

	for _, word := range []string{"Approve", "yes"} {
		objs := f.answer(t, astral.GenerateIdentity(), mustID(t, req), word, "")
		requireRefusal(t, objs, usermod.ErrInvalidAnswer.Error())
	}
	f.requireUnchanged(t, before)
	if actions := f.auth.recorded(); len(actions) != 0 || calls != 0 {
		t.Fatalf("asked auth for %v and approved %d times; want neither", actions, calls)
	}
}

// TestAnswerRefusesExpired: a request whose Timeout has passed at the call is
// refused for either answer, even when the set holds its result, and nothing
// is written.
func TestAnswerRefusesExpired(t *testing.T) {
	fulfilled := expiredExpelRequest()
	result := &user.SignedExpulsion{Expulsion: &user.Expulsion{
		Issuer: astral.GenerateIdentity(), Subject: fulfilled.Subject, RequestID: mustID(t, fulfilled),
	}}
	tests := []struct {
		name    string
		request astral.Object
		entries []astral.Object
	}{
		{"open until its timeout", expiredExpelRequest(), nil},
		{"fulfilled", fulfilled, []astral.Object{result}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			withAnswerKinds(t, map[string]answerKind{tt.request.ObjectType(): stubKind(&calls)})
			f := newAnswerFixture(t, true, append([]astral.Object{tt.request}, tt.entries...)...)
			before := SwarmIDsForTest(f.mod.swarmState)

			for _, word := range []string{"approve", "decline"} {
				objs := f.answer(t, astral.GenerateIdentity(), mustID(t, tt.request), word, "")
				requireRefusal(t, objs, usermod.ErrRequestExpired.Error())
			}
			f.requireUnchanged(t, before)
			if calls != 0 {
				t.Fatalf("approved an expired request %d times", calls)
			}
		})
	}
}

// TestAnswerUnknownRequest: an ID the set does not hold, and the ID of an
// entry that is not a request, are refused for either answer, and nothing is
// written.
func TestAnswerUnknownRequest(t *testing.T) {
	contract := nodeContract(astral.GenerateIdentity(), astral.GenerateIdentity())
	f := newAnswerFixture(t, true, contract)
	before := SwarmIDsForTest(f.mod.swarmState)

	for _, id := range []*astral.ObjectID{mustID(t, astral.NewString8("never stored")), mustID(t, contract)} {
		for _, word := range []string{"approve", "decline"} {
			objs := f.answer(t, astral.GenerateIdentity(), id, word, "")
			requireRefusal(t, objs, swarmstate.ErrNoRequest.Error())
		}
	}
	f.requireUnchanged(t, before)
}

// TestAnswerIdempotent: a second decline of a request answers the Decline of
// the first and writes nothing new.
func TestAnswerIdempotent(t *testing.T) {
	req := answerRequests()[0]
	f := newAnswerFixture(t, true, req)

	first := f.answer(t, astral.GenerateIdentity(), mustID(t, req), "decline", "")
	after := SwarmIDsForTest(f.mod.swarmState)
	second := f.answer(t, astral.GenerateIdentity(), mustID(t, req), "decline", "")

	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("answered %v, then %v; want one decline each", first, second)
	}
	requireEntry(t, second[0], mustID(t, first[0]))
	f.requireUnchanged(t, after)
	if len(after) != 2 {
		t.Fatalf("the set holds %v; want the request and one decline", after)
	}
}

// TestApproveWithoutPowerReportsNoPower is the refusal table of the answer
// actions: for a request of each kind, an approval that auth refuses answers
// "no power", asks auth once with the caller as actor, and writes nothing.
//
// why the stub: a kind with no approve function yet gets the stub, so the row
// of each kind runs before and after its kind is registered.
func TestApproveWithoutPowerReportsNoPower(t *testing.T) {
	calls := 0
	kinds := maps.Clone(answerKinds)
	requests := answerRequests()
	for _, req := range requests {
		if _, ok := kinds[req.ObjectType()]; !ok {
			kinds[req.ObjectType()] = stubKind(&calls)
		}
	}
	withAnswerKinds(t, kinds)

	for _, req := range requests {
		t.Run(req.ObjectType(), func(t *testing.T) {
			f := newAnswerFixture(t, false, req)
			before := SwarmIDsForTest(f.mod.swarmState)
			caller := astral.GenerateIdentity()

			objs := f.answer(t, caller, mustID(t, req), "approve", "")

			requireRefusal(t, objs, usermod.ErrNoPower.Error())
			f.requireUnchanged(t, before)
			actions := f.auth.recorded()
			if len(actions) != 1 || !actions[0].Actor().IsEqual(caller) {
				t.Fatalf("asked auth for %v; want one action of the caller %v", actions, caller)
			}
		})
	}
	if calls != 0 {
		t.Fatalf("approved %d times without power", calls)
	}
}

// TestApproveUnregisteredKindReportsNotAnswerable: an approval of a request of
// a kind with no approve function is refused before auth is asked, and writes
// nothing.
func TestApproveUnregisteredKindReportsNotAnswerable(t *testing.T) {
	withAnswerKinds(t, map[string]answerKind{})
	for _, req := range answerRequests() {
		t.Run(req.ObjectType(), func(t *testing.T) {
			f := newAnswerFixture(t, true, req)
			before := SwarmIDsForTest(f.mod.swarmState)

			objs := f.answer(t, astral.GenerateIdentity(), mustID(t, req), "approve", "")

			requireRefusal(t, objs, usermod.ErrNotAnswerable.Error())
			f.requireUnchanged(t, before)
			if actions := f.auth.recorded(); len(actions) != 0 {
				t.Fatalf("asked auth for %v; want no action", actions)
			}
		})
	}
}

// TestAnswerAsIsTheOnlyAnswerPath: for the same request, the op called by
// another local identity and a reactor that calls AnswerAs as this node write
// the same entries, and the op answers the entry it wrote.
//
// why the marker signature: an ASN.1 signature is randomized, and two nodes
// with one key must sign alike for their entries to compare.
func TestAnswerAsIsTheOnlyAnswerPath(t *testing.T) {
	for _, word := range []string{"decline", "approve"} {
		approve := word == "approve"
		t.Run(word, func(t *testing.T) {
			req := answerRequests()[1]
			id := mustID(t, req)
			calls := 0
			withAnswerKinds(t, map[string]answerKind{req.ObjectType(): stubKind(&calls)})

			byOp := newAnswerFixture(t, true, req)
			byOp.mod.Crypto = signingCrypto{}
			objs := byOp.answer(t, astral.GenerateIdentity(), id, word, "")

			byReactor := newAnswerFixture(t, true, req)
			byReactor.mod.Crypto = signingCrypto{}
			byReactor.mod.node = byOp.mod.node
			reactors := newSwarmReactors(silentLog(byOp.nodeID))
			reactors.attach("answer", usermod.ReactOn(func(ctx *astral.Context, _ usermod.SwarmView, _ *user.SignedExpelRequest) ([]astral.Object, error) {
				return byReactor.mod.AnswerAs(ctx, byReactor.mod.node.Identity(), id, approve)
			}))
			reactors.pass(astral.NewContext(nil), swarmView{byReactor.mod.swarmState, byReactor.mod.Identity}, byReactor.mod.swarmState.Add)

			if len(objs) != 1 {
				t.Fatalf("the op answered %v; want one entry", objs)
			}
			want := []*astral.ObjectID{id, mustID(t, objs[0])}
			byOp.requireUnchanged(t, want)
			byReactor.requireUnchanged(t, want)
		})
	}
}

// silentLog returns a logger of id that prints nothing.
func silentLog(id *astral.Identity) *log.Logger {
	l := log.New(id)
	l.SetFilter(func(*log.Entry) bool { return false })
	return l
}

// TestAnswerRequestIsMounted: the module serves the op under the name the
// astral-go client queries.
func TestAnswerRequestIsMounted(t *testing.T) {
	mod := &Module{}
	if err := mod.router.AddStructPrefix(mod, "Op"); err != nil {
		t.Fatalf("mount: %v", err)
	}

	name, ok := strings.CutPrefix(user.OpAnswerRequest, usermod.ModuleName+".")
	if !ok || !mod.router.HasRoute(name) {
		t.Fatalf("no route %q in scope %q for %q", name, usermod.ModuleName, user.OpAnswerRequest)
	}
}
