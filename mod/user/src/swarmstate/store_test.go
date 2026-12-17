package swarmstate

import (
	"bytes"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
)

// memFiles is an in-memory Files. It counts writes and the writes that hit
// an existing name; wrongID makes Write answer a different ID, and a non-nil
// failErr makes Write fail with it and store nothing.
type memFiles struct {
	mu         sync.Mutex
	data       map[string][]byte
	writes     int
	overwrites int
	wrongID    bool
	failErr    error
}

func newMemFiles() *memFiles { return &memFiles{data: map[string][]byte{}} }

func (f *memFiles) List(*astral.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var names []string
	for name := range f.data {
		names = append(names, name)
	}
	return names, nil
}

func (f *memFiles) Read(_ *astral.Context, name string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.data[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return data, nil
}

func (f *memFiles) Write(_ *astral.Context, name string, data []byte) (*astral.ObjectID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failErr != nil {
		return nil, f.failErr
	}
	f.writes++
	if _, ok := f.data[name]; ok {
		f.overwrites++
	}
	f.data[name] = bytes.Clone(data)
	if f.wrongID {
		data = append(bytes.Clone(data), 0)
	}
	return astral.Resolve(bytes.NewReader(data))
}

func (f *memFiles) snapshot() map[string][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string][]byte{}
	for name, data := range f.data {
		out[name] = bytes.Clone(data)
	}
	return out
}

// key is a secp256k1 identity that signs contracts.
type key struct {
	priv *crypto.PrivateKey
	id   *astral.Identity
}

func newKey() key {
	priv := secp256k1api.New()
	return key{priv: priv, id: secp256k1api.Identity(secp256k1api.PublicKey(priv))}
}

// testAction is long, so a few hundred permits pass 64 KiB.
var testAction = astral.String8("mod.test." + strings.Repeat("x", 200))

// signedContract returns a contract from issuer to subject with n permits,
// signed by both.
func signedContract(t *testing.T, issuer, subject key, n int) *auth.SignedContract {
	t.Helper()
	c := &auth.Contract{
		Issuer:    issuer.id,
		Subject:   subject.id,
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}
	for range n {
		c.Permits = append(c.Permits, &auth.Permit{Action: testAction})
	}
	sc := &auth.SignedContract{Contract: c}
	var err error
	if sc.IssuerSig, err = secp256k1mod.SignASN1(issuer.priv, sc.SignableHash()); err != nil {
		t.Fatal(err)
	}
	if sc.SubjectSig, err = secp256k1mod.SignASN1(subject.priv, sc.SignableHash()); err != nil {
		t.Fatal(err)
	}
	return sc
}

// verifyContract checks both signatures of a contract, as the auth module does.
func verifyContract(obj astral.Object) error {
	sc, ok := obj.(*auth.SignedContract)
	if !ok {
		return fmt.Errorf("not a contract: %T", obj)
	}
	err := secp256k1mod.VerifyASN1(secp256k1api.FromIdentity(sc.Issuer), sc.SignableHash(), sc.IssuerSig)
	if err != nil {
		return err
	}
	return secp256k1mod.VerifyASN1(secp256k1api.FromIdentity(sc.Subject), sc.SignableHash(), sc.SubjectSig)
}

func acceptAll(View, astral.Object) Verdict { return Accept }

// added records every OnAdded call.
type added struct {
	mu  sync.Mutex
	ids []astral.ObjectID
}

func (a *added) hook(id *astral.ObjectID, _ astral.Object) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ids = append(a.ids, *id)
}

func (a *added) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.ids)
}

func newStore(admit Admit) (*Store, *memFiles, *added) {
	files := newMemFiles()
	s := New(files, testKinds(), verifyContract, admit)
	hooks := &added{}
	s.OnAdded(hooks.hook)
	return s, files, hooks
}

