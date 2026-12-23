package objects

import (
	"errors"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/objects/mem"
)

// recordingIndexer keeps every object it is offered and answers with err.
type recordingIndexer struct {
	err error

	mu    sync.Mutex
	asked []astral.Object
}

func (i *recordingIndexer) AddToIndex(object astral.Object) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.asked = append(i.asked, object)
	return i.err
}

func (i *recordingIndexer) added() []astral.Object {
	i.mu.Lock()
	defer i.mu.Unlock()
	return append([]astral.Object(nil), i.asked...)
}

// TestAddIndexer_RejectsNil: a nil indexer is an error, and the module keeps no indexer for it.
func TestAddIndexer_RejectsNil(t *testing.T) {
	mod := &Module{}

	if err := mod.AddIndexer(nil); err == nil {
		t.Fatal("AddIndexer(nil) = nil; want an error")
	}
	if got := mod.indexers.Count(); got != 0 {
		t.Fatalf("module holds %d indexers after AddIndexer(nil); want 0", got)
	}
}

// TestIndex_OffersTheObjectToEveryIndexer: an indexer that does not take the type, and one that fails, do not keep
// the others from the object.
func TestIndex_OffersTheObjectToEveryIndexer(t *testing.T) {
	mod := &Module{log: log.New(astral.GenerateIdentity())}
	unexpected := &recordingIndexer{err: &astral.ErrUnexpectedObject{}}
	failing := &recordingIndexer{err: errors.New("boom")}
	ok := &recordingIndexer{}
	for _, indexer := range []*recordingIndexer{unexpected, failing, ok} {
		if err := mod.AddIndexer(indexer); err != nil {
			t.Fatalf("add indexer: %v", err)
		}
	}
	object := astral.NewString8("x")

	mod.index(object)

	for name, indexer := range map[string]*recordingIndexer{"unexpected": unexpected, "failing": failing, "ok": ok} {
		got := indexer.added()
		if len(got) != 1 || got[0] != astral.Object(object) {
			t.Errorf("%v indexer was offered %v; want the object once", name, got)
		}
	}
}

// TestStore_IndexesTheStoredObjectOnce: a store that committed answers the object ID after the indexers got the
// object, once.
func TestStore_IndexesTheStoredObjectOnce(t *testing.T) {
	ctx := astral.NewContext(nil)
	repo := mem.New("test", 0)
	indexer := &recordingIndexer{}
	mod := newStoreModule()
	if err := mod.AddIndexer(indexer); err != nil {
		t.Fatalf("add indexer: %v", err)
	}
	object := astral.NewString8("x")

	id, err := mod.Store(ctx, repo, object)
	if err != nil {
		t.Fatalf("Store: %v", err)
	}

	got := indexer.added()
	if len(got) != 1 || got[0] != astral.Object(object) {
		t.Fatalf("indexer was offered %v; want the stored object once", got)
	}
	has, err := repo.Contains(ctx, id)
	if err != nil {
		t.Fatalf("Contains: %v", err)
	}
	if !has {
		t.Errorf("repository does not hold the stored object %v", id)
	}
}
