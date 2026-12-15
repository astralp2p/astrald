package user

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// newReadyStoreFixture returns a claimed storeFixture whose module is ready,
// with member a node whose membership the store holds.
func newReadyStoreFixture(t *testing.T) (f *storeFixture, member *astral.Identity) {
	t.Helper()
	f = newStoreFixture(t, true)
	f.mod.ready = make(chan struct{})
	close(f.mod.ready)

	member = astral.GenerateIdentity()
	if _, err := f.mod.SwarmAdd(f.mod.ctx, nodeContract(f.userID, member)); err != nil {
		t.Fatalf("add the membership: %v", err)
	}
	return f, member
}

// contractRequest returns a request that filer files for identity, signed.
func contractRequest(filer, identity *astral.Identity) *user.SignedContractRequest {
	return &user.SignedContractRequest{ContractRequest: user.NewContractRequest(filer, identity, nil), FiledBySig: validSig()}
}

// resultOf returns a contract from issuer to subject that names req as
// RequestID, signed by both.
func resultOf(issuer, subject *astral.Identity, req *astral.ObjectID) *auth.SignedContract {
	sc := contractWith(issuer, subject, auth.SeeObjectsAction{}.ObjectType())
	sc.RequestID = req
	return sc
}

// swarmAwaited is what one call of SwarmAwait returned.
type swarmAwaited struct {
	result astral.Object
	err    error
}

func TestSwarmAddStoresAndReturnsID(t *testing.T) {
	f, member := newReadyStoreFixture(t)
	req := contractRequest(member, astral.GenerateIdentity())

	id, err := f.mod.SwarmAdd(f.mod.ctx, req)
	if err != nil {
		t.Fatalf("SwarmAdd: %v", err)
	}
	if want := mustID(t, req); id == nil || *id != *want {
		t.Errorf("SwarmAdd = %v, want %v", id, want)
	}
	if !f.mod.swarmState.Has(id) {
		t.Error("the store lacks the entry")
	}
	if _, err := f.files.Read(nil, swarmstate.Name(*id, req)); err != nil {
		t.Errorf("the files lack the entry: %v", err)
	}

	again, err := f.mod.SwarmAdd(f.mod.ctx, req)
	if err != nil || again == nil || *again != *id {
		t.Errorf("second SwarmAdd = %v, %v; want %v, nil", again, err, id)
	}
	if head := f.mod.swarmState.Head(); head != 2 {
		t.Errorf("Head = %v, want 2: the membership and the request", head)
	}
}

// TestSwarmAddRefusedEntryReturnsError checks that SwarmAdd passes on the
// refusal of the store and stores nothing.
func TestSwarmAddRefusedEntryReturnsError(t *testing.T) {
	f, _ := newReadyStoreFixture(t)
	other := astral.GenerateIdentity()
	cases := map[string]struct {
		obj  astral.Object
		want error
	}{
		"expulsion by another user":     {sampleSigned(other, astral.GenerateIdentity()), swarmstate.ErrRejected},
		"membership of another user":    {nodeContract(other, astral.GenerateIdentity()), swarmstate.ErrNotYet},
		"request filed by a non-member": {contractRequest(other, astral.GenerateIdentity()), swarmstate.ErrNotYet},
	}
	for name, c := range cases {
		id, err := f.mod.SwarmAdd(f.mod.ctx, c.obj)
		if !errors.Is(err, c.want) || id != nil {
			t.Errorf("%v: SwarmAdd = %v, %v; want nil, %v", name, id, err, c.want)
		}
	}
	if head, n := f.mod.swarmState.Head(), f.files.count(); head != 1 || n != 1 {
		t.Errorf("store holds %v entries and files %v, want only the membership", head, n)
	}
}

// TestSwarmAddWaitsForReady checks that SwarmAdd adds nothing before the
// module is ready, and returns when ctx ends.
func TestSwarmAddWaitsForReady(t *testing.T) {
	f := newStoreFixture(t, true)
	f.mod.ready = make(chan struct{})
	ctx, cancel := f.mod.ctx.WithTimeout(quiet)
	defer cancel()

	id, err := f.mod.SwarmAdd(ctx, nodeContract(f.userID, astral.GenerateIdentity()))

	if !errors.Is(err, ctx.Err()) || id != nil {
		t.Errorf("SwarmAdd = %v, %v; want nil, %v", id, err, ctx.Err())
	}
	if head := f.mod.swarmState.Head(); head != 0 {
		t.Errorf("Head = %v, want 0", head)
	}
}

