package user

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// followRig runs an op, user.follow_swarm_state by default, over a pipe. objs
// carries what the op sends and closes when the stream ends, with the receive
// error in recvErr; reported holds the op's own outcome.
type followRig struct {
	in       io.WriteCloser
	objs     chan astral.Object
	recvErr  error
	reported chan error
}

func startFollow(t *testing.T, mod *Module, follow bool) *followRig {
	t.Helper()
	caller := astral.GenerateIdentity()
	return startRig(t, mod.OpFollowSwarmState, caller, fmt.Sprintf("user.follow_swarm_state?follow=%v", follow))
}

// startRig runs the op fn for the query string queryString from caller over a
// pipe.
func startRig(t *testing.T, fn any, caller *astral.Identity, queryString string) *followRig {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	rig := &followRig{objs: make(chan astral.Object), reported: make(chan error, 1)}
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

// nextRef returns the ref of the next object the op sends, which must be the
// name of an entry.
func (rig *followRig) nextRef(t *testing.T) *user.SwarmStateRef {
	t.Helper()
	return parseName(t, rig.next(t))
}

// nextID returns the entry ID of the next name the op sends.
func (rig *followRig) nextID(t *testing.T) *astral.ObjectID {
	t.Helper()
	return rig.nextRef(t).ID
}

// parseName returns the ref that obj, a name the op sends, names.
func parseName(t *testing.T, obj astral.Object) *user.SwarmStateRef {
	t.Helper()
	name, ok := obj.(*astral.String16)
	if !ok {
		t.Fatalf("the op sent %v; want a string16 name", obj.ObjectType())
	}
	ref, err := user.ParseSwarmStateRef(name.String())
	if err != nil {
		t.Fatalf("the op sent the name %q: %v", name.String(), err)
	}
	return ref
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

// TestFollowSendsKindAndID: the op names each entry "<kind>/<id>", its file
// in the node VFS: the name parses with user.ParseSwarmStateRef into the
// entry's object type and its full ID.
func TestFollowSendsKindAndID(t *testing.T) {
	f := newFollowFixture(t)
	stored := f.addMember(t)
	obj, ok := f.mod.swarmState.Get(stored)
	if !ok {
		t.Fatal("the set does not hold the added entry")
	}

	rig := startFollow(t, f.mod, false)

	ref := rig.nextRef(t)
	if !ref.ID.IsEqual(stored) || ref.Kind != obj.ObjectType() {
		t.Fatalf("the op named %v; want %v/%v", ref.Name(), obj.ObjectType(), stored)
	}
	if want := user.SwarmStateDir + "/" + swarmstate.Name(*stored, obj); ref.Path() != want {
		t.Fatalf("the ref names the file %v; want %v", ref.Path(), want)
	}
	rig.nextEOS(t)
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
		case *astral.String16:
			seen[*parseName(t, obj).ID]++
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

func (a *readyGatedAuth) Authorize(*astral.Context, auth.ActionObject) bool {
	select {
	case <-a.ready:
		return true
	default:
		return false
	}
}

// TestSyncOpsWaitForReady: user.follow_swarm_state and
// user.read_swarm_state_entry answer nothing before the module is ready, then
// authorize the caller as the ready module does and serve the set; a context
// that ends first ends the wait, with nothing answered.
func TestSyncOpsWaitForReady(t *testing.T) {
	caller := astral.GenerateIdentity()
	followOp := func(mod *Module) func(*astral.Context, *routing.IncomingQuery) error {
		return func(ctx *astral.Context, q *routing.IncomingQuery) error {
			return mod.OpFollowSwarmState(ctx, q, opFollowSwarmStateArgs{})
		}
	}
	readOp := func(mod *Module, id *astral.ObjectID) func(*astral.Context, *routing.IncomingQuery) error {
		return func(ctx *astral.Context, q *routing.IncomingQuery) error {
			return mod.OpReadSwarmStateEntry(ctx, q, opReadSwarmStateEntryArgs{ID: id})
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
		op := startOp(t, query.New(caller, f.nodeID, user.OpFollowSwarmState, nil), astral.OriginNetwork, followOp(f.mod))
		op.requireWaiting(t, 200*time.Millisecond)

		close(f.mod.ready)
		objs, err := op.answered(t, 10*time.Second)
		if err != nil || len(objs) != 2 {
			t.Fatalf("the op returned %v after it answered %v; want the entry name and eos", err, objs)
		}
		if got := parseName(t, objs[0]); !got.ID.IsEqual(id) {
			t.Fatalf("the op answered %v first; want the name of the entry %v", got.Name(), id)
		}
		if _, ok := objs[1].(*astral.EOS); !ok {
			t.Fatalf("the op answered %v last; want eos", objs[1])
		}
	})

	t.Run("read", func(t *testing.T) {
		entry := newKindRequest(astral.GenerateIdentity())
		mod := readModule(t, newMemFiles(), entry)
		mod.ready = make(chan struct{})
		mod.Auth = &readyGatedAuth{ready: mod.ready}
		op := startOp(t, query.New(caller, caller, opReadSwarmStateEntry, nil), astral.OriginNetwork, readOp(mod, mustID(t, entry)))
		op.requireWaiting(t, 200*time.Millisecond)

		close(mod.ready)
		objs, err := op.answered(t, 10*time.Second)
		if err != nil || len(objs) != 1 {
			t.Fatalf("the op returned %v after it answered %v; want the entry", err, objs)
		}
		requireEntry(t, objs[0], mustID(t, entry))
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
