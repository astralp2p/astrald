package objects

import (
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/sig"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/objects/mem"
)

// endTrackingWriter counts how a writer was ended.
type endTrackingWriter struct {
	objectsapi.Writer
	commits   atomic.Int32
	discards  atomic.Int32
	commitErr error // when set, Commit fails with it and commits nothing
}

func (w *endTrackingWriter) Commit() (*astral.ObjectID, error) {
	w.commits.Add(1)
	if w.commitErr != nil {
		return nil, w.commitErr
	}
	return w.Writer.Commit()
}

func (w *endTrackingWriter) Discard() error {
	w.discards.Add(1)
	return w.Writer.Discard()
}

// endTrackingRepo hands out endTrackingWriters over an in-memory repository.
type endTrackingRepo struct {
	*mem.Repository
	writers   []*endTrackingWriter
	createErr error // when set, Create fails with it and hands out no writer
	commitErr error // when set, every writer's Commit fails with it
}

func (r *endTrackingRepo) Create(ctx *astral.Context, opts *objectsmod.CreateOpts) (objectsapi.Writer, error) {
	if r.createErr != nil {
		return nil, r.createErr
	}
	w, err := r.Repository.Create(ctx, opts)
	if err != nil {
		return nil, err
	}
	rec := &endTrackingWriter{Writer: w, commitErr: r.commitErr}
	r.writers = append(r.writers, rec)
	return rec, nil
}

var errStoreEncode = errors.New("encode failed")

// failingObject fails to encode, which is the path that left the writer unended.
type failingObject struct{}

// astral:blueprint-ignore
func (failingObject) ObjectType() string                { return "test.objects.failing" }
func (failingObject) WriteTo(io.Writer) (int64, error)  { return 0, errStoreEncode }
func (failingObject) ReadFrom(io.Reader) (int64, error) { return 0, errStoreEncode }

// TestModule_StoreDiscardsTheWriterWhenEncodingFails: a failed encode ends the
// writer, so no reservation and no temp file survive the call.
//
// why a zero Module suffices: Store returns at the encode error, before it
// reaches any field of the module.
func TestModule_StoreDiscardsTheWriterWhenEncodingFails(t *testing.T) {
	repo := &endTrackingRepo{Repository: mem.New("test", 0)}
	mod := &Module{}

	id, err := mod.Store(astral.NewContext(nil), repo, failingObject{})

	if !errors.Is(err, errStoreEncode) {
		t.Fatalf("Store err = %v; want %v", err, errStoreEncode)
	}
	if id != nil {
		t.Errorf("Store returned id %v for a failed encode", id)
	}
	if len(repo.writers) != 1 {
		t.Fatalf("Store created %d writers; want 1", len(repo.writers))
	}
	if got := repo.writers[0].discards.Load(); got != 1 {
		t.Errorf("writer discarded %d times; want 1 — a failed encode left it unended", got)
	}
	if got := repo.writers[0].commits.Load(); got != 0 {
		t.Errorf("writer committed %d times; want 0", got)
	}
	if got := repo.Used(); got != 0 {
		t.Errorf("repository still counts %d bytes after a failed store", got)
	}
}

