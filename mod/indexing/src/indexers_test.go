package indexing

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/indexing"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
)

var errBoom = errors.New("boom")

// failingNode is a tree.Node over an inner node that fails on demand.
//
// note: sub-nodes it hands out are wrapped with setErr = childSetErr and no other failure.
type failingNode struct {
	tree.Node
	subErr      error
	createErr   error
	setErr      error
	childSetErr error

	// onCreate runs when Create is called and createErr is set, before the error returns.
	onCreate func()
}

func (n *failingNode) wrap(node tree.Node) tree.Node {
	return &failingNode{Node: node, setErr: n.childSetErr}
}

func (n *failingNode) Sub(ctx *astral.Context) (map[string]tree.Node, error) {
	if n.subErr != nil {
		return nil, n.subErr
	}

	subs, err := n.Node.Sub(ctx)
	if err != nil {
		return nil, err
	}
	for name, sub := range subs {
		subs[name] = n.wrap(sub)
	}
	return subs, nil
}

func (n *failingNode) Create(ctx *astral.Context, name string) (tree.Node, error) {
	if n.createErr != nil {
		if n.onCreate != nil {
			n.onCreate()
		}
		return nil, n.createErr
	}

	sub, err := n.Node.Create(ctx, name)
	if err != nil {
		return nil, err
	}
	return n.wrap(sub), nil
}

func (n *failingNode) Set(ctx *astral.Context, object astral.Object) error {
	if n.setErr != nil {
		return n.setErr
	}
	return n.Node.Set(ctx, object)
}

func indexersTestContext(t *testing.T) *astral.Context {
	t.Helper()

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	t.Cleanup(cancel)
	return ctx
}

// TestRegisterIndexerLosingTheCreateRaceAnswersByOwner: Create reports the name taken after
// the first Sub missed it, so the registration the winner wrote decides the answer.
func TestRegisterIndexerLosingTheCreateRaceAnswersByOwner(t *testing.T) {
	ctx := indexersTestContext(t)
	winner := astral.GenerateIdentity()
	other := astral.GenerateIdentity()

	for _, tc := range []struct {
		name    string
		caller  *astral.Identity
		wantErr error
		wantN   bool
	}{
		{name: "another identity", caller: other, wantErr: indexing.ErrIndexerNameTaken},
		{name: "the winner", caller: winner, wantN: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backing := newMemNode(nil, "")
			var wantNonce astral.Nonce
			racing := &failingNode{
				Node:      backing,
				createErr: tree.ErrAlreadyExists,
				onCreate: func() {
					var err error
					wantNonce, err = (&Module{indexers: backing}).RegisterIndexer(ctx, winner, "search")
					if err != nil {
						t.Errorf("seed the winning registration: %v", err)
					}
				},
			}
			mod := &Module{indexers: racing}

			nonce, err := mod.RegisterIndexer(ctx, tc.caller, "search")

			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || nonce != 0 {
					t.Fatalf("RegisterIndexer: got %v, %v; want 0, %v", nonce, err, tc.wantErr)
				}
				return
			}
			if err != nil || nonce != wantNonce || nonce == 0 {
				t.Fatalf("RegisterIndexer: got %v, %v; want the winner's nonce %v", nonce, err, wantNonce)
			}
		})
	}
}

func TestRegisterIndexerLostRaceWithoutARegistrationReportsAlreadyExists(t *testing.T) {
	ctx := indexersTestContext(t)
	backing := newMemNode(nil, "")
	mod := &Module{indexers: &failingNode{Node: backing, createErr: tree.ErrAlreadyExists}}

	nonce, err := mod.RegisterIndexer(ctx, astral.GenerateIdentity(), "search")

	if !errors.Is(err, tree.ErrAlreadyExists) || nonce != 0 {
		t.Fatalf("RegisterIndexer: got %v, %v; want 0, %v", nonce, err, tree.ErrAlreadyExists)
	}
}

func TestRegisterIndexerReturnsTreeFailures(t *testing.T) {
	ctx := indexersTestContext(t)
	owner := astral.GenerateIdentity()

	for _, tc := range []struct {
		name string
		node *failingNode
	}{
		{name: "Sub", node: &failingNode{Node: newMemNode(nil, ""), subErr: errBoom}},
		{name: "Create", node: &failingNode{Node: newMemNode(nil, ""), createErr: errBoom}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := &Module{indexers: tc.node}

			nonce, err := mod.RegisterIndexer(ctx, owner, "search")

			if !errors.Is(err, errBoom) || nonce != 0 {
				t.Fatalf("RegisterIndexer: got %v, %v; want 0, %v", nonce, err, errBoom)
			}
		})
	}
}

