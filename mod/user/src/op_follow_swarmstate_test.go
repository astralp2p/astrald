package user

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// followRig runs user.follow_swarmstate over a pipe. objs carries what the op
// sends and closes when the stream ends, with the receive error in recvErr;
// reported holds the op's own outcome.
type followRig struct {
	set      swarmstate.View
	in       io.WriteCloser
	objs     chan astral.Object
	recvErr  error
	reported chan error
}

func startFollow(t *testing.T, mod *Module, follow bool) *followRig {
	t.Helper()
	caller := astral.GenerateIdentity()
	return startFollowQuery(t, mod, caller, fmt.Sprintf("user.follow_swarmstate?follow=%v", follow))
}

// startFollowQuery is startFollow for the query string queryString from caller.
func startFollowQuery(t *testing.T, mod *Module, caller *astral.Identity, queryString string) *followRig {
	t.Helper()

	op, err := routing.NewOp(mod.OpFollowSwarmstate)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	rig := &followRig{set: mod.swarmState, objs: make(chan astral.Object), reported: make(chan error, 1)}
	op.LogFunc = func(r *routing.Report) { rig.reported <- r.Err }

	outReader, outWriter := io.Pipe()
	q := astral.Launch(query.New(caller, caller, queryString, nil))
	rig.in, err = op.RouteQuery(astral.NewContext(nil), q, outWriter)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	t.Cleanup(func() {
		rig.in.Close()
		outReader.Close()
	})

	go func() {
		defer close(rig.objs)
		receiver := channel.NewReceiver(outReader)
		for {
			obj, err := receiver.Receive()
			if err != nil {
				rig.recvErr = err
				return
			}
			rig.objs <- obj
		}
	}()
	return rig
}

// next returns the next object the op sends.
func (rig *followRig) next(t *testing.T) astral.Object {
	t.Helper()
	select {
	case obj, ok := <-rig.objs:
		if !ok {
			t.Fatalf("the stream ended: %v", rig.recvErr)
		}
		return obj
	case <-time.After(10 * time.Second):
		t.Fatal("the op sent nothing")
		return nil
	}
}

// nextID returns the ID of the next object the op sends, which must be the
// ref of an entry the set holds, with the entry's kind.
func (rig *followRig) nextID(t *testing.T) *astral.ObjectID {
	t.Helper()
	obj := rig.next(t)
	ref, ok := obj.(*user.SwarmStateRef)
	if !ok {
		t.Fatalf("the op sent %v; want a swarm state ref", obj.ObjectType())
	}
	if entry, held := rig.set.Get(ref.ID); held && string(ref.Kind) != entry.ObjectType() {
		t.Fatalf("the ref of %v names the kind %v; want %v", ref.ID, ref.Kind, entry.ObjectType())
	}
	return ref.ID
}

// nextEOS fails unless the next object the op sends is an EOS.
func (rig *followRig) nextEOS(t *testing.T) {
	t.Helper()
	if obj := rig.next(t); obj.ObjectType() != (&astral.EOS{}).ObjectType() {
		t.Fatalf("the op sent %v; want eos", obj.ObjectType())
	}
}

// returned waits for the op to return and gives its outcome.
func (rig *followRig) returned(t *testing.T) error {
	t.Helper()
	select {
	case err := <-rig.reported:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("the op did not return")
		return nil
	}
}

// newFollowFixture is a claimed, ready store fixture with a loaded store and
// an authority that grants every action.
func newFollowFixture(t *testing.T) *storeFixture {
	t.Helper()
	f := newStoreFixture(t, true)
	f.mod.Auth = &grantingIndexAuth{indexAuth: f.auth}
	f.mod.loadSwarmState()
	f.mod.ready = make(chan struct{})
	close(f.mod.ready)
	return f
}

func TestFollowStreamsAdmittedThenEosThenLive(t *testing.T) {
	f := newFollowFixture(t)
	stored := []*astral.ObjectID{f.addMember(t), f.addMember(t)}

	rig := startFollow(t, f.mod, true)

	for i, want := range stored {
		if got := rig.nextID(t); !got.IsEqual(want) {
			t.Fatalf("ID %v = %v; want %v", i, got, want)
		}
	}
	rig.nextEOS(t)

	live := f.addMember(t)
	if got := rig.nextID(t); !got.IsEqual(live) {
		t.Fatalf("live ID = %v; want %v", got, live)
	}
}

