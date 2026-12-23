package user

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	nearbymod "github.com/astralp2p/astrald/mod/nearby"
)

// contractsLifecycleNearby is a nearby module that counts its Broadcast calls.
type contractsLifecycleNearby struct {
	nearbymod.Module
	broadcasts atomic.Uint64
}

func (n *contractsLifecycleNearby) Broadcast() error {
	n.broadcasts.Add(1)
	return nil
}

// contractsLifecycleFixture is a receiverFixture on an unclaimed node whose
// nearby module counts broadcasts.
func contractsLifecycleFixture(t *testing.T) (*receiverFixture, *contractsLifecycleNearby) {
	t.Helper()
	f := newReceiverFixture(t, nil)
	f.userID = astral.GenerateIdentity()
	nearby := &contractsLifecycleNearby{}
	f.mod.Nearby = nearby
	return f, nearby
}

// contractsLifecycleLeaf is a tree node holding one object, and counts its
// Set calls.
type contractsLifecycleLeaf struct {
	mu      sync.Mutex
	obj     astral.Object
	failSet bool
	sets    atomic.Uint64
}

// why: a closed channel ends the follower goroutine that Bind starts.
func (n *contractsLifecycleLeaf) Get(_ *astral.Context, _ bool) (<-chan astral.Object, error) {
	n.mu.Lock()
	obj := n.obj
	n.mu.Unlock()
	if obj == nil {
		obj = &astral.Nil{}
	}
	ch := make(chan astral.Object, 1)
	ch <- obj
	close(ch)
	return ch, nil
}

func (n *contractsLifecycleLeaf) Set(_ *astral.Context, obj astral.Object) error {
	n.sets.Add(1)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.failSet {
		return errors.New("disk full")
	}
	n.obj = obj
	return nil
}

func (n *contractsLifecycleLeaf) Delete(*astral.Context) error { return tree.ErrUnsupported }

func (n *contractsLifecycleLeaf) Sub(*astral.Context) (map[string]tree.Node, error) {
	return nil, nil
}

func (n *contractsLifecycleLeaf) Create(*astral.Context, string) (tree.Node, error) {
	return nil, tree.ErrUnsupported
}

// bindContractsLifecycleOwned binds the ownership history of mod to leaf as
// LoadDependencies does, so a rejected write is never applied locally.
func bindContractsLifecycleOwned(t *testing.T, mod *Module, leaf *contractsLifecycleLeaf) {
	t.Helper()
	mod.config.Owned.NoLocal = true
	if err := mod.config.Owned.Bind(astral.NewContext(nil), leaf); err != nil {
		t.Fatalf("bind: %v", err)
	}
}

// TestOnActiveContractChanged_ClearsAContractForAnotherNode covers the scrub
// branch: a stored contract whose subject is another node never stays active
// and is never indexed.
func TestOnActiveContractChanged_ClearsAContractForAnotherNode(t *testing.T) {
	f, nearby := contractsLifecycleFixture(t)
	signed := nodeContract(f.userID, astral.GenerateIdentity())
	if err := f.mod.config.ActiveContract.Set(nil, signed); err != nil {
		t.Fatalf("seed active contract: %v", err)
	}

	f.mod.onActiveContractChanged(signed)

	if ac := f.mod.ActiveContract(); ac != nil {
		t.Errorf("ActiveContract() = %v; want nil after the scrub", ac)
	}
	if n := len(f.auth.received()); n != 0 {
		t.Errorf("indexed %d contracts; want none", n)
	}
	if n := nearby.broadcasts.Load(); n != uint64(0) {
		t.Errorf("Broadcast called %d times; want none", n)
	}
	if f.mod.WasOwned() {
		t.Error("WasOwned() = true after an invalid contract; want false")
	}
}

// TestOnActiveContractChanged_ActivatesAValidContract covers the activation
// branch: a valid contract for this node is indexed, announced once nearby and
// recorded in the ownership history.
func TestOnActiveContractChanged_ActivatesAValidContract(t *testing.T) {
	f, nearby := contractsLifecycleFixture(t)
	signed := nodeContract(f.userID, f.nodeID)
	if err := f.mod.config.ActiveContract.Set(nil, signed); err != nil {
		t.Fatalf("seed active contract: %v", err)
	}

	f.mod.onActiveContractChanged(signed)

	if got := f.auth.received(); len(got) != 1 || got[0] != signed {
		t.Errorf("indexed %v; want the active contract alone", got)
	}
	if n := nearby.broadcasts.Load(); n != uint64(1) {
		t.Errorf("Broadcast called %d times; want 1", n)
	}
	if !f.mod.WasOwned() {
		t.Error("WasOwned() = false after activation; want true")
	}
	if ac := f.mod.ActiveContract(); ac != signed {
		t.Errorf("ActiveContract() = %v; want the activated contract", ac)
	}
}

// TestSwarmPeers_ExcludesTheLocalNode covers SwarmPeers: the local swarm minus
// this node.
func TestSwarmPeers_ExcludesTheLocalNode(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)
	f.auth.seed(nodeContract(userID, f.nodeID))
	a := f.addSibling()
	b := f.addSibling()

	peers := f.mod.SwarmPeers()

	if len(peers) != 2 || !slicesContainsIdentity(peers, a) || !slicesContainsIdentity(peers, b) {
		t.Fatalf("SwarmPeers() = %v; want [%v %v]", peers, a, b)
	}
}

// TestWasOwned_FreshModule covers the empty ownership history.
func TestWasOwned_FreshModule(t *testing.T) {
	mod := &Module{}

	if mod.WasOwned() {
		t.Fatal("WasOwned() = true on a fresh module; want false")
	}
}

// TestRecordOwnership_WritesTheHistoryOnce covers both recordOwnership
// branches: the first call writes true to the store and the second call writes
// nothing.
func TestRecordOwnership_WritesTheHistoryOnce(t *testing.T) {
	f := newReceiverFixture(t, nil)
	leaf := &contractsLifecycleLeaf{}
	bindContractsLifecycleOwned(t, f.mod, leaf)

	f.mod.recordOwnership()
	f.mod.recordOwnership()

	if n := leaf.sets.Load(); n != uint64(1) {
		t.Errorf("store written %d times; want 1", n)
	}
	if !f.mod.WasOwned() {
		t.Error("WasOwned() = false after recordOwnership; want true")
	}
	stored, _ := leaf.Get(nil, false)
	if owned, ok := (<-stored).(*astral.Bool); !ok || !bool(*owned) {
		t.Errorf("store holds %v; want true", owned)
	}
}

// TestRecordOwnership_KeepsNoHistoryWhenTheStoreRejectsTheWrite covers the
// Set error branch: a rejected write leaves the node never owned.
func TestRecordOwnership_KeepsNoHistoryWhenTheStoreRejectsTheWrite(t *testing.T) {
	f := newReceiverFixture(t, nil)
	leaf := &contractsLifecycleLeaf{failSet: true}
	bindContractsLifecycleOwned(t, f.mod, leaf)

	f.mod.recordOwnership()

	if n := leaf.sets.Load(); n != uint64(1) {
		t.Errorf("store written %d times; want 1", n)
	}
	if f.mod.WasOwned() {
		t.Error("WasOwned() = true after a rejected write; want false")
	}
}
