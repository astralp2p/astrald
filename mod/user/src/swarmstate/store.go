// Package swarmstate keeps SwarmState, the grow-only set of signed entries a
// swarm shares, as one file per entry named by the entry's ID.
//
// note: the package imports only astral-go, so sync and the reactors can
// depend on it while it depends on neither.
package swarmstate

import (
	"bytes"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
)

// MaxEntrySize is the largest canonical encoding of an entry, in bytes.
const MaxEntrySize = 64 << 10

// Files is the folder that holds the set: one folder per kind, and in it one
// file per entry, named by the entry's ID and holding its canonical encoding.
//
// A name is the path of a file relative to the root of the set:
// "<kind>/<entry ID>", where the kind is the entry's object type (Name).
type Files interface {
	// List returns the names of all files in the kind folders.
	List(ctx *astral.Context) ([]string, error)
	// Read returns the content of the named file.
	Read(ctx *astral.Context, name string) ([]byte, error)
	// Write creates the named file and returns the ID of its content. It
	// returns ErrFull when the files have no room left.
	Write(ctx *astral.Context, name string, data []byte) (*astral.ObjectID, error)
}

// Name returns the name of the file that holds the entry obj with the ID id:
// "<object type>/<entry ID>", the name user.follow_swarm_state sends.
//
// why the object type as the folder: a reader of one kind lists one folder,
// and a folder name needs no mapping table. List reads the folders
// Kinds.Names names.
// why user.SwarmStateRef: a follower parses the name with
// user.ParseSwarmStateRef, so the file and the wire share one definition.
// Design: https://wiki.satforge.dev/doc/swarmstate-store-each-entry-under-a-folder-of-its-kind-I6jZytNSdU
func Name(id astral.ObjectID, obj astral.Object) string {
	return (&user.SwarmStateRef{Kind: obj.ObjectType(), ID: &id}).Name()
}

// Verify checks the signatures of an entry. It reads only the entry's own
// bytes, so every node and every restart admit the same set.
type Verify func(obj astral.Object) error

// Store is SwarmState. Entries are only added, never overwritten or removed.
type Store struct {
	files  Files
	kinds  Kinds
	verify Verify
	admit  Admit

	loaded     chan struct{}
	loadedOnce atomic.Bool

	// why: Add holds addMu across Admit and the write, so an entry added twice
	// at once is indexed once, while readers, whom the write path may reach,
	// take only mu.
	addMu sync.Mutex

	// why: one lock keeps the insertion order and the index in step.
	mu      sync.RWMutex
	entries []entry
	byID    map[astral.ObjectID]astral.Object
	// bySubject holds each signed contract under the String of its Subject,
	// and memberships each Membership (user.IsMembership), in insertion
	// order, whoever issued it; see ContractsTo and Memberships.
	bySubject   map[string][]*auth.SignedContract
	memberships []*auth.SignedContract
	hooks       []func(id *astral.ObjectID, obj astral.Object)
	// appliedHooks run after the OnAdded hooks of an entry; see OnApplied.
	appliedHooks []func(id *astral.ObjectID)
	// added is the queue element the next indexed ID fills; see Scan.
	added *sig.Queue[*astral.ObjectID]
	// applying holds, for each indexed entry whose OnAdded hooks have not
	// finished, a channel that closes when they finish; see Await.
	applying map[astral.ObjectID]chan struct{}

	// at returns a channel that receives once the clock passes t.
	//
	// why a field: tests of Await move the clock by hand.
	at func(t time.Time) <-chan time.Time
}

type entry struct {
	id  astral.ObjectID
	obj astral.Object
}

var _ View = (*Store)(nil)

// New returns the store of the set in files, whose entries are of the kinds
// in kinds, checked by verify and admitted by admit.
func New(files Files, kinds Kinds, verify Verify, admit Admit) *Store {
	return &Store{
		files:     files,
		kinds:     kinds,
		verify:    verify,
		admit:     admit,
		loaded:    make(chan struct{}),
		byID:      map[astral.ObjectID]astral.Object{},
		bySubject: map[string][]*auth.SignedContract{},
		added:     &sig.Queue[*astral.ObjectID]{},
		applying:  map[astral.ObjectID]chan struct{}{},
		at:        afterTime,
	}
}