// seeEntriesAuth refuses SeeSwarm for the whole swarm and allows it for the
// entries in see, as an app sees only the entries that concern it. An entry
// in needs is allowed only while set holds the entry it maps to, as an answer
// is allowed only while the set holds its request.
type seeEntriesAuth struct {
	authmod.Module
	see   map[astral.ObjectID]bool
	needs map[astral.ObjectID]*astral.ObjectID
	set   *swarmstate.Store
}

func (a *seeEntriesAuth) Authorize(_ *astral.Context, object astral.Object) bool {
	action, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	s, ok := action.(*user.SeeSwarmAction)
	if !ok || s.EntryID == nil || !a.see[*s.EntryID] {
		return false
	}
	need, ok := a.needs[*s.EntryID]
	return !ok || a.set.Has(need)
}

// TestFollowStreamsOnlyTheEntriesAnAppMaySee: a hosted app, which SeeSwarm
// refuses for the whole swarm, gets the entries it may see, in order, and eos;
// when it may see none it gets eos alone. A caller that is no hosted app is
// refused, as a member that the node does not know yet is, so that its puller
// retries.
func TestFollowStreamsOnlyTheEntriesAnAppMaySee(t *testing.T) {
	for _, c := range []struct {
		name string
		app  bool
		see  []int // indexes of the entries the caller may see
	}{
		{"app, one entry", true, []int{1}},
		{"app, two entries", true, []int{0, 2}},
		{"app, none", true, nil},
		{"not an app", false, []int{0, 1, 2}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFollowFixture(t)
			host, app := astral.GenerateIdentity(), astral.GenerateIdentity()
			stored := []*astral.ObjectID{f.addMember(t), f.addMember(t), f.addMember(t)}
			for _, e := range []astral.Object{nodeContract(f.userID, host), hostedAppContract(host, app)} {
				if _, err := f.mod.swarmState.Add(f.mod.ctx, e); err != nil {
					t.Fatalf("Add: %v", err)
				}
			}
			see := map[astral.ObjectID]bool{}
			for _, i := range c.see {
				see[*stored[i]] = true
			}
			f.mod.Auth = &seeEntriesAuth{see: see}
			caller := app
			if !c.app {
				caller = astral.GenerateIdentity()
			}

			rig := startFollowQuery(t, f.mod, caller, "user.follow_swarmstate?follow=false")

			if !c.app {
				if obj := rig.next(t); obj.ObjectType() != "error_message" || obj.(astral.Error).Error() != authapi.ErrNotPermitted.Error() {
					t.Fatalf("the op sent %v; want %v", obj, authapi.ErrNotPermitted)
				}
				return
			}
			for _, i := range c.see {
				if got := rig.nextID(t); !got.IsEqual(stored[i]) {
					t.Fatalf("ID = %v; want %v", got, stored[i])
				}
			}
			rig.nextEOS(t)
			if err := rig.returned(t); err != nil {
				t.Fatalf("the op returned %v; want nil", err)
			}
		})
	}
}

