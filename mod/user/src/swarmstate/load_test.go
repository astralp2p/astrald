package swarmstate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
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

// putEntry writes obj directly under its name, its kind folder and ID, and
// returns the ID.
func putEntry(t *testing.T, files *memFiles, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id := mustID(t, obj)
	files.put(Name(*id, obj), canonical(t, obj))
	return id
}

// loadStore loads a new store over files and records its hooks.
func loadStore(t *testing.T, files Files, admit Admit) (*Store, *added) {
	t.Helper()
	s := New(files, testKinds(), verifyContract, admit)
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

	after := New(files, testKinds(), verifyContract, acceptAll)
	if isClosed(after.loaded) {
		t.Fatal("loaded closed before Load")
	}
	if err := after.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if !isClosed(after.loaded) {
		t.Fatal("loaded open after Load")
	}

	if after.Head() != before.Head() {
		t.Errorf("head %v, want %v", after.Head(), before.Head())
	}
	for _, id := range idsOf(before) {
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
	files.put(Name(*other, moved), canonical(t, moved))
	files.put("entry", canonical(t, moved))
	files.put(mustID(t, moved).String(), canonical(t, moved))
	files.put("mod.user.signed_approval/"+mustID(t, moved).String(), canonical(t, moved))

	s, _ := loadStore(t, files, acceptAll)

	if s.Head() != 1 || !s.Has(good) {
		t.Errorf("head %v, has good %v; want 1, true", s.Head(), s.Has(good))
	}
	if s.Has(mustID(t, moved)) || s.Has(other) {
		t.Errorf("a file not named by its entry's kind and ID was indexed")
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

func TestLoadResolvesAnchorAfterEntryInFivePasses(t *testing.T) {
	files := newMemFiles()
	var chain []*astral.ObjectID
	anchors := map[astral.ObjectID]*astral.ObjectID{}
	for i := range loadPasses + 1 {
		id := putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
		if i > 0 {
			anchors[*id] = chain[i-1]
		}
		chain = append(chain, id)
	}
	name := func(id *astral.ObjectID) string {
		return Name(*id, &auth.SignedContract{})
	}
	// reversed lists the names of the first n entries of the chain, each
	// before the entry it rests on.
	reversed := func(n int) (names []string) {
		for i := n - 1; i >= 0; i-- {
			names = append(names, name(chain[i]))
		}
		return names
	}

	// why: each entry is listed before the entry it rests on, so every pass
	// admits one level: a Membership, a ManageSwarmAction contract of the
	// user, then three management links of holders (c9_grant).
	listed := &orderedFiles{memFiles: files, names: reversed(loadPasses)}
	s, _ := loadStore(t, listed, restsOn(t, anchors))

	ids := idsOf(s)
	if len(ids) != loadPasses {
		t.Fatalf("ids = %v, want %v", ids, chain[:loadPasses])
	}
	for i, id := range ids {
		if *id != *chain[i] {
			t.Errorf("ids = %v, want %v", ids, chain[:loadPasses])
			break
		}
	}

	// note: a sixth level needs a sixth pass, so Load leaves it out and the
	// next Rescan admits it.
	last := chain[loadPasses]
	listed.names = reversed(loadPasses + 1)
	s, hooks := loadStore(t, listed, restsOn(t, anchors))
	if s.Head() != loadPasses || s.Has(last) {
		t.Errorf("head %v, has sixth level %v; want %v, false", s.Head(), s.Has(last), loadPasses)
	}
	if err := s.Rescan(astral.NewContext(nil)); err != nil {
		t.Fatal(err)
	}
	if s.Head() != loadPasses+1 || !s.Has(last) || hooks.count() != 1 {
		t.Errorf("after Rescan: head %v, has sixth level %v, hooks %v; want %v, true, 1",
			s.Head(), s.Has(last), hooks.count(), loadPasses+1)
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
	s := New(files, testKinds(), verifyContract, acceptAll)

	if err := s.Load(astral.NewContext(nil)); !errors.Is(err, files.listErr) {
		t.Errorf("err = %v, want %v", err, files.listErr)
	}
	files.listErr = nil
	ended, cancel := astral.NewContext(nil).WithCancel()
	cancel()
	if err := s.Load(ended); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want %v", err, context.Canceled)
	}
	if isClosed(s.loaded) {
		t.Fatal("loaded closed after a failed Load")
	}

	for range 2 {
		if err := s.Load(astral.NewContext(nil)); err != nil {
			t.Fatal(err)
		}
	}
	if !isClosed(s.loaded) || s.Head() != 1 {
		t.Errorf("loaded %v, head %v; want true, 1", isClosed(s.loaded), s.Head())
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

// TestRescanWritesBackFileRemovedFromDisk: a VFS root caller, the user, the
// node or a Privileged node, can delete a file. Rescan writes it back from the
// index and keeps the entry in its place, without hooks; a failed write leaves
// the entry and is tried again at the next Rescan.
func TestRescanWritesBackFileRemovedFromDisk(t *testing.T) {
	files := newMemFiles()
	for range 3 {
		putEntry(t, files, signedContract(t, newKey(), newKey(), 1))
	}
	s, hooks := loadStore(t, files, acceptAll)
	ctx := astral.NewContext(nil)
	before := idsOf(s)
	gone := before[1]
	obj, _ := s.Get(gone)
	goneName := Name(*gone, obj)
	stored := files.snapshot()[goneName]

	files.remove(goneName)
	files.failErr = ErrFull
	if err := s.Rescan(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Read(ctx, goneName); err == nil || !s.Has(gone) {
		t.Errorf("after a failed write: file read error %v, has %v; want an error, true", err, s.Has(gone))
	}

	files.failErr = nil
	for range 2 {
		if err := s.Rescan(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := files.Read(ctx, goneName); err != nil || !bytes.Equal(data, stored) {
		t.Errorf("file of the removed entry after Rescan: %x, %v; want %x", data, err, stored)
	}
	if after := idsOf(s); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("IDs %v after Rescan, want %v", after, before)
	}
	if files.writes != 1 || hooks.count() != 0 {
		t.Errorf("writes %v, hooks %v; want 1, 0", files.writes, hooks.count())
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

// TestRescanDuringAddWritesNothingBack fails if an Add can write and index
// between Rescan's listing and its read of the index.
func TestRescanDuringAddWritesNothingBack(t *testing.T) {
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

	if !s.Has(mustID(t, sc)) || s.Head() != 1 || files.writes != 1 {
		t.Errorf("has %v, head %v, writes %v after an Add during Rescan; want true, 1, 1",
			s.Has(mustID(t, sc)), s.Head(), files.writes)
	}
}
