package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// opFileExpelRequest is the query string of user.file_expel_request.
//
// note: astral-go names no constant for the op yet.
const opFileExpelRequest = usermod.ModuleName + ".file_expel_request"

// allowingIndexAuth is indexAuth that allows every action.
type allowingIndexAuth struct{ *indexAuth }

func (allowingIndexAuth) Authorize(*astral.Context, auth.ActionObject) bool { return true }

// fileFixture is a ready storeFixture whose SwarmState admits by the swarm's
// anchors and, when it is claimed, holds the membership of its node. Its keys
// sign with the marker signature, its directory resolves every name to
// subject, and manager is the node's manager.
type fileFixture struct {
	*storeFixture
	subject *astral.Identity
	manager *astral.Identity
}

func newFileFixture(t *testing.T, member bool) *fileFixture {
	t.Helper()
	f := &fileFixture{
		storeFixture: newStoreFixture(t, true),
		subject:      astral.GenerateIdentity(),
		manager:      astral.GenerateIdentity(),
	}
	f.mod.Crypto = signingCrypto{}
	f.mod.Dir = &resolvingDir{id: f.subject}
	f.mod.Sys = &tokenIssuer{manager: f.manager}
	f.mod.ready = make(chan struct{})
	close(f.mod.ready)
	if member {
		f.addEntry(t, f.mod.ActiveContract())
	}
	return f
}

// addEntry adds obj to the fixture's SwarmState.
func (f *fileFixture) addEntry(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := f.mod.swarmState.Add(f.mod.ctx, obj)
	if err != nil {
		t.Fatalf("add %v: %v", obj.ObjectType(), err)
	}
	return id
}

// file routes user.file_expel_request for the fixture's subject from caller
// with origin, disconnects at once, and returns what the op answered.
func (f *fileFixture) file(t *testing.T, caller *astral.Identity, origin string) []astral.Object {
	t.Helper()
	objs, err := routeOp(t, f.mod.OpFileExpelRequest, query.New(caller, f.nodeID, opFileExpelRequest+"?identity=x", nil), origin, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireCount fails unless the fixture's SwarmState holds n entries.
func (f *fileFixture) requireCount(t *testing.T, n int) {
	t.Helper()
	if got := SwarmIDsForTest(f.mod.swarmState); len(got) != n {
		t.Fatalf("the set holds %v; want %d entries", got, n)
	}
}

// TestMemberFilesExpelRequest: on a node that is a member, the node itself
// files a request to expel the named node, signed by the node and open for
// user.RequestTimeout, and the op answers its entry ID. The manager's call
// re-attaches to that request and writes nothing.
func TestMemberFilesExpelRequest(t *testing.T) {
	f := newFileFixture(t, true)

	first := f.file(t, f.nodeID, "")
	if len(first) != 1 {
		t.Fatalf("answered %v; want the entry ID of the request", first)
	}
	id, ok := first[0].(*astral.ObjectID)
	if !ok {
		t.Fatalf("answered %v; want an entry ID", first[0])
	}
	stored, _ := f.mod.swarmState.Get(id)
	r, ok := stored.(*user.SignedExpelRequest)
	switch {
	case !ok || r.IsNil():
		t.Fatalf("the set holds %v at %v; want a %v", stored, id, user.SignedExpelRequest{}.ObjectType())
	case !r.FiledBy.IsEqual(f.nodeID), !r.Subject.IsEqual(f.subject):
		t.Fatalf("%v asks to expel %v; want the node %v to ask to expel %v", r.FiledBy, r.Subject, f.nodeID, f.subject)
	case !isValidSig(r.FiledBySig), !r.Timeout.Time().Equal(user.RequestDeadline(r.FiledAt).Time()):
		t.Fatalf("the request is signed %v and open until %v; want the node's signature, open until %v", r.FiledBySig, r.Timeout, user.RequestDeadline(r.FiledAt))
	}

	again := f.file(t, f.manager, "")
	if len(again) != 1 {
		t.Fatalf("the manager's call answered %v; want the entry ID", again)
	}
	if got, ok := again[0].(*astral.ObjectID); !ok || !got.IsEqual(id) {
		t.Fatalf("the manager's call answered %v; want the open request %v", again[0], id)
	}
	f.requireCount(t, 2)
}

// TestFileExpelRequestNeedsMembership: a node whose membership SwarmState
// does not hold files nothing, since admission anchors a request on its
// filer's membership.
func TestFileExpelRequestNeedsMembership(t *testing.T) {
	f := newFileFixture(t, false)

	objs := f.file(t, f.nodeID, "")

	if len(objs) != 1 {
		t.Fatalf("answered %v; want one error", objs)
	}
	if _, isErr := objs[0].(astral.Error); !isErr {
		t.Fatalf("answered %v; want an error", objs[0])
	}
	f.requireCount(t, 0)
}

// TestFileExpelRequestRefusals is the refusal table of the op: each row is
// refused with its error and writes nothing.
func TestFileExpelRequestRefusals(t *testing.T) {
	rows := []struct {
		name   string
		setup  func(f *fileFixture) *astral.Identity
		origin string
		want   string
	}{
		{"network origin", func(f *fileFixture) *astral.Identity { return f.nodeID },
			astral.OriginNetwork, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error()},
		{"a caller other than the node or the manager", func(*fileFixture) *astral.Identity { return astral.GenerateIdentity() },
			"", auth.ErrNotPermitted.Error()},
		{"an unclaimed node", func(f *fileFixture) *astral.Identity {
			_ = f.mod.config.ActiveContract.Clear(nil)
			return f.nodeID
		}, "", user.ErrNoActiveContract.Error()},
		{"the zero identity", func(f *fileFixture) *astral.Identity {
			f.mod.Dir = &resolvingDir{id: &astral.Identity{}}
			return f.nodeID
		}, "", astral.ErrZeroIdentity.Error()},
		{"the user", func(f *fileFixture) *astral.Identity {
			f.mod.Dir = &resolvingDir{id: f.userID}
			return f.nodeID
		}, "", usermod.ErrExpelSwarmUser.Error()},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f := newFileFixture(t, true)
			caller := row.setup(f)

			requireRefusal(t, f.file(t, caller, row.origin), row.want)
			f.requireCount(t, 1)
		})
	}
}

