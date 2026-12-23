package objects

import (
	"errors"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/objects/mem"
)

// newDrop returns a drop of object that saves into repo.
func newDrop(object astral.Object, repo objects.Repository) *Drop {
	return &Drop{mod: newStoreModule(), object: object, repo: repo}
}

// TestDrop_ObjectIsTheDroppedObject: a drop answers the object it carries.
func TestDrop_ObjectIsTheDroppedObject(t *testing.T) {
	object := astral.NewString8("x")

	got := newDrop(object, nil).Object()

	if got != astral.Object(object) {
		t.Fatalf("Object() = %v; want the dropped object", got)
	}
}

// TestDrop_AcceptWithoutSaveStoresNothing: Accept(false) accepts the drop and leaves the repository untouched.
func TestDrop_AcceptWithoutSaveStoresNothing(t *testing.T) {
	repo := mem.New("test", 0)
	drop := newDrop(astral.NewString8("x"), repo)

	if err := drop.Accept(false); err != nil {
		t.Fatalf("Accept(false): %v", err)
	}

	if !drop.accepted.Get() {
		t.Error("the drop is not accepted")
	}
	if drop.saved {
		t.Error("Accept(false) marked the drop saved")
	}
	if got := repo.Used(); got != 0 {
		t.Errorf("repository holds %d bytes after Accept(false); want 0", got)
	}
}

// TestDrop_AcceptSavesOnce: a second Accept(true) is a no-op, so the object is stored once.
//
// why writers are counted: mem.Repository dedups identical content, so the byte count cannot show a second store.
// Every store opens a writer, so the writer count does.
func TestDrop_AcceptSavesOnce(t *testing.T) {
	repo := &endTrackingRepo{Repository: mem.New("test", 0)}
	drop := newDrop(astral.NewString8("x"), repo)

	if err := drop.Accept(true); err != nil {
		t.Fatalf("first Accept(true): %v", err)
	}
	used := repo.Used()
	if used == 0 {
		t.Fatal("repository holds nothing after Accept(true)")
	}
	if !drop.saved {
		t.Error("the drop is not marked saved")
	}
	if len(repo.writers) != 1 {
		t.Fatalf("first Accept(true) opened %d writers; want 1", len(repo.writers))
	}

	if err := drop.Accept(true); err != nil {
		t.Fatalf("second Accept(true): %v", err)
	}
	if len(repo.writers) != 1 {
		t.Errorf("the second Accept(true) opened a writer (%d in all); want the save skipped", len(repo.writers))
	}
	if got := repo.Used(); got != used {
		t.Errorf("repository holds %d bytes after the second Accept(true); want %d", got, used)
	}
}

// TestDrop_AcceptReportsASaveFailure: a failed save returns the error and leaves the drop accepted but unsaved, so a
// later Accept(true) saves it.
func TestDrop_AcceptReportsASaveFailure(t *testing.T) {
	errCreate := errors.New("create refused")
	repo := &endTrackingRepo{Repository: mem.New("test", 0), createErr: errCreate}
	drop := newDrop(astral.NewString8("x"), repo)

	err := drop.Accept(true)

	if !errors.Is(err, errCreate) {
		t.Fatalf("Accept(true) err = %v; want %v", err, errCreate)
	}
	if !drop.accepted.Get() {
		t.Error("a failed save withdrew the acceptance")
	}
	if drop.saved {
		t.Error("a failed save marked the drop saved")
	}

	repo.createErr = nil
	if err := drop.Accept(true); err != nil {
		t.Fatalf("Accept(true) after the repository recovered: %v", err)
	}
	if !drop.saved || repo.Used() == 0 {
		t.Error("the retry did not save the object")
	}
}

// dropAcceptor accepts every drop without saving and keeps who sent it.
type dropAcceptor struct {
	mu      sync.Mutex
	senders []*astral.Identity
}

func (r *dropAcceptor) ReceiveObject(drop objects.Drop) error {
	r.mu.Lock()
	r.senders = append(r.senders, drop.SenderID())
	r.mu.Unlock()
	return drop.Accept(false)
}

func (r *dropAcceptor) recorded() []*astral.Identity {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*astral.Identity(nil), r.senders...)
}

// TestPush_ToTheLocalNodeDispatchesAsTheCaller: a push to the node's own identity never leaves the node. The
// receivers see the context's identity as the sender, and an accepting receiver makes the push succeed.
func TestPush_ToTheLocalNodeDispatchesAsTheCaller(t *testing.T) {
	nodeID, callerID := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := &Module{node: &identityNode{id: nodeID}}
	receiver := &dropAcceptor{}
	if err := mod.AddReceiver(receiver); err != nil {
		t.Fatalf("add receiver: %v", err)
	}
	ctx := astral.NewContext(nil).WithIdentity(callerID)

	if err := mod.Push(ctx, nodeID, astral.NewString8("x")); err != nil {
		t.Fatalf("Push: %v", err)
	}

	senders := receiver.recorded()
	if len(senders) != 1 || !senders[0].IsEqual(callerID) {
		t.Fatalf("receiver saw senders %v; want the caller %v once", senders, callerID)
	}
}

// TestPush_ToTheLocalNodeWithoutAReceiverIsRejected: nobody accepts the object, so the push fails.
func TestPush_ToTheLocalNodeWithoutAReceiverIsRejected(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := &Module{node: &identityNode{id: nodeID}}
	ctx := astral.NewContext(nil).WithIdentity(astral.GenerateIdentity())

	err := mod.Push(ctx, nodeID, astral.NewString8("x"))

	if err == nil || err.Error() != "rejected" {
		t.Fatalf("Push err = %v; want rejected", err)
	}
}