func TestWriteRegistrationFailedOwnerWriteLeavesNoNonce(t *testing.T) {
	ctx := indexersTestContext(t)
	backing := newMemNode(nil, "")
	node := &failingNode{Node: backing, childSetErr: errBoom}

	nonce, err := writeRegistration(ctx, node, astral.GenerateIdentity())

	if !errors.Is(err, errBoom) || nonce != 0 {
		t.Fatalf("writeRegistration: got %v, %v; want 0, %v", nonce, err, errBoom)
	}
	if _, ok := backing.value.(*astral.Nil); !ok {
		t.Fatalf("registration node holds %T; want no nonce", backing.value)
	}
}

// TestWriteRegistrationFailedNonceWriteStillNamesTheOwner: the owner is stored before the nonce.
func TestWriteRegistrationFailedNonceWriteStillNamesTheOwner(t *testing.T) {
	ctx := indexersTestContext(t)
	backing := newMemNode(nil, "")
	node := &failingNode{Node: backing, setErr: errBoom}
	owner := astral.GenerateIdentity()

	nonce, err := writeRegistration(ctx, node, owner)

	if !errors.Is(err, errBoom) || nonce != 0 {
		t.Fatalf("writeRegistration: got %v, %v; want 0, %v", nonce, err, errBoom)
	}
	got, err := loadOwner(ctx, backing)
	if err != nil || got == nil || !got.IsEqual(owner) {
		t.Fatalf("loadOwner: got %v, %v; want %v", got, err, owner)
	}
}

func TestUnregisterIndexerUnknownNonceLeavesRegistrations(t *testing.T) {
	ctx := indexersTestContext(t)
	root := newMemNode(nil, "")
	mod := &Module{indexers: root}
	nonce, err := mod.RegisterIndexer(ctx, astral.GenerateIdentity(), "search")
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	err = mod.UnregisterIndexer(ctx, nonce+1)

	if !errors.Is(err, indexing.ErrIndexNotFound) {
		t.Fatalf("UnregisterIndexer: got %v, want %v", err, indexing.ErrIndexNotFound)
	}
	idxer, err := mod.findIndexerByNonce(ctx, nonce)
	if err != nil || idxer == nil {
		t.Fatalf("registration after the refused unregister: %v, %v; want it kept", idxer, err)
	}
}

// pickFixture is a module syncing the repos in syncing, with one registered indexer.
func pickFixture(t *testing.T, syncing ...string) (*Module, *indexerHandle) {
	t.Helper()

	ctx := indexersTestContext(t)
	mod := &Module{indexers: newMemNode(nil, ""), db: testChangelogDB(t)}
	for _, name := range syncing {
		mod.syncing.Set(name, func() {})
	}
	if _, err := mod.RegisterIndexer(ctx, astral.GenerateIdentity(), "search"); err != nil {
		t.Fatalf("register: %v", err)
	}
	idxer, err := mod.findIndexerByName(ctx, "search")
	if err != nil || idxer == nil {
		t.Fatalf("find the registration: %v, %v", idxer, err)
	}
	return mod, idxer
}

func TestPickNextChangeSelectsTheRepoWithAnUnackedChange(t *testing.T) {
	ctx := indexersTestContext(t)
	mod, idxer := pickFixture(t, "a", "b")
	object := changelogID(t, "x")
	mustAdd(t, mod.db, "b", object)

	repo, change, err := mod.pickNextChange(ctx, idxer)

	if err != nil || repo != "b" || change == nil {
		t.Fatalf("pickNextChange: got %q, %v, %v; want \"b\", a change, nil", repo, change, err)
	}
	if change.Version != 1 || change.ObjectID == nil || *change.ObjectID != *object || !change.Exist {
		t.Fatalf("change: got version %d id %v exist %v; want version 1 id %v exist true",
			change.Version, change.ObjectID, change.Exist, object)
	}
}

func TestPickNextChangeAnswersNothingOnceEveryCursorIsCaughtUp(t *testing.T) {
	ctx := indexersTestContext(t)
	mod, idxer := pickFixture(t, "a", "b")
	mustAdd(t, mod.db, "a", changelogID(t, "x"))
	mustAdd(t, mod.db, "b", changelogID(t, "y"))
	for _, repo := range []string{"a", "b"} {
		if err := idxer.setState(ctx, repo, 1); err != nil {
			t.Fatalf("ack %q: %v", repo, err)
		}
	}

	repo, change, err := mod.pickNextChange(ctx, idxer)

	if err != nil || repo != "" || change != nil {
		t.Fatalf("pickNextChange: got %q, %v, %v; want \"\", nil, nil", repo, change, err)
	}
}

func TestPickNextChangeReturnsACursorReadFailure(t *testing.T) {
	ctx := indexersTestContext(t)
	mod, idxer := pickFixture(t, "a")
	idxer.node = &failingNode{Node: idxer.node, subErr: errBoom}

	repo, change, err := mod.pickNextChange(ctx, idxer)

	if !errors.Is(err, errBoom) || repo != "" || change != nil {
		t.Fatalf("pickNextChange: got %q, %v, %v; want \"\", nil, %v", repo, change, err, errBoom)
	}
}