// TestFollowStreamsAnAnswerAfterItsRequest: an answer that comes before the
// request it names is not admitted yet. Once both are in, the app gets the
// request's ID, then the answer's, and nothing of a request it may not see.
func TestFollowStreamsAnAnswerAfterItsRequest(t *testing.T) {
	f := newFollowFixture(t)
	host, app, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	add := func(e astral.Object) *astral.ObjectID {
		t.Helper()
		id, err := f.mod.swarmState.Add(f.mod.ctx, e)
		if err != nil {
			t.Fatalf("Add: %v", err)
		}
		return id
	}
	add(nodeContract(f.userID, host))
	add(hostedAppContract(host, app))
	add(nodeContract(f.userID, member))
	request, other := contractRequest(member, app), contractRequest(member, member)
	requestID, otherID := mustID(t, request), mustID(t, other)
	answer := &user.SignedApproval{Approval: user.NewApproval(f.userID, requestID), IssuerSig: validSig()}
	otherAnswer := &user.SignedDecline{Decline: user.NewDecline(f.userID, otherID), IssuerSig: validSig()}
	answerID, otherAnswerID := mustID(t, answer), mustID(t, otherAnswer)
	f.mod.Auth = &seeEntriesAuth{
		see:   map[astral.ObjectID]bool{*requestID: true, *answerID: true},
		needs: map[astral.ObjectID]*astral.ObjectID{*answerID: requestID, *otherAnswerID: otherID},
		set:   f.mod.swarmState,
	}

	rig := startFollowQuery(t, f.mod, app, "user.follow_swarmstate?follow=true")
	rig.nextEOS(t)

	for _, e := range []astral.Object{answer, otherAnswer} {
		if _, err := f.mod.swarmState.Add(f.mod.ctx, e); !errors.Is(err, swarmstate.ErrNotYet) {
			t.Fatalf("Add of %v before its request: %v; want %v", e.ObjectType(), err, swarmstate.ErrNotYet)
		}
	}
	for _, e := range []astral.Object{other, otherAnswer, request, answer} {
		add(e)
	}
	for _, want := range []*astral.ObjectID{requestID, answerID} {
		if got := rig.nextID(t); !got.IsEqual(want) {
			t.Fatalf("ID = %v; want %v", got, want)
		}
	}
}

func TestFollowFalseEndsAfterEos(t *testing.T) {
	f := newFollowFixture(t)
	stored := f.addMember(t)

	rig := startFollow(t, f.mod, false)

	if got := rig.nextID(t); !got.IsEqual(stored) {
		t.Fatalf("ID = %v; want %v", got, stored)
	}
	rig.nextEOS(t)
	if err := rig.returned(t); err != nil {
		t.Fatalf("the op returned %v; want nil", err)
	}
	if obj, ok := <-rig.objs; ok {
		t.Fatalf("the op sent %v after eos", obj.ObjectType())
	}
	if !errors.Is(rig.recvErr, io.EOF) {
		t.Fatalf("the stream ended with %v; want %v", rig.recvErr, io.EOF)
	}
}

// TestFollowNoGapBetweenListAndLive adds entries while the op lists the set:
// every entry must reach the follower exactly once, in the snapshot or live.
func TestFollowNoGapBetweenListAndLive(t *testing.T) {
	const n = 10
	f := newFollowFixture(t)
	var want []*astral.ObjectID
	for range n {
		want = append(want, f.addMember(t))
	}

	rig := startFollow(t, f.mod, true)
	seen := map[astral.ObjectID]int{*rig.nextID(t): 1}

	// why after the first ID: the op took its snapshot before it sent that ID,
	// and the unbuffered pipe holds it in the snapshot while these are added.
	for range n {
		want = append(want, f.addMember(t))
	}

	for eos := false; !eos || len(seen) < len(want); {
		switch obj := rig.next(t).(type) {
		case *astral.EOS:
			eos = true
		case *user.SwarmStateRef:
			seen[*obj.ID]++
		}
	}
	for _, id := range want {
		if seen[*id] != 1 {
			t.Errorf("the follower got entry %v %v times; want once", id, seen[*id])
		}
	}
}

func TestFollowEndsOnDisconnect(t *testing.T) {
	f := newFollowFixture(t)
	rig := startFollow(t, f.mod, true)
	rig.nextEOS(t)

	rig.in.Close()

	if err := rig.returned(t); !errors.Is(err, context.Canceled) {
		t.Fatalf("the op returned %v; want %v", err, context.Canceled)
	}
	// note: a second eos would tell the follower the stream ended whole.
	if obj, ok := <-rig.objs; ok {
		t.Fatalf("the op sent %v after the caller closed", obj.ObjectType())
	}
}

// TestFollowAnswersAfterLoad checks that a call before the store is loaded
// waits for Load instead of listing a partial set.
func TestFollowAnswersAfterLoad(t *testing.T) {
	f := newStoreFixture(t, true)
	f.mod.Auth = &grantingIndexAuth{indexAuth: f.auth}
	// note: ready, so the wait is the store's own.
	f.mod.ready = make(chan struct{})
	close(f.mod.ready)
	stored := f.files.put(t, nodeContract(f.userID, astral.GenerateIdentity()))

	rig := startFollow(t, f.mod, false)
	select {
	case obj := <-rig.objs:
		t.Fatalf("the op sent %v before the store was loaded", obj)
	case <-time.After(50 * time.Millisecond):
	}

	f.mod.loadSwarmState()

	if got := rig.nextID(t); !got.IsEqual(stored) {
		t.Fatalf("ID = %v; want %v", got, stored)
	}
	rig.nextEOS(t)
}