// TestSwarmAwaitReturnsResultAndProgress checks that an answer added during
// the wait reaches progress, and the result added after it ends the wait.
func TestSwarmAwaitReturnsResultAndProgress(t *testing.T) {
	f, member := newReadyStoreFixture(t)
	app := astral.GenerateIdentity()
	req, err := f.mod.SwarmAdd(f.mod.ctx, contractRequest(member, app))
	if err != nil {
		t.Fatalf("add the request: %v", err)
	}

	progress := make(chan astral.Object, 4)
	done := make(chan swarmAwaited, 1)
	go func() {
		result, err := f.mod.SwarmAwait(f.mod.ctx, req, func(answer astral.Object) { progress <- answer })
		done <- swarmAwaited{result, err}
	}()

	approval := &user.SignedApproval{Approval: user.NewApproval(f.userID, req), IssuerSig: validSig()}
	if _, err := f.mod.SwarmAdd(f.mod.ctx, approval); err != nil {
		t.Fatalf("add the approval: %v", err)
	}
	select {
	case answer := <-progress:
		if *mustID(t, answer) != *mustID(t, approval) {
			t.Errorf("progress got %v, want the approval", answer.ObjectType())
		}
	case <-time.After(effectTimeout):
		t.Fatal("progress got no answer")
	}

	result := resultOf(member, app, req)
	if _, err := f.mod.SwarmAdd(f.mod.ctx, result); err != nil {
		t.Fatalf("add the result: %v", err)
	}
	select {
	case a := <-done:
		if a.err != nil || a.result == nil || *mustID(t, a.result) != *mustID(t, result) {
			t.Errorf("SwarmAwait = %v, %v; want the result", a.result, a.err)
		}
	case <-time.After(effectTimeout):
		t.Fatal("SwarmAwait did not return")
	}
}

// TestSwarmAwaitExpiredReturnsErrRequestExpired checks that a request whose
// Timeout passed returns ErrRequestExpired after its Decline, which a nil
// progress does not report.
func TestSwarmAwaitExpiredReturnsErrRequestExpired(t *testing.T) {
	f, member := newReadyStoreFixture(t)
	signed := contractRequest(member, astral.GenerateIdentity())
	signed.FiledAt = astral.Time(time.Now().Add(-2 * time.Minute))
	signed.Timeout = astral.Time(time.Now().Add(-time.Minute))
	req, err := f.mod.SwarmAdd(f.mod.ctx, signed)
	if err != nil {
		t.Fatalf("add the request: %v", err)
	}
	decline := &user.SignedDecline{Decline: user.NewDecline(f.userID, req), IssuerSig: validSig()}
	if _, err := f.mod.SwarmAdd(f.mod.ctx, decline); err != nil {
		t.Fatalf("add the decline: %v", err)
	}
	ctx, cancel := f.mod.ctx.WithTimeout(effectTimeout)
	defer cancel()

	result, err := f.mod.SwarmAwait(ctx, req, nil)

	if !errors.Is(err, usermod.ErrRequestExpired) || result != nil {
		t.Errorf("SwarmAwait = %v, %v; want nil, %v", result, err, usermod.ErrRequestExpired)
	}
}

// TestSwarmEachListsEntriesOnceReady checks that SwarmEach lists nothing
// before the module is ready and returns when ctx ends, and once ready
// lists the entries in insertion order until fn stops it.
func TestSwarmEachListsEntriesOnceReady(t *testing.T) {
	waiting := newStoreFixture(t, true)
	waiting.mod.ready = make(chan struct{})
	ctx, cancel := waiting.mod.ctx.WithTimeout(quiet)
	defer cancel()
	if err := waiting.mod.SwarmEach(ctx, func(*astral.ObjectID, astral.Object) bool { return true }); !errors.Is(err, ctx.Err()) {
		t.Errorf("SwarmEach before ready = %v, want %v", err, ctx.Err())
	}

	f, member := newReadyStoreFixture(t)
	req, err := f.mod.SwarmAdd(f.mod.ctx, contractRequest(member, astral.GenerateIdentity()))
	if err != nil {
		t.Fatalf("add the request: %v", err)
	}
	var listed []*astral.ObjectID
	err = f.mod.SwarmEach(f.mod.ctx, func(id *astral.ObjectID, _ astral.Object) bool {
		listed = append(listed, id)
		return true
	})
	if err != nil || len(listed) != 2 || !listed[1].IsEqual(req) {
		t.Errorf("SwarmEach = %v, listed %v; want nil, the membership and then %v", err, listed, req)
	}

	listed = nil
	_ = f.mod.SwarmEach(f.mod.ctx, func(id *astral.ObjectID, _ astral.Object) bool {
		listed = append(listed, id)
		return false
	})
	if len(listed) != 1 {
		t.Errorf("SwarmEach went on to %d entries after fn returned false, want 1", len(listed))
	}
}
