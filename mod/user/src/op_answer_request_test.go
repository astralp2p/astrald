package user

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// nodeKeyCrypto signs with key, the node key, and holds no other key.
type nodeKeyCrypto struct {
	cryptomod.Module
	key *cryptoapi.PrivateKey
}

func (c nodeKeyCrypto) Sign(_ *astral.Context, key *cryptoapi.PublicKey, obj cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	if !bytes.Equal(key.Key, secp256k1api.PublicKey(c.key).Key) {
		return nil, errors.New("key not held")
	}
	return secp256k1mod.SignASN1(c.key, obj.SignableHash())
}

// answerAuth answers every action but AnswerRequestAction with its verdict,
// records them, and answers AnswerRequestAction with callerOK, recording who
// asked and whether the query was marked local.
type answerAuth struct {
	recordingAuth
	callerOK bool
	callers  []*userapi.AnswerRequestAction
	local    []bool
}

func (a *answerAuth) Authorize(ctx *astral.Context, action authapi.Authorizable) bool {
	c, ok := action.(*userapi.AnswerRequestAction)
	if !ok {
		return a.recordingAuth.Authorize(ctx, action)
	}
	a.callers, a.local = append(a.callers, c), append(a.local, authmod.IsLocalQuery(ctx))
	return a.callerOK
}

// answerFixture is a module whose node signs with key, whose auth answers
// every kind action with one verdict and every caller with callerOK, and
// whose SwarmState admits every entry.
type answerFixture struct {
	mod    *Module
	auth   *answerAuth
	key    *cryptoapi.PrivateKey
	nodeID *astral.Identity
}

func newAnswerFixture(t *testing.T, verdict bool, entries ...astral.Object) *answerFixture {
	t.Helper()
	key := secp256k1api.New()
	f := &answerFixture{
		mod:    readModule(t, newMemFiles(), entries...),
		auth:   &answerAuth{recordingAuth: recordingAuth{verdict: verdict}, callerOK: true},
		key:    key,
		nodeID: secp256k1api.Identity(secp256k1api.PublicKey(key)),
	}
	f.mod.Auth = f.auth
	f.mod.Crypto = nodeKeyCrypto{key: key}
	f.mod.node = &identityNode{id: f.nodeID}
	return f
}

// answer routes userapi.answer_request for the request id with the word answer
// as the node from caller with origin, and returns what the op answered.
func (f *answerFixture) answer(t *testing.T, caller *astral.Identity, id *astral.ObjectID, answer, origin string) []astral.Object {
	t.Helper()
	return f.answerAs(t, caller, id, answer, "", origin)
}