func mustID(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAddStoresOnceSecondIsNoop(t *testing.T) {
	s, files, hooks := newStore(acceptAll)
	ctx := astral.NewContext(nil)
	sc := signedContract(t, newKey(), newKey(), 1)

	first, err := s.Add(ctx, sc)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Add(ctx, sc)
	if err != nil {
		t.Fatal(err)
	}

	if *first != *second || *first != *mustID(t, sc) {
		t.Errorf("ids %v and %v, want %v", first, second, mustID(t, sc))
	}
	if files.writes != 1 || hooks.count() != 1 || s.Head() != 1 {
		t.Errorf("writes %v, hooks %v, head %v; want 1, 1, 1", files.writes, hooks.count(), s.Head())
	}
	got, ok := s.Get(first)
	if !ok || *mustID(t, got) != *first {
		t.Errorf("Get(%v) = %v, %v", first, got, ok)
	}
	data, err := files.Read(ctx, Name(*first, sc))
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := astral.Resolve(bytes.NewReader(data)); *id != *first {
		t.Errorf("file %v holds %v", first, id)
	}
}

// idsOf returns the IDs of the entries of s in insertion order.
func idsOf(s *Store) []*astral.ObjectID {
	var ids []*astral.ObjectID
	s.Each(func(id *astral.ObjectID, _ astral.Object) bool {
		ids = append(ids, id)
		return true
	})
	return ids
}

// assertNothingStored fails unless the store and its files are empty and no
// hook ran.
func assertNothingStored(t *testing.T, s *Store, files *memFiles, hooks *added) {
	t.Helper()
	if s.Head() != 0 || files.writes != 0 || hooks.count() != 0 {
		t.Errorf("head %v, writes %v, hooks %v; want all 0", s.Head(), files.writes, hooks.count())
	}
}

func TestAddRefusesUnknownKind(t *testing.T) {
	s, files, hooks := newStore(acceptAll)
	obj := astral.NewUnparsedObject("swarmstate.test.unknown", []byte("payload"))

	_, err := s.Add(astral.NewContext(nil), obj)
	if !errors.Is(err, ErrRejected) || !errors.Is(err, astral.ErrBlueprintNotFound) {
		t.Errorf("err = %v, want %v and %v", err, ErrRejected, astral.ErrBlueprintNotFound)
	}
	assertNothingStored(t, s, files, hooks)
}

func TestAddRefusesOver64KiB(t *testing.T) {
	issuer, subject := newKey(), newKey()
	small := signedContract(t, issuer, subject, 1)
	big := signedContract(t, issuer, subject, 320)
	if data, _ := astral.EncodeBytes(big, astral.Canonical()); len(data) <= MaxEntrySize {
		t.Fatalf("big contract has %v bytes, want more than %v", len(data), MaxEntrySize)
	}
	if err := verifyContract(big); err != nil {
		t.Fatal(err)
	}

	admitted := 0
	s, files, hooks := newStore(func(View, astral.Object) Verdict {
		admitted++
		return Accept
	})
	_, err := s.Add(astral.NewContext(nil), big)
	if !errors.Is(err, ErrRejected) || admitted != 0 {
		t.Errorf("err = %v after %v admits, want %v before any", err, admitted, ErrRejected)
	}
	assertNothingStored(t, s, files, hooks)

	if _, err = s.Add(astral.NewContext(nil), small); err != nil {
		t.Errorf("small contract: %v", err)
	}
}

func TestAddRefusesBadSignature(t *testing.T) {
	s, files, hooks := newStore(acceptAll)
	sc := signedContract(t, newKey(), newKey(), 1)
	sc.IssuerSig = signedContract(t, newKey(), newKey(), 1).IssuerSig

	if _, err := s.Add(astral.NewContext(nil), sc); !errors.Is(err, ErrRejected) {
		t.Errorf("err = %v, want %v", err, ErrRejected)
	}
	assertNothingStored(t, s, files, hooks)
}

func TestAddNotYetStoresNothing(t *testing.T) {
	issuer := newKey()
	anchor := signedContract(t, issuer, newKey(), 1)
	anchorID := mustID(t, anchor)
	dependent := signedContract(t, issuer, newKey(), 1)

	// why: the dependent entry rests on the anchor, so its verdict moves from
	// NotYet to Accept once the anchor is in the set.
	s, files, hooks := newStore(func(set View, obj astral.Object) Verdict {
		if *mustID(t, obj) == *anchorID {
			return Accept
		}
		if _, ok := set.Get(anchorID); !ok {
			return NotYet
		}
		return Accept
	})
	ctx := astral.NewContext(nil)

	if _, err := s.Add(ctx, dependent); !errors.Is(err, ErrNotYet) {
		t.Fatalf("err = %v, want %v", err, ErrNotYet)
	}
	assertNothingStored(t, s, files, hooks)

	for _, obj := range []astral.Object{anchor, dependent} {
		if _, err := s.Add(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	if s.Head() != 2 || hooks.count() != 2 {
		t.Errorf("head %v, hooks %v; want 2, 2", s.Head(), hooks.count())
	}
}

func TestAddRejectStoresNothing(t *testing.T) {
	s, files, hooks := newStore(func(View, astral.Object) Verdict { return Reject })

	_, err := s.Add(astral.NewContext(nil), signedContract(t, newKey(), newKey(), 1))
	if !errors.Is(err, ErrRejected) {
		t.Errorf("err = %v, want %v", err, ErrRejected)
	}
	assertNothingStored(t, s, files, hooks)
}

func TestAddRequiresWriteToReturnSameID(t *testing.T) {
	s, files, hooks := newStore(acceptAll)
	files.wrongID = true
	sc := signedContract(t, newKey(), newKey(), 1)

	_, err := s.Add(astral.NewContext(nil), sc)
	if !errors.Is(err, ErrWrongID) {
		t.Errorf("err = %v, want %v", err, ErrWrongID)
	}
	if s.Has(mustID(t, sc)) || s.Head() != 0 || hooks.count() != 0 {
		t.Errorf("entry indexed after a write answered a different id")
	}
}

// why: the puller caches a Reject for the session but backs off on any other
// error, so a Files error must reach it unwrapped and leave nothing behind.
func TestAddWriteErrorIsNeitherRejectedNorNotYet(t *testing.T) {
	s, files, hooks := newStore(acceptAll)
	ctx := astral.NewContext(nil)
	errFull := errors.New("test: files full")
	files.failErr = errFull
	sc := signedContract(t, newKey(), newKey(), 1)

	_, err := s.Add(ctx, sc)
	if !errors.Is(err, errFull) || errors.Is(err, ErrRejected) || errors.Is(err, ErrNotYet) {
		t.Errorf("err = %v, want %v and neither %v nor %v", err, errFull, ErrRejected, ErrNotYet)
	}
	if s.Has(mustID(t, sc)) {
		t.Errorf("entry indexed after a failed write")
	}
	assertNothingStored(t, s, files, hooks)

	files.failErr = nil
	id, err := s.Add(ctx, sc)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Has(id) || s.Head() != 1 || hooks.count() != 1 || files.writes != 1 {
		t.Errorf("retry: has %v, head %v, hooks %v, writes %v; want true, 1, 1, 1",
			s.Has(id), s.Head(), hooks.count(), files.writes)
	}
}

func TestHookRunsOutsideLocks(t *testing.T) {
	s, _, _ := newStore(acceptAll)
	ctx := astral.NewContext(nil)
	first := signedContract(t, newKey(), newKey(), 1)
	follow := signedContract(t, newKey(), newKey(), 1)
	followID := mustID(t, follow)

	// why: the hook reads the store and adds a follow-up entry, which takes
	// both locks again.
	var seen []bool
	s.OnAdded(func(id *astral.ObjectID, _ astral.Object) {
		seen = append(seen, s.Has(id))
		if *id == *followID {
			return
		}
		if _, err := s.Add(ctx, follow); err != nil {
			t.Error(err)
		}
	})

	done := make(chan error, 1)
	go func() {
		_, err := s.Add(ctx, first)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Add did not return: a hook that reads or adds deadlocks")
	}

	if len(seen) != 2 || !seen[0] || !seen[1] || s.Head() != 2 {
		t.Errorf("hook saw Has = %v, head %v; want [true true], 2", seen, s.Head())
	}
}

func TestNothingOverwrittenOrRemoved(t *testing.T) {
	s, files, _ := newStore(acceptAll)
	ctx := astral.NewContext(nil)
	a := signedContract(t, newKey(), newKey(), 1)
	b := signedContract(t, newKey(), newKey(), 1)

	if _, err := s.Add(ctx, a); err != nil {
		t.Fatal(err)
	}
	before := files.snapshot()

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, obj := range []astral.Object{a, b} {
				if _, err := s.Add(ctx, obj); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()

	after := files.snapshot()
	if files.overwrites != 0 || files.writes != 2 || len(after) != 2 {
		t.Errorf("overwrites %v, writes %v, files %v; want 0, 2, 2", files.overwrites, files.writes, len(after))
	}
	for name, data := range before {
		if !bytes.Equal(after[name], data) {
			t.Errorf("file %v changed", name)
		}
	}
	if s.Head() != 2 {
		t.Errorf("head %v, want 2", s.Head())
	}
}

func TestHeadIsEntryCount(t *testing.T) {
	s, _, _ := newStore(acceptAll)
	ctx := astral.NewContext(nil)

	var want []astral.ObjectID
	for range 3 {
		sc := signedContract(t, newKey(), newKey(), 1)
		id, err := s.Add(ctx, sc)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = s.Add(ctx, sc)
		want = append(want, *id)
		if s.Head() != uint64(len(want)) {
			t.Errorf("head %v, want %v", s.Head(), len(want))
		}
	}

	ids := idsOf(s)
	if len(ids) != len(want) {
		t.Fatalf("the set has %v ids, want %v", len(ids), len(want))
	}
	for i, id := range ids {
		if *id != want[i] {
			t.Errorf("IDs()[%v] = %v, want %v in insertion order", i, id, want[i])
		}
	}
}

// TestStoreImportsOnlyAstralGo fails when a non-test file of the package
// imports anything but the standard library and astral-go.
//
// note: the scan reads direct imports only; neither astral-go nor the
// standard library imports astrald, so the direct imports bound the deps.
func TestStoreImportsOnlyAstralGo(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	scanned := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		scanned++
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if !allowedImport(path) {
				t.Errorf("%v imports %v", name, path)
			}
		}
	}
	if scanned == 0 {
		t.Fatal("no source files scanned")
	}
}

// allowedImport reports whether path is in the standard library, whose first
// element has no dot, or in astral-go.
func allowedImport(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".") ||
		path == "github.com/astralp2p/astral-go" ||
		strings.HasPrefix(path, "github.com/astralp2p/astral-go/")
}