// Add stores obj and returns its ID. Adding an entry the set holds is a no-op.
// A NotYet verdict, or a kind not in the table, returns ErrNotYet; a refusal
// by the entry's own bytes or by Admit returns ErrRejected; a written file
// whose ID is not the entry's returns ErrWrongID; any other error comes from
// Files.
func (s *Store) Add(ctx *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRejected, err)
	}

	stored, err := s.store(ctx, *id, obj)
	switch {
	case err != nil:
		return nil, err
	case stored == nil:
		return id, nil
	}

	s.runHooks(id, stored)
	return id, nil
}

// runHooks runs the OnAdded hooks of the indexed entry obj with the ID id,
// marks them finished, then runs the OnApplied hooks.
//
// why: a hook may read the store or add to it, so hooks run after the
// locks are released.
func (s *Store) runHooks(id *astral.ObjectID, obj astral.Object) {
	for _, fn := range s.addedHooks() {
		fn(id, obj)
	}
	s.applied(*id)
	for _, fn := range s.appliedHooksSnapshot() {
		fn(id)
	}
}

// store checks, admits, writes and indexes obj under addMu. It returns the
// stored copy, or nil when the set already holds id.
func (s *Store) store(ctx *astral.Context, id astral.ObjectID, obj astral.Object) (astral.Object, error) {
	s.addMu.Lock()
	defer s.addMu.Unlock()

	if s.Has(&id) {
		return nil, nil
	}

	data, err := astral.EncodeBytes(obj, astral.Canonical())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRejected, err)
	}
	stored, err := s.check(data)
	if err != nil {
		return nil, err
	}

	switch s.admit(s, stored) {
	case Accept:
	case NotYet:
		return nil, ErrNotYet
	default:
		return nil, ErrRejected
	}

	written, err := s.files.Write(ctx, Name(id, stored), data)
	if err != nil {
		return nil, err
	}
	if written == nil || *written != id {
		// note: the file stays, since nothing is removed; its name does not
		// match its content, so the entry is not in the set.
		return nil, fmt.Errorf("%w: %v, want %v", ErrWrongID, written, id)
	}

	s.index(id, stored)
	return stored, nil
}

// check decodes the entry from its canonical encoding and verifies it. The
// store keeps the decoded copy, so the set holds exactly what was written.
// An entry of a kind not in the table returns ErrNotYet, unverified; any
// other refusal returns ErrRejected.
func (s *Store) check(data []byte) (astral.Object, error) {
	if len(data) > MaxEntrySize {
		return nil, fmt.Errorf("%w: entry has %v bytes, more than %v", ErrRejected, len(data), MaxEntrySize)
	}

	// why: decoding needs the type's blueprint, so an entry of an unknown type,
	// which no node could read back, is refused here.
	obj, _, err := astral.Decode(bytes.NewReader(data), astral.Canonical())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRejected, err)
	}

	// why before verify: Verify reads the signatures through the table, and a
	// node that loads the module owning the kind may admit the entry.
	if !s.kinds.Known(obj.ObjectType()) {
		return nil, fmt.Errorf("%w: kind %v is not in the table", ErrNotYet, obj.ObjectType())
	}
	if err := s.verify(obj); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRejected, err)
	}
	return obj, nil
}

// index adds the entry to the set and marks it applying until its caller
// calls applied. Its callers hold addMu and pass an ID the set lacks.
func (s *Store) index(id astral.ObjectID, obj astral.Object) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, entry{id: id, obj: obj})
	s.byID[id] = obj
	if sc, ok := obj.(*auth.SignedContract); ok && !sc.IsNil() {
		subject := sc.Subject.String()
		s.bySubject[subject] = append(s.bySubject[subject], sc)
		if user.IsMembership(sc.Contract) {
			s.memberships = append(s.memberships, sc)
		}
	}
	s.added = s.added.Push(&id)
	s.applying[id] = make(chan struct{})
}