// answerAs is answer with the as argument; "" leaves it out.
func (f *answerFixture) answerAs(t *testing.T, caller *astral.Identity, id *astral.ObjectID, answer, as, origin string) []astral.Object {
	t.Helper()
	q := query.New(caller, f.nodeID, userapi.OpAnswerRequest+"?id="+id.String()+"&answer="+answer+"&as="+as, nil)
	objs, err := routeOp(t, f.mod.OpAnswerRequest, q, origin, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireUnchanged fails unless the set holds the entries ids, in order,
// apart from the memberships the walk adds (answerIDs).
func (f *answerFixture) requireUnchanged(t *testing.T, ids []*astral.ObjectID) {
	t.Helper()
	ids = slices.DeleteFunc(slices.Clone(ids), func(id *astral.ObjectID) bool {
		obj, _ := f.mod.swarmState.Get(id)
		sc, ok := obj.(*authapi.SignedContract)
		return ok && userapi.IsMembership(sc.Contract)
	})
	if got := answerIDs(f.mod.swarmState); !slices.EqualFunc(got, ids, (*astral.ObjectID).IsEqual) {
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
	contract := userapi.NewContractRequest(filer, subject, nil)
	contract.FiledAt, contract.Timeout = filedAt, userapi.RequestDeadline(filedAt)
	expel := userapi.NewExpelRequest(filer, subject)
	expel.FiledAt, expel.Timeout = filedAt, userapi.RequestDeadline(filedAt)
	return []astral.Object{
		&userapi.SignedContractRequest{ContractRequest: contract, FiledBySig: validSig()},
		&userapi.SignedExpelRequest{ExpelRequest: expel, FiledBySig: validSig()},
		&userapi.SignedJoinRequest{JoinRequest: &userapi.JoinRequest{
			Joiner: subject, Carrier: filer, FiledAt: filedAt, Timeout: userapi.RequestDeadline(filedAt),
		}, CarrierSig: validSig()},
	}
}

// expiredExpelRequest returns an expel request whose Timeout passed an hour
// ago.
func expiredExpelRequest() *userapi.SignedExpelRequest {
	body := userapi.NewExpelRequest(astral.GenerateIdentity(), astral.GenerateIdentity())
	body.FiledAt = astral.Time(time.Now().Add(-2 * userapi.RequestTimeout))
	body.Timeout = userapi.RequestDeadline(body.FiledAt)
	return &userapi.SignedExpelRequest{ExpelRequest: body, FiledBySig: validSig()}
}

// stubKind approves a request with an Approval this node signs, under
// ExpelNodeAction, and counts its calls in calls.
func stubKind(calls *int) answerKind {
	return answerKind{
		action: func(actor *astral.Identity, _ *astral.ObjectID, _ astral.Object) authapi.Authorizable {
			return &userapi.ExpelNodeAction{Check: authapi.NewCheck(actor)}
		},
		approve: func(mod *Module, ctx *astral.Context, signer *astral.Identity, id *astral.ObjectID, _ astral.Object) ([]astral.Object, error) {
			*calls++
			a := userapi.NewApproval(signer, id)
			sig, err := mod.Crypto.Sign(ctx, secp256k1api.FromIdentity(a.Issuer), a)
			if err != nil {
				return nil, err
			}
			return []astral.Object{&userapi.SignedApproval{Approval: a, IssuerSig: sig}}, nil
		},
	}
}

// withAnswerKinds replaces the module's own answer kinds with kinds until the
// test ends. A module whose kind table is built after the call answers with
// them.
func withAnswerKinds(t *testing.T, kinds map[string]answerKind) {
	t.Helper()
	saved := ownAnswerKinds
	ownAnswerKinds = kinds
	t.Cleanup(func() { ownAnswerKinds = saved })
}

// requireAsked fails unless a asked auth once for a kind action, of the type
// want with actor as the actor.
func requireAsked(t *testing.T, a *answerAuth, actor *astral.Identity, want string) {
	t.Helper()
	actions := a.recorded()
	if len(actions) != 1 || actions[0].ObjectType() != want || !actions[0].Actor().IsEqual(actor) {
		t.Fatalf("asked auth for %v; want one %v of %v", actions, want, actor)
	}
}

// TestDeclineAsksTheKindAction: a decline of a request of any kind asks auth
// once for the action its kind asks of a decline, else its answer action, with the signer, the node by
// default, as actor. A signer that auth refuses gets "no power" and the set
// stays as it was; one that auth allows gets a Decline of the request that the
// node key signs, and the set holds it.
func TestDeclineAsksTheKindAction(t *testing.T) {
	for _, req := range answerRequests() {
		t.Run(req.ObjectType(), func(t *testing.T) {
			kind, ok := ownAnswerKinds[req.ObjectType()]
			if !ok {
				t.Fatalf("no answer kind for %v", req.ObjectType())
			}
			id, caller := mustID(t, req), astral.GenerateIdentity()
			want := kind.action(caller, id, req).ObjectType()
			if kind.decline != nil {
				want = kind.decline(caller, id).ObjectType()
			}

			refused := newAnswerFixture(t, false, req)
			before := SwarmIDsForTest(refused.mod.swarmState)
			requireRefusal(t, refused.answer(t, caller, id, "decline", ""), usermod.ErrNoPower.Error())
			refused.requireUnchanged(t, before)
			requireAsked(t, refused.auth, refused.nodeID, want)

			f := newAnswerFixture(t, true, req)
			objs := f.answer(t, caller, id, "decline", "")
			requireAsked(t, f.auth, f.nodeID, want)
			if len(objs) != 1 {
				t.Fatalf("answered %v; want one decline", objs)
			}
			d, ok := objs[0].(*userapi.SignedDecline)
			if !ok || d.IsNil() {
				t.Fatalf("answered %v; want a %v", objs[0], userapi.SignedDecline{}.ObjectType())
			}
			if !d.Issuer.IsEqual(f.nodeID) || !d.RequestID.IsEqual(id) {
				t.Fatalf("declined %v as %v; want %v as the node %v", d.RequestID, d.Issuer, id, f.nodeID)
			}
			if err := secp256k1mod.VerifyASN1(secp256k1api.PublicKey(f.key), d.SignableHash(), d.IssuerSig); err != nil {
				t.Fatalf("the node key did not sign the decline: %v", err)
			}
			if _, stored := f.mod.swarmState.Get(mustID(t, d)); !stored {
				t.Fatal("the set does not hold the decline")
			}
		})
	}
}

// TestRefusedDeclineLeavesTheAutoAnswer: a decline by a caller the node does
// not let call the op over a contract request of a Privileged filer writes no
// Decline of this node, so the AnswerContract reactor of a Privileged node
// that holds the clause still writes its batch.
//
// why: this node's Decline ends its auto-answer rules, so a decline open to
// any local caller would let it veto them.
func TestRefusedDeclineLeavesTheAutoAnswer(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	req := f.file(t, managesSwarm, readObjectType)
	before := SwarmIDsForTest(f.mod.swarmState)

	objs := f.answer(t, astral.GenerateIdentity(), mustID(t, req), "decline", "")

	requireRefusal(t, objs, authapi.ErrNotPermitted.Error())
	f.requireUnchanged(t, before)
	requireBatch(t, react(t, f.mod), req, f.key)
}

// TestApproveRefusesFutureRequestOfEveryKind: an approval of a request of any
// kind filed later than now answers "request filed in the future", before
// auth is asked, and writes nothing.
func TestApproveRefusesFutureRequestOfEveryKind(t *testing.T) {
	calls := 0
	requests := answerRequestsFiledAt(astral.Time(time.Now().Add(userapi.RequestTimeout / 2)))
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
	t.Run(userapi.OpAnswerRequest, func(t *testing.T) {
		req := answerRequests()[1]
		f := newAnswerFixture(t, true)
		loadLater(t, f.mod, req)

		objs := f.answer(t, astral.GenerateIdentity(), mustID(t, req), "decline", "")

		if len(objs) != 1 {
			t.Fatalf("answered %v; want one decline", objs)
		}
		if d, ok := objs[0].(*userapi.SignedDecline); !ok || d.IsNil() || !d.RequestID.IsEqual(mustID(t, req)) {
			t.Fatalf("answered %v; want the Decline of %v", objs[0], mustID(t, req))
		}
	})
	t.Run(userapi.OpSwarmRequests, func(t *testing.T) {
		req := answerRequests()[1]
		mod := readModule(t, newMemFiles())
		loadLater(t, mod, req)
		caller := astral.GenerateIdentity()

		objs, err := routeOp(t, mod.OpSwarmRequests, query.New(caller, caller, userapi.OpSwarmRequests, nil), "", nil)

		if err != nil {
			t.Fatalf("route: %v", err)
		}
		if len(objs) != 4 {
			t.Fatalf("answered %v; want the request's triple and eos", objs)
		}
		requireEntry(t, objs[2], mustID(t, req))
	})
}

// TestAnswerAsksTheCallerFirst: the op asks auth for AnswerRequestAction of
// the caller, on a query marked local for any origin but the network, for
// either answer. A caller that auth refuses gets "not permitted", before the
// answer and the as are read, and nothing is asked of the kind or written.
func TestAnswerAsksTheCallerFirst(t *testing.T) {
	calls := 0
	req := answerRequests()[1]
	withAnswerKinds(t, map[string]answerKind{req.ObjectType(): stubKind(&calls)})
	f := newAnswerFixture(t, true, req)
	f.auth.callerOK = false
	before := SwarmIDsForTest(f.mod.swarmState)
	caller := astral.GenerateIdentity()

	var local []bool
	for _, origin := range []string{"", astral.OriginLocal, astral.OriginNetwork} {
		local = append(local, origin != astral.OriginNetwork)
		for _, c := range []struct{ answer, as string }{{"approve", ""}, {"decline", "user"}, {"yes", "root"}} {
			requireRefusal(t, f.answerAs(t, caller, mustID(t, req), c.answer, c.as, origin), authapi.ErrNotPermitted.Error())
		}
	}

	f.requireUnchanged(t, before)
	if actions := f.auth.recorded(); len(actions) != 0 || calls != 0 {
		t.Fatalf("asked auth for %v and approved %d times; want neither", actions, calls)
	}
	for i, c := range f.auth.callers {
		if !c.Actor().IsEqual(caller) || f.auth.local[i] != local[i/3] {
			t.Errorf("asked %v of %v, local %v; want the caller, local %v", c.ObjectType(), c.Actor(), f.auth.local[i], local[i/3])
		}
	}
	if len(f.auth.callers) != 9 {
		t.Fatalf("asked about the caller %d times; want 9", len(f.auth.callers))
	}
}

// TestAnswerRefusesInvalidAnswerOrAs: an answer other than approve or decline,
// and an as other than node or user, are refused before any kind check, and
// write nothing.
func TestAnswerRefusesInvalidAnswerOrAs(t *testing.T) {
	calls := 0
	req := answerRequests()[1]
	withAnswerKinds(t, map[string]answerKind{req.ObjectType(): stubKind(&calls)})
	f := newAnswerFixture(t, true, req)
	before := SwarmIDsForTest(f.mod.swarmState)

	for _, c := range []struct {
		answer, as string
		want       error
	}{
		{"Approve", "", usermod.ErrInvalidAnswer},
		{"yes", "node", usermod.ErrInvalidAnswer},
		{"approve", "User", usermod.ErrInvalidAs},
		{"decline", "manager", usermod.ErrInvalidAs},
	} {
		objs := f.answerAs(t, astral.GenerateIdentity(), mustID(t, req), c.answer, c.as, "")
		requireRefusal(t, objs, c.want.Error())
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
	result := &userapi.SignedExpulsion{Expulsion: &userapi.Expulsion{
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
// "no power", asks auth once with the signer, the node, as actor, and writes
// nothing.
//
// why the stub: a kind with no approve function yet gets the stub, so the row
// of each kind runs before and after its kind is registered.
func TestApproveWithoutPowerReportsNoPower(t *testing.T) {
	calls := 0
	kinds := maps.Clone(ownAnswerKinds)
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
			if len(actions) != 1 || !actions[0].Actor().IsEqual(f.nodeID) {
				t.Fatalf("asked auth for %v; want one action of the node %v", actions, f.nodeID)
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
			reactors.attach("answer", usermod.ReactOn(func(ctx *astral.Context, _ usermod.SwarmView, _ *userapi.SignedExpelRequest) ([]astral.Object, error) {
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

	name, ok := strings.CutPrefix(userapi.OpAnswerRequest, usermod.ModuleName+".")
	if !ok || !mod.router.HasRoute(name) {
		t.Fatalf("no route %q in scope %q for %q", name, usermod.ModuleName, userapi.OpAnswerRequest)
	}
}
