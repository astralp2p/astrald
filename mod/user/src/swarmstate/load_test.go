package swarmstate

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
)

// put writes a file directly, as a root caller of the VFS can.
func (f *memFiles) put(name string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data[name] = data
}

func (f *memFiles) remove(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.data, name)
}

// orderedFiles lists names in a fixed order when names is set, and fails the
// listing with listErr when it is set.
type orderedFiles struct {
	*memFiles
	names   []string
	listErr error
}

func (f *orderedFiles) List(ctx *astral.Context) ([]string, error) {
	switch {
	case f.listErr != nil:
		return nil, f.listErr
	case f.names != nil:
		return f.names, nil
	}
	return f.memFiles.List(ctx)
}

func canonical(t *testing.T, obj astral.Object) []byte {
	t.Helper()
	data, err := astral.EncodeBytes(obj, astral.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// putEntry writes obj directly under its ID and returns the ID.
func putEntry(t *testing.T, files *memFiles, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id := mustID(t, obj)
	files.put(id.String(), canonical(t, obj))
	return id
}

// loadStore loads a new store over files and records its hooks.
func loadStore(t *testing.T, files Files, admit Admit) (*Store, *added) {
	t.Helper()
	s := New(files, verifyContract, admit)
	hooks := &added{}
	s.OnAdded(hooks.hook)
	if err := s.Load(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	return s, hooks
}

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestLoadRebuildsIndexAndHeadAfterRestart(t *testing.T) {
	before, files, _ := newStore(acceptAll)
	ctx := astral.NewContext(nil)
	for range 3 {
		if _, err := before.Add(ctx, signedContract(t, newKey(), newKey(), 1)); err != nil {
			t.Fatal(err)
		}
	}

	after := New(files, verifyContract, acceptAll)
	if isClosed(after.Loaded()) {
		t.Fatal("Loaded closed before Load")
	}
	if err := after.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if !isClosed(after.Loaded()) {
		t.Fatal("Loaded open after Load")
	}

	if after.Head() != before.Head() {
		t.Errorf("head %v, want %v", after.Head(), before.Head())
	}
	for _, id := range before.IDs() {
		obj, ok := after.Get(id)
		if !ok || *mustID(t, obj) != *id {
			t.Errorf("Get(%v) = %v, %v after restart", id, obj, ok)
		}
	}
}

func TestLoadSkipsNameMismatch(t *testing.T) {
	files := newMemFiles()
	good := putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	moved := signedContract(t, newKey(), newKey(), 1)
	other := mustID(t, signedContract(t, newKey(), newKey(), 1))
	files.put(other.String(), canonical(t, moved))
	files.put("entry", canonical(t, moved))

	s, _ := loadStore(t, files, acceptAll)

	if s.Head() != 1 || !s.Has(good) {
		t.Errorf("head %v, has good %v; want 1, true", s.Head(), s.Has(good))
	}
	if s.Has(mustID(t, moved)) || s.Has(other) {
		t.Errorf("a file not named by its entry's ID was indexed")
	}
}

func TestLoadSkipsRefusedFile(t *testing.T) {
	files := newMemFiles()
	good := putEntry(t, files, signedContract(t, newKey(), newKey(), 1))

	forged := signedContract(t, newKey(), newKey(), 1)
	forged.IssuerSig = signedContract(t, newKey(), newKey(), 1).IssuerSig
	refused := []*astral.ObjectID{
		putEntry(t, files, forged),
		putEntry(t, files, signedContract(t, newKey(), newKey(), 320)),
		putEntry(t, files, astral.NewUnparsedObject("swarmstate.test.unknown", []byte("payload"))),
	}
	rejected := putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	orphan := putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	refused = append(refused, rejected, orphan)

	s, _ := loadStore(t, files, func(_ View, obj astral.Object) Verdict {
		switch *mustID(t, obj) {
		case *rejected:
			return Reject
		case *orphan:
			return NotYet
		}
		return Accept
	})

	if s.Head() != 1 || !s.Has(good) {
		t.Errorf("head %v, has good %v; want 1, true", s.Head(), s.Has(good))
	}
	for i, id := range refused {
		if s.Has(id) {
			t.Errorf("refused file %v indexed", i)
		}
	}
}

// restsOn admits an entry only when the entry it rests on is in the set.
func restsOn(t *testing.T, anchors map[astral.ObjectID]*astral.ObjectID) Admit {
	return func(set View, obj astral.Object) Verdict {
		anchor, ok := anchors[*mustID(t, obj)]
		if !ok {
			return Accept
		}
		if _, ok := set.Get(anchor); !ok {
			return NotYet
		}
		return Accept
	}
}

func TestLoadResolvesAnchorAfterEntryInThreePasses(t *testing.T) {
	files := newMemFiles()
	var chain []*astral.ObjectID
	anchors := map[astral.ObjectID]*astral.ObjectID{}
	for i := range 4 {
		id := putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
		if i > 0 {
			anchors[*id] = chain[i-1]
		}
		chain = append(chain, id)
	}
	a, b, c, d := chain[0], chain[1], chain[2], chain[3]

	// why: each entry is listed before the entry it rests on, so every pass
	// admits one level.
	listed := &orderedFiles{memFiles: files, names: []string{c.String(), b.String(), a.String()}}
	s, _ := loadStore(t, listed, restsOn(t, anchors))

	ids := s.IDs()
	if len(ids) != 3 || *ids[0] != *a || *ids[1] != *b || *ids[2] != *c {
		t.Errorf("IDs() = %v, want %v", ids, chain[:3])
	}

	// note: a fourth level needs a fourth pass, so Load leaves it out and the
	// next Rescan admits it.
	listed.names = []string{d.String(), c.String(), b.String(), a.String()}
	s, hooks := loadStore(t, listed, restsOn(t, anchors))
	if s.Head() != 3 || s.Has(d) {
		t.Errorf("head %v, has fourth level %v; want 3, false", s.Head(), s.Has(d))
	}
	if err := s.Rescan(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	if s.Head() != 4 || !s.Has(d) || hooks.count() != 1 {
		t.Errorf("after Rescan: head %v, has fourth level %v, hooks %v; want 4, true, 1",
			s.Head(), s.Has(d), hooks.count())
	}
}

func TestLoadFiresNoHooks(t *testing.T) {
	files := newMemFiles()
	for range 3 {
		putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	}

	s, hooks := loadStore(t, files, acceptAll)

	if s.Head() != 3 || hooks.count() != 0 {
		t.Errorf("head %v, hooks %v; want 3, 0", s.Head(), hooks.count())
	}
}

func TestLoadedStaysOpenUntilLoadSucceeds(t *testing.T) {
	files := &orderedFiles{memFiles: newMemFiles(), listErr: errors.New("test: list failed")}
	putEntry(t, files.memFiles, signedContract(t, newKey(), newKey(), 1))
	s := New(files, verifyContract, acceptAll)

	if err := s.Load(astral.NewContext(nil)); !errors.Is(err, files.listErr) {
		t.Errorf("err = %v, want %v", err, files.listErr)
	}
	files.listErr = nil
	ended, cancel := astral.NewContext(nil).WithCancel()
	cancel()
	if err := s.Load(ended); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want %v", err, context.Canceled)
	}
	if isClosed(s.Loaded()) {
		t.Fatal("Loaded closed after a failed Load")
	}

	for range 2 {
		if err := s.Load(astral.NewContext(nil)); err != nil {
			t.Fatal(err)
		}
	}
	if !isClosed(s.Loaded()) || s.Head() != 1 {
		t.Errorf("loaded %v, head %v; want true, 1", isClosed(s.Loaded()), s.Head())
	}
}

func TestRescanPicksUpDirectWrite(t *testing.T) {
	files := newMemFiles()
	putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	s, hooks := loadStore(t, files, acceptAll)
	ctx := astral.NewContext(nil)

	direct := putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	forged := signedContract(t, newKey(), newKey(), 1)
	forged.SubjectSig = forged.IssuerSig
	bad := putEntry(t, files, forged)

	for range 2 {
		if err := s.Rescan(ctx); err != nil {
			t.Fatal(err)
		}
	}

	if s.Head() != 2 || !s.Has(direct) || s.Has(bad) {
		t.Errorf("head %v, has direct %v, has forged %v; want 2, true, false", s.Head(), s.Has(direct), s.Has(bad))
	}
	if hooks.count() != 1 || hooks.ids[0] != *direct {
		t.Errorf("hooks fired for %v, want once for %v", hooks.ids, direct)
	}
	if files.writes != 0 {
		t.Errorf("Rescan wrote %v files", files.writes)
	}
}

// why: a peer relaying as the user is a VFS root caller and can delete a file.
// Rescan forgets the entry, so sync pulls it back and Add writes it again.
func TestRescanForgetsFileRemovedFromDisk(t *testing.T) {
	files := newMemFiles()
	objs := map[astral.ObjectID]astral.Object{}
	for range 3 {
		sc := signedContract(t, newKey(), newKey(), 1)
		objs[*putEntry(t, files, sc)] = sc
	}
	s, hooks := loadStore(t, files, acceptAll)
	ctx := astral.NewContext(nil)
	before := s.IDs()
	gone := before[1]

	// why: the snapshot Each iterates must survive a Rescan that forgets an
	// entry it has not reached yet.
	var seen []*astral.ObjectID
	s.Each(func(id *astral.ObjectID, _ astral.Object) bool {
		if len(seen) == 0 {
			files.remove(gone.String())
			if err := s.Rescan(ctx); err != nil {
				t.Fatal(err)
			}
		}
		seen = append(seen, id)
		return true
	})
	if fmt.Sprint(seen) != fmt.Sprint(before) {
		t.Errorf("Each saw %v across a Rescan, want %v", seen, before)
	}

	after := s.IDs()
	if s.Head() != 2 || s.Has(gone) || len(after) != 2 || *after[0] != *before[0] || *after[1] != *before[2] {
		t.Errorf("head %v, has removed %v, IDs %v; want 2, false, %v without %v", s.Head(), s.Has(gone), after, before, gone)
	}

	if _, err := s.Add(ctx, objs[*gone]); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Read(ctx, gone.String()); err != nil {
		t.Errorf("file not written back: %v", err)
	}
	if s.Head() != 3 || !s.Has(gone) || hooks.count() != 1 {
		t.Errorf("after Add: head %v, has %v, hooks %v; want 3, true, 1", s.Head(), s.Has(gone), hooks.count())
	}
}

// TestRescanWithNothingGoneKeepsEntries fails if a Rescan that forgets nothing
// replaces the entry slice.
func TestRescanWithNothingGoneKeepsEntries(t *testing.T) {
	files := newMemFiles()
	for range 3 {
		putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	}
	s, _ := loadStore(t, files, acceptAll)
	before := s.snapshot()

	if err := s.Rescan(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	after := s.snapshot()
	if len(before) != 3 || len(after) != 3 {
		t.Fatalf("entries %v before and %v after Rescan, want 3", len(before), len(after))
	}
	if &after[0] != &before[0] {
		t.Error("Rescan with nothing gone replaced the entry slice")
	}
}

// racingFiles runs during once, inside List, after it takes the listing.
type racingFiles struct {
	*memFiles
	during func()
}

func (f *racingFiles) List(ctx *astral.Context) ([]string, error) {
	names, err := f.memFiles.List(ctx)
	if during := f.during; during != nil {
		f.during = nil
		during()
	}
	return names, err
}

// TestRescanDuringAddForgetsNothing fails if an Add can write and index
// between Rescan's listing and its comparison with the index.
func TestRescanDuringAddForgetsNothing(t *testing.T) {
	files := &racingFiles{memFiles: newMemFiles()}
	s, _ := loadStore(t, files, acceptAll)
	ctx := astral.NewContext(nil)
	sc := signedContract(t, newKey(), newKey(), 1)

	done := make(chan error, 1)
	files.during = func() {
		go func() {
			_, err := s.Add(ctx, sc)
			done <- err
		}()
		// why: the wait gives an unblocked Add the time to write and index.
		select {
		case err := <-done:
			done <- err
		case <-time.After(100 * time.Millisecond):
		}
	}
	if err := s.Rescan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if !s.Has(mustID(t, sc)) || s.Head() != 1 {
		t.Errorf("has %v, head %v after an Add during Rescan; want true, 1", s.Has(mustID(t, sc)), s.Head())
	}
}