// TestFileExpelRequestRefusesAboveOpenRequestCap: the node files up to
// maxOpenExpelRequests open requests. An expired request and the open
// request of another member count toward no cap. At the cap a request for a
// new node is refused and writes nothing, and a call for a node with an open
// request still re-attaches to it.
func TestFileExpelRequestRefusesAboveOpenRequestCap(t *testing.T) {
	f := newFileFixture(t, true)
	ctx := astral.NewContext(nil)

	expired := user.NewExpelRequest(f.nodeID, f.subject)
	expired.FiledAt = astral.Time(time.Now().Add(-2 * user.RequestTimeout))
	expired.Timeout = user.RequestDeadline(expired.FiledAt)
	f.addEntry(t, &user.SignedExpelRequest{ExpelRequest: expired, FiledBySig: validSig()})
	other := astral.GenerateIdentity()
	f.addEntry(t, nodeContract(f.userID, other))
	f.addEntry(t, &user.SignedExpelRequest{ExpelRequest: user.NewExpelRequest(other, f.subject), FiledBySig: validSig()})

	var last *astral.ObjectID
	for range maxOpenExpelRequests - 1 {
		id, err := f.mod.fileExpelRequest(ctx, astral.GenerateIdentity())
		if err != nil {
			t.Fatalf("file a request: %v", err)
		}
		last = id
	}
	if objs := f.file(t, f.nodeID, ""); len(objs) != 1 {
		t.Fatalf("the request at the cap answered %v; want its entry ID", objs)
	} else if _, ok := objs[0].(*astral.ObjectID); !ok {
		t.Fatalf("the request at the cap answered %v; want its entry ID", objs[0])
	}
	held := SwarmIDsForTest(f.mod.swarmState)

	f.mod.Dir = &resolvingDir{id: astral.GenerateIdentity()}
	requireRefusal(t, f.file(t, f.nodeID, ""), usermod.ErrTooManyExpelRequests.Error())
	f.requireCount(t, len(held))

	lastRequest, _ := f.mod.swarmState.Get(last)
	f.mod.Dir = &resolvingDir{id: lastRequest.(*user.SignedExpelRequest).Subject}
	objs := f.file(t, f.nodeID, "")
	if len(objs) != 1 {
		t.Fatalf("the call for an open request answered %v; want its entry ID", objs)
	}
	if got, ok := objs[0].(*astral.ObjectID); !ok || !got.IsEqual(last) {
		t.Fatalf("the call for an open request answered %v; want %v", objs[0], last)
	}
	f.requireCount(t, len(held))
}