// TestModule_StoreDiscardAfterCommitIsHarmless: the deferred Discard runs on the
// success path too and must not undo the commit.
//
// why Commit is driven directly: the deferred Discard belongs to the writer,
// so the writer alone shows it.
func TestModule_StoreDiscardAfterCommitIsHarmless(t *testing.T) {
	ctx := astral.NewContext(nil)
	repo := &endTrackingRepo{Repository: mem.New("test", 0)}

	w, err := repo.Create(ctx, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := w.Write([]byte("hello")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	id, err := w.Commit()
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if err := w.Discard(); err != nil {
		t.Fatalf("Discard after Commit: %v", err)
	}

	has, err := repo.Contains(ctx, id)
	if err != nil {
		t.Fatalf("Contains: %v", err)
	}
	if !has {
		t.Error("a Discard after a successful Commit removed the object")
	}
}

// newStoreModule returns a module that Store runs on: a logger and no indexer yet.
func newStoreModule() *Module {
	return &Module{log: log.New(astral.GenerateIdentity())}
}

// TestModule_StoreReturnsTheCreateError: a repository that refuses to open a writer fails the store, and the
// indexers never see the object.
func TestModule_StoreReturnsTheCreateError(t *testing.T) {
	errCreate := errors.New("create refused")
	repo := &endTrackingRepo{Repository: mem.New("test", 0), createErr: errCreate}
	indexer := &recordingIndexer{}
	mod := newStoreModule()
	if err := mod.AddIndexer(indexer); err != nil {
		t.Fatalf("add indexer: %v", err)
	}

	id, err := mod.Store(astral.NewContext(nil), repo, astral.NewString8("x"))

	if !errors.Is(err, errCreate) {
		t.Fatalf("Store err = %v; want %v", err, errCreate)
	}
	if id != nil {
		t.Errorf("Store returned id %v for a failed create", id)
	}
	if got := indexer.added(); len(got) != 0 {
		t.Errorf("indexer was offered %d objects of a store that failed", len(got))
	}
}

// TestModule_StoreReturnsTheCommitError: a failed commit fails the store, ends the writer without a trace in the
// repository, and keeps the object from the indexers.
func TestModule_StoreReturnsTheCommitError(t *testing.T) {
	errCommit := errors.New("commit refused")
	repo := &endTrackingRepo{Repository: mem.New("test", 0), commitErr: errCommit}
	indexer := &recordingIndexer{}
	mod := newStoreModule()
	if err := mod.AddIndexer(indexer); err != nil {
		t.Fatalf("add indexer: %v", err)
	}

	id, err := mod.Store(astral.NewContext(nil), repo, astral.NewString8("x"))

	if !errors.Is(err, errCommit) {
		t.Fatalf("Store err = %v; want %v", err, errCommit)
	}
	if id != nil {
		t.Errorf("Store returned id %v for a failed commit", id)
	}
	if len(repo.writers) != 1 {
		t.Fatalf("Store created %d writers; want 1", len(repo.writers))
	}
	if got := repo.writers[0].discards.Load(); got != 1 {
		t.Errorf("writer discarded %d times; want 1", got)
	}
	if got := repo.Used(); got != 0 {
		t.Errorf("repository still counts %d bytes after a failed commit", got)
	}
	if got := indexer.added(); len(got) != 0 {
		t.Errorf("indexer was offered %d objects of a store that failed", len(got))
	}
}

// storeDescriber is a describer that names no source.
type storeDescriber struct{}

func (storeDescriber) DescribeObject(*astral.Context, *astral.ObjectID) (<-chan *objectsapi.Descriptor, error) {
	return nil, errors.New("unused")
}

// TestContainsSourceIdentity: only a provider that names the source identity counts. A provider without a source
// identity and one whose source identity is invalid are skipped, and neither fails the lookup.
func TestContainsSourceIdentity(t *testing.T) {
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()

	var set sig.Set[objectsapi.Describer]
	for _, d := range []objectsapi.Describer{
		storeDescriber{},
		&ExternalDescriber{id: nil},
		&ExternalDescriber{id: a},
	} {
		if err := set.Add(d); err != nil {
			t.Fatalf("add describer: %v", err)
		}
	}

	if !containsSourceIdentity(&set, a) {
		t.Error("the set holds an external describer of A; want true for A")
	}
	if containsSourceIdentity(&set, b) {
		t.Error("the set holds no describer of B; want false for B")
	}
}

// storeBlueprintOnce registers the test blueprint once per process.
//
// why: the default blueprint registry is process-wide and has no removal call, so a second -count iteration
// registers again and fails; the first result is kept and checked on every iteration.
var (
	storeBlueprintOnce sync.Once
	storeBlueprintID   *astral.ObjectID
	storeBlueprintErr  error
)

const storeBlueprintType = "test.objects.module_register"

// TestModule_RegisterRejectsAnObjectThatIsNoBlueprint: Register takes blueprints only.
func TestModule_RegisterRejectsAnObjectThatIsNoBlueprint(t *testing.T) {
	var mod Module

	id, err := mod.Register(astral.NewString8("x"))

	if !errors.Is(err, astral.ErrBlueprintInvalid) {
		t.Fatalf("Register err = %v; want ErrBlueprintInvalid", err)
	}
	if id != nil {
		t.Errorf("Register returned id %v for an object that is no blueprint", id)
	}
}

// TestModule_RegisterMakesTheBlueprintLookupable: a registered blueprint answers an ID and is found by its type name.
func TestModule_RegisterMakesTheBlueprintLookupable(t *testing.T) {
	var mod Module
	storeBlueprintOnce.Do(func() {
		storeBlueprintID, storeBlueprintErr = mod.Register(astral.NewBlueprint(storeBlueprintType,
			astral.Field{Name: "n", Spec: &astral.PrimitiveSpec{PrimitiveType: "uint32"}},
		))
	})
	if storeBlueprintErr != nil {
		t.Fatalf("Register: %v", storeBlueprintErr)
	}
	if storeBlueprintID == nil || storeBlueprintID.IsZero() {
		t.Fatalf("Register returned no object ID: %v", storeBlueprintID)
	}

	got, err := mod.GetBlueprint(storeBlueprintType)
	if err != nil {
		t.Fatalf("GetBlueprint: %v", err)
	}
	if got.Type.String() != storeBlueprintType || len(got.Fields) != 1 {
		t.Fatalf("GetBlueprint returned %+v; want the registered struct blueprint", got)
	}
}