// readyGatedAuth grants every action once ready is closed and refuses every
// action before, as SeeSwarm refuses a member before Run applies the active
// contract.
type readyGatedAuth struct {
	authmod.Module
	ready <-chan struct{}
}

func (a *readyGatedAuth) Authorize(*astral.Context, astral.Object) bool {
	select {
	case <-a.ready:
		return true
	default:
		return false
	}
}

// TestSyncOpsWaitForReady: user.follow_swarmstate and
// user.get_swarm_entry answer nothing before the module is ready, then
// authorize the caller as the ready module does and serve the set; a context that ends first ends the wait, with nothing
// answered.
func TestSyncOpsWaitForReady(t *testing.T) {
	caller := astral.GenerateIdentity()
	followOp := func(mod *Module) func(*astral.Context, *routing.IncomingQuery) error {
		return func(ctx *astral.Context, q *routing.IncomingQuery) error {
			return mod.OpFollowSwarmstate(ctx, q, opFollowSwarmstateArgs{})
		}
	}
	readOp := func(mod *Module, id *astral.ObjectID) func(*astral.Context, *routing.IncomingQuery) error {
		return func(ctx *astral.Context, q *routing.IncomingQuery) error {
			return mod.OpGetSwarmEntry(ctx, q, opGetSwarmEntryArgs{ID: id})
		}
	}
	// notReady returns a follow fixture with one entry, its ID, and a module
	// that is not ready yet.
	notReady := func(t *testing.T) (*storeFixture, *astral.ObjectID) {
		f := newFollowFixture(t)
		id := f.addMember(t)
		f.mod.ready = make(chan struct{})
		f.mod.Auth = &readyGatedAuth{Module: f.auth, ready: f.mod.ready}
		return f, id
	}

	t.Run("follow", func(t *testing.T) {
		f, id := notReady(t)
		op := startOp(t, query.New(caller, f.nodeID, user.OpFollowSwarmstate, nil), astral.OriginNetwork, followOp(f.mod))
		op.requireWaiting(t, 200*time.Millisecond)

		close(f.mod.ready)
		objs, err := op.answered(t, 10*time.Second)
		if err != nil || len(objs) != 2 {
			t.Fatalf("the op returned %v after it answered %v; want the entry ID and eos", err, objs)
		}
		if got, ok := objs[0].(*user.SwarmStateRef); !ok || !got.ID.IsEqual(id) {
			t.Fatalf("the op answered %v first; want the ref of %v", objs[0], id)
		}
		if _, ok := objs[1].(*astral.EOS); !ok {
			t.Fatalf("the op answered %v last; want eos", objs[1])
		}
	})

	t.Run("read", func(t *testing.T) {
		f, id := notReady(t)
		op := startOp(t, query.New(caller, f.nodeID, user.OpGetSwarmEntry, nil), astral.OriginNetwork, readOp(f.mod, id))
		op.requireWaiting(t, 200*time.Millisecond)

		close(f.mod.ready)
		objs, err := op.answered(t, 10*time.Second)
		if err != nil || len(objs) != 1 {
			t.Fatalf("the op returned %v after it answered %v; want the entry", err, objs)
		}
		requireEntry(t, objs[0], id)
	})

	t.Run("cancelled", func(t *testing.T) {
		f, id := notReady(t)
		for name, run := range map[string]func(*astral.Context, *routing.IncomingQuery) error{
			"follow": followOp(f.mod),
			"read":   readOp(f.mod, id),
		} {
			op := startOp(t, query.New(caller, f.nodeID, name, nil), astral.OriginNetwork, run)
			op.requireWaiting(t, 100*time.Millisecond)

			op.cancel()
			objs, err := op.answered(t, 10*time.Second)
			if !errors.Is(err, context.Canceled) || len(objs) != 0 {
				t.Fatalf("%v returned %v after it answered %v; want %v and nothing", name, err, objs, context.Canceled)
			}
		}
	})
}