// TestAwaitReturnsExpulsionOutcome: while its caller stays connected, the op
// streams the entry ID of the request, then a Decline of it, which does not
// end the wait, then the user's ban that answers it, and eos. SwarmAwait
// returns the same ban.
func TestAwaitReturnsExpulsionOutcome(t *testing.T) {
	f := newFileFixture(t, true)
	f.mod.Auth = allowingIndexAuth{f.auth}
	w, done := f.startFiling(t)
	id := f.awaitRequest(t)

	decline := f.answer(t, f.nodeID, id, "decline")
	ban := f.answer(t, f.userID, id, "approve")
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never returned")
	}

	objs := w.objects(t)
	if len(objs) != 4 {
		t.Fatalf("the op answered %v; want the ID, the decline, the ban and eos", objs)
	}
	if got, ok := objs[0].(*astral.ObjectID); !ok || !got.IsEqual(id) {
		t.Fatalf("the op answered %v first; want the entry ID %v", objs[0], id)
	}
	requireEntry(t, objs[1], mustID(t, decline))
	requireEntry(t, objs[2], mustID(t, ban))
	if _, ok := objs[3].(*astral.EOS); !ok {
		t.Fatalf("the op answered %v last; want eos", objs[3])
	}
	e, ok := ban.(*user.SignedExpulsion)
	if !ok || e.RequestID == nil || !e.RequestID.IsEqual(id) || !e.Subject.IsEqual(f.subject) {
		t.Fatalf("the approval answered %v; want the ban of %v naming the request %v", ban, f.subject, id)
	}

	result, err := f.mod.SwarmAwait(astral.NewContext(nil), id, nil)
	if err != nil {
		t.Fatalf("SwarmAwait: %v", err)
	}
	requireEntry(t, result, mustID(t, ban))
}

// startFiling routes user.file_expel_request from the fixture's node and
// keeps the caller connected until the test ends. It returns what the op
// writes and a channel that is closed once the op returned.
func (f *fileFixture) startFiling(t *testing.T) (*answerWriter, <-chan struct{}) {
	t.Helper()
	op, err := routing.NewOp(f.mod.OpFileExpelRequest)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	done := make(chan struct{})
	op.LogFunc = func(*routing.Report) { close(done) }

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	t.Cleanup(cancel)
	w := &answerWriter{}
	q := astral.Launch(query.New(f.nodeID, f.nodeID, opFileExpelRequest+"?identity=x", nil))
	requester, err := op.RouteQuery(ctx, q, w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	t.Cleanup(func() { _ = requester.Close() })
	return w, done
}

// awaitRequest returns the entry ID of the first expel request the
// fixture's SwarmState holds, once it holds one.
func (f *fileFixture) awaitRequest(t *testing.T) *astral.ObjectID {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var found *astral.ObjectID
		swarmstate.EachRequest(f.mod.swarmState, time.Now(), func(id *astral.ObjectID, _ user.RequestStatus, obj astral.Object) bool {
			if _, ok := obj.(*user.SignedExpelRequest); ok {
				found = id
			}
			return found == nil
		})
		if found != nil {
			return found
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the op filed no request")
	return nil
}

// answer routes user.answer_request for the request id with the word answer
// from caller, and returns the entry the op answered.
func (f *fileFixture) answer(t *testing.T, caller *astral.Identity, id *astral.ObjectID, answer string) astral.Object {
	t.Helper()
	q := query.New(caller, f.nodeID, user.OpAnswerRequest+"?id="+id.String()+"&answer="+answer, nil)
	objs, err := routeOp(t, f.mod.OpAnswerRequest, q, "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if len(objs) != 1 {
		t.Fatalf("%s answered %v; want one entry", answer, objs)
	}
	if _, isErr := objs[0].(astral.Error); isErr {
		t.Fatalf("%s answered %v; want an entry", answer, objs[0])
	}
	return objs[0]
}

// TestFileExpelRequestIsMounted: the module serves the op under its name.
func TestFileExpelRequestIsMounted(t *testing.T) {
	mod := &Module{}
	if err := mod.router.AddStructPrefix(mod, "Op"); err != nil {
		t.Fatalf("mount: %v", err)
	}
	if !mod.router.HasRoute("file_expel_request") {
		t.Fatal("no route file_expel_request")
	}
}
