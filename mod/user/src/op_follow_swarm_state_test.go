package user

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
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

// followRig runs user.follow_swarm_state over a pipe. objs carries what the op
// sends and closes when the stream ends, with the receive error in recvErr;
// reported holds the op's own outcome.
type followRig struct {
	in       io.WriteCloser
	objs     chan astral.Object
	recvErr  error
	reported chan error
}

func startFollow(t *testing.T, mod *Module, follow bool) *followRig {
	t.Helper()
	caller := astral.GenerateIdentity()
	return startFollowQuery(t, mod, caller, fmt.Sprintf("user.follow_swarm_state?follow=%v", follow))
}

// startFollowQuery is startFollow for the query string queryString from caller.
func startFollowQuery(t *testing.T, mod *Module, caller *astral.Identity, queryString string) *followRig {
	t.Helper()

	op, err := routing.NewOp(mod.OpFollowSwarmState)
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

// nextID returns the next object the op sends, which must be an entry ID.
func (rig *followRig) nextID(t *testing.T) *astral.ObjectID {
	t.Helper()
	obj := rig.next(t)
	id, ok := obj.(*astral.ObjectID)
	if !ok {
		t.Fatalf("the op sent %v; want an object ID", obj.ObjectType())
	}
	return id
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

func (a *seeEntriesAuth) Authorize(_ *astral.Context, action auth.ActionObject) bool {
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

			rig := startFollowQuery(t, f.mod, caller, "user.follow_swarm_state?follow=false")

			if !c.app {
				if obj := rig.next(t); obj.ObjectType() != "error_message" || obj.(astral.Error).Error() != auth.ErrNotPermitted.Error() {
					t.Fatalf("the op sent %v; want %v", obj, auth.ErrNotPermitted)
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

// TestFollowStreamsAnEarlyAnswerAfterItsRequest: an answer that enters before
// the request it names, which the app may see only once the request is in,
// follows the request's ID when the request enters. The early answer to a
// request the app may not see stays unsent.
func TestFollowStreamsAnEarlyAnswerAfterItsRequest(t *testing.T) {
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
	answer := add(&user.SignedApproval{Approval: user.NewApproval(f.userID, requestID), IssuerSig: validSig()})
	otherAnswer := add(&user.SignedDecline{Decline: user.NewDecline(f.userID, otherID), IssuerSig: validSig()})
	f.mod.Auth = &seeEntriesAuth{
		see:   map[astral.ObjectID]bool{*requestID: true, *answer: true},
		needs: map[astral.ObjectID]*astral.ObjectID{*answer: requestID, *otherAnswer: otherID},
		set:   f.mod.swarmState,
	}

	rig := startFollowQuery(t, f.mod, app, "user.follow_swarm_state?follow=true")
	rig.nextEOS(t)

	add(other)
	add(request)
	for _, want := range []*astral.ObjectID{requestID, answer} {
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
		case *astral.ObjectID:
			seen[*obj]++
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

// TestFollowAdmitsOnlyThePresentedMembershipOfTheCaller: with membership, the
// op adds the caller's own membership that the user signed to the set before
// it authorizes, and adds nothing else the caller presents: a membership of
// another node, a membership of another user's swarm, or another contract of
// the user to the caller.
func TestFollowAdmitsOnlyThePresentedMembershipOfTheCaller(t *testing.T) {
	caller := astral.GenerateIdentity()
	for _, c := range []struct {
		name    string
		present func(f *storeFixture) *auth.SignedContract
		admit   bool
	}{
		{"own membership", func(f *storeFixture) *auth.SignedContract { return nodeContract(f.userID, caller) }, true},
		{"membership of another node", func(f *storeFixture) *auth.SignedContract {
			return nodeContract(f.userID, astral.GenerateIdentity())
		}, false},
		{"membership of another swarm", func(*storeFixture) *auth.SignedContract {
			return nodeContract(astral.GenerateIdentity(), caller)
		}, false},
		{"other contract of the user", func(f *storeFixture) *auth.SignedContract {
			return contractWith(f.userID, caller, "mod.user.see_swarm_action")
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFollowFixture(t)
			presented := c.present(f)
			before := SwarmIDsForTest(f.mod.swarmState)

			q := query.New(caller, f.nodeID, "user.follow_swarm_state?membership=true", nil)
			if _, err := routeOp(t, f.mod.OpFollowSwarmState, q, astral.OriginNetwork, presented); err != nil {
				t.Fatalf("route: %v", err)
			}

			held := f.mod.swarmState.Has(mustID(t, presented))
			if held != c.admit {
				t.Fatalf("the set holds the presented contract: %v; want %v", held, c.admit)
			}
			if got := len(SwarmIDsForTest(f.mod.swarmState)); !c.admit && got != len(before) {
				t.Fatalf("the set holds %d entries; want %d, nothing added", got, len(before))
			}
		})
	}
}

// TestFollowRefusesASilentOrWrongPresentation: with membership, a caller that
// sends eos, an object that is no contract, or nothing within presentWait is
// answered an error_message, and the set is unchanged. The query stays open,
// so the silent caller's refusal comes from the bound alone.
func TestFollowRefusesASilentOrWrongPresentation(t *testing.T) {
	for _, c := range []struct {
		name    string
		present astral.Object // nil sends nothing
	}{
		{"eos", &astral.EOS{}},
		{"no contract", &astral.Ack{}},
		{"nothing", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFollowFixture(t)
			f.addMember(t)
			before := SwarmIDsForTest(f.mod.swarmState)

			start := time.Now()
			rig := startFollowQuery(t, f.mod, astral.GenerateIdentity(), "user.follow_swarm_state?membership=true")
			if c.present != nil {
				if err := channel.NewSender(rig.in).Send(c.present); err != nil {
					t.Fatalf("present %v: %v", c.present.ObjectType(), err)
				}
			}

			if obj := rig.next(t); obj.ObjectType() != "error_message" {
				t.Fatalf("the op answered %v; want an error_message", obj.ObjectType())
			}
			if took, bound := time.Since(start), presentWait+2*time.Second; took > bound {
				t.Fatalf("the refusal came after %v; want within %v", took, bound)
			}
			if got := SwarmIDsForTest(f.mod.swarmState); !slices.EqualFunc(got, before, (*astral.ObjectID).IsEqual) {
				t.Fatalf("the set holds %v; want %v, nothing added", got, before)
			}
		})
	}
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
			t.Fatalf("the op returned %v after it answered %v; want the entry ID and eos", err, objs)
		}
		if got, ok := objs[0].(*astral.ObjectID); !ok || !got.IsEqual(id) {
			t.Fatalf("the op answered %v first; want the entry ID %v", objs[0], id)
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
		op := startOp(t, query.New(caller, caller, user.OpReadSwarmStateEntry, nil), astral.OriginNetwork, readOp(mod, mustID(t, entry)))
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