// applied marks the OnAdded hooks of the entry id as finished.
func (s *Store) applied(id astral.ObjectID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch := s.applying[id]; ch != nil {
		close(ch)
		delete(s.applying, id)
	}
}

func (s *Store) addedHooks() []func(*astral.ObjectID, astral.Object) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hooks
}

// OnAdded registers fn to run after Add stores an entry. fn runs outside the
// locks, may read and add to the store, and must not block.
func (s *Store) OnAdded(fn func(id *astral.ObjectID, obj astral.Object)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hooks = append(s.hooks, fn)
}

func (s *Store) appliedHooksSnapshot() []func(*astral.ObjectID) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.appliedHooks
}

// OnApplied registers fn to run after every OnAdded hook of an entry that Add
// or Rescan indexed has run, once Applying reports false for it. Load fires
// no OnApplied. fn runs outside the locks, may read and add to the store, and
// must not block.
//
// why: a reader that follows the set, such as the user module's member
// events, must not act on an entry before the hooks that apply it, the ban of
// an expulsion or the contract in the auth index, have run.
func (s *Store) OnApplied(fn func(id *astral.ObjectID)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appliedHooks = append(s.appliedHooks, fn)
}

// Applying reports whether the set holds the entry id and its OnAdded hooks
// have not finished: Add or Rescan indexed it and still runs the hooks, or
// Load is indexing it.
func (s *Store) Applying(id *astral.ObjectID) bool {
	if id == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.applying[*id] != nil
}

// subjectContracts returns the signed contracts whose Subject is subject, in
// insertion order; see ContractsTo.
//
// why Clip: the slice shares its array with the index, so an append by the
// caller must copy and not write past its end.
func (s *Store) subjectContracts(subject *astral.Identity) []*auth.SignedContract {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clip(s.bySubject[subject.String()])
}

// membershipList returns every Membership in the set, in insertion order,
// whoever issued it; see EachMembership.
func (s *Store) membershipList() []*auth.SignedContract {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clip(s.memberships)
}

// Has reports whether the set holds the entry with the ID.
func (s *Store) Has(id *astral.ObjectID) bool {
	_, ok := s.Get(id)
	return ok
}

// Get returns the entry with the ID. The caller must not modify it.
func (s *Store) Get(id *astral.ObjectID) (astral.Object, bool) {
	if id == nil {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	obj, ok := s.byID[*id]
	return obj, ok
}

// Head returns the number of entries. It only grows.
func (s *Store) Head() uint64 {
	return uint64(len(s.snapshot()))
}

// Each calls fn for every entry present when Each starts, in insertion
// order, until fn returns false. fn runs outside the locks.
func (s *Store) Each(fn func(id *astral.ObjectID, obj astral.Object) bool) {
	for _, e := range s.snapshot() {
		id := e.id
		if !fn(&id, e.obj) {
			return
		}
	}
}

// Scan streams the IDs of all entries in insertion order once Load has
// indexed Files, then closes unless follow is set. With follow, a nil ID ends
// the snapshot, and the ID of each entry indexed later follows until ctx ends.
//
// note: loaded stays open after a failed Load, so Scan sends nothing until a
// later Load succeeds; the user module retries Load until then
// (loadSwarmFiles).
func (s *Store) Scan(ctx *astral.Context, follow bool) <-chan *astral.ObjectID {
	out := make(chan *astral.ObjectID)

	go func() {
		defer close(out)

		select {
		case <-s.loaded:
		case <-ctx.Done():
			return
		}

		// why one lock: index appends an entry and pushes its ID under the
		// write lock, so each entry is in the snapshot or after the element
		// taken here, never both and never neither.
		s.mu.RLock()
		entries, added := s.entries, s.added
		s.mu.RUnlock()

		for _, e := range entries {
			if sig.Send(ctx, out, &e.id) != nil {
				return
			}
		}
		if !follow || sig.Send(ctx, out, nil) != nil {
			return
		}
		for id := range sig.Subscribe(ctx, added) {
			if sig.Send(ctx, out, id) != nil {
				return
			}
		}
	}()

	return out
}

// why: entries only grow by append, so a copy of the slice header is a stable
// snapshot.
func (s *Store) snapshot() []entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.entries
}
