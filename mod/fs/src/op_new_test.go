package fs

import (
	"bytes"
	"errors"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	fsmod "github.com/astralp2p/astrald/mod/fs"
	"github.com/astralp2p/astrald/mod/objects"
)

// newOpRoute sends one query for op to fn from a fresh local caller with args and answers
// the single object the op wrote once it returned.
//
// note: routeAttach fixes the args, so the persisting paths need this variant.
func newOpRoute(t *testing.T, fn any, op string, args map[string]any) astral.Object {
	t.Helper()

	o, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	returned := make(chan struct{}, 1)
	o.LogFunc = func(*routing.Report) { returned <- struct{}{} }

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	caller := astral.GenerateIdentity()
	w := &answerBuffer{}
	requester, err := o.RouteQuery(ctx, astral.Launch(query.New(caller, caller, op, args)), w)
	if err != nil {
		t.Fatalf("route %v: %v", op, err)
	}
	requester.Close()

	select {
	case <-returned:
	case <-time.After(10 * time.Second):
		t.Fatalf("%v never returned", op)
	}

	objs := w.objects(t)
	if len(objs) != 1 {
		t.Fatalf("%v answered %v; want one object", op, objs)
	}
	return objs[0]
}

// newOpModule is an fs module like newAttachModule, but registering into a memObjects and
// persisting into a memTree. Every repository left registered is removed at cleanup.
func newOpModule(t *testing.T, authority *attachAuth) (*Module, *memObjects) {
	t.Helper()

	mod, _ := newAttachModule(t, authority)
	store := &memObjects{repos: map[string]objects.Repository{}}
	mod.Objects = store
	mod.Tree = &memTree{root: newMemNode(nil, "")}

	t.Cleanup(func() {
		for name := range store.repos {
			store.RemoveRepository(name)
		}
	})
	return mod, store
}

// newOpRefusingObjects refuses every AddRepository with err and keeps what it refused.
type newOpRefusingObjects struct {
	memObjects
	err     error
	refused []objects.Repository
}

func (o *newOpRefusingObjects) AddRepository(_ string, repo objects.Repository) error {
	o.refused = append(o.refused, repo)
	return o.err
}

func newOpIsAck(answer astral.Object) bool {
	_, ok := answer.(*astral.Ack)
	return ok
}

func newOpRequireError(t *testing.T, answer astral.Object, want string) {
	t.Helper()

	msg, ok := answer.(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("answered %v; want an error_message", answer)
	}
	if got := msg.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
}

func newOpRequireNoEntries(t *testing.T, mod *Module) {
	t.Helper()

	if got := treeEntries(t, mod); len(got) != 0 {
		t.Fatalf("want no tree entry, got %v", got)
	}
}

// TestOpNewWatchRefusesRelativePath: a relative path is answered with the path error and
// no repository is registered.
func TestOpNewWatchRefusesRelativePath(t *testing.T) {
	mod, store := newOpModule(t, &attachAuth{verdict: true})

	answer := newOpRoute(t, mod.OpNewWatch, "fs.new_watch", map[string]any{"path": "rel", "name": "w"})

	newOpRequireError(t, answer, fsmod.ErrNotAbsolute.Error())
	if len(store.repos) != 0 {
		t.Fatalf("registered %v; want none", store.repos)
	}
}

// TestOpNewWatchRefusesUnauthorizedCaller: a caller the authority refuses is answered
// not permitted and no repository is registered.
func TestOpNewWatchRefusesUnauthorizedCaller(t *testing.T) {
	mod, store := newOpModule(t, &attachAuth{verdict: false})

	answer := newOpRoute(t, mod.OpNewWatch, "fs.new_watch", map[string]any{"path": t.TempDir(), "name": "w"})

	newOpRequireError(t, answer, authapi.ErrNotPermitted.Error())
	if len(store.repos) != 0 {
		t.Fatalf("registered %v; want none", store.repos)
	}
	newOpRequireNoEntries(t, mod)
}

// TestOpNewWatchReportsAddRepositoryFailure: when the objects module refuses the repository,
// the reply carries its error and nothing is written to the tree.
func TestOpNewWatchReportsAddRepositoryFailure(t *testing.T) {
	mod, _ := newOpModule(t, &attachAuth{verdict: true})
	refusing := &newOpRefusingObjects{err: errors.New("registry closed")}
	mod.Objects = refusing
	t.Cleanup(func() {
		for _, repo := range refusing.refused {
			repo.(objects.AfterRemovedCallback).AfterRemoved("w")
		}
	})

	answer := newOpRoute(t, mod.OpNewWatch, "fs.new_watch", map[string]any{"path": t.TempDir(), "name": "w"})

	newOpRequireError(t, answer, "registry closed")
	newOpRequireNoEntries(t, mod)
}

// TestOpNewWatchPersistsEntry: without temporary the op answers ack and saves the read-only
// entry with the cleaned path and the given label.
func TestOpNewWatchPersistsEntry(t *testing.T) {
	mod, store := newOpModule(t, &attachAuth{verdict: true})
	dir := t.TempDir()

	answer := newOpRoute(t, mod.OpNewWatch, "fs.new_watch", map[string]any{"path": dir + "/.", "name": "w", "label": "Watched"})

	if _, ok := answer.(*astral.Ack); !ok {
		t.Fatalf("answered %v; want an ack", answer)
	}
	if _, ok := store.repos["w"].(*WatchRepository); !ok {
		t.Fatalf("registered %#v; want a watch repository named w", store.repos)
	}
	want := RepoConfig{Label: "Watched", Path: dir}
	if got := treeEntries(t, mod); len(got) != 1 || got["w"] != want {
		t.Fatalf("tree holds %v; want {w: %v}", got, want)
	}
}

// TestOpNewRepoRefusesRelativePath: a relative path is answered with the path error and
// no repository is registered.
func TestOpNewRepoRefusesRelativePath(t *testing.T) {
	mod, store := newOpModule(t, &attachAuth{verdict: true})

	answer := newOpRoute(t, mod.OpNewRepo, "fs.new_repo", map[string]any{"path": "rel", "name": "r"})

	newOpRequireError(t, answer, fsmod.ErrNotAbsolute.Error())
	if len(store.repos) != 0 {
		t.Fatalf("registered %v; want none", store.repos)
	}
}

// TestOpNewRepoRefusesLiveRoot: a second repository at the root of a live one is answered
// with the claim error, and the first stays registered.
func TestOpNewRepoRefusesLiveRoot(t *testing.T) {
	mod, store := newOpModule(t, &attachAuth{verdict: true})
	dir := t.TempDir()

	first := newOpRoute(t, mod.OpNewRepo, "fs.new_repo", map[string]any{"path": dir, "name": "one", "temporary": "true"})
	second := newOpRoute(t, mod.OpNewRepo, "fs.new_repo", map[string]any{"path": dir, "name": "two", "temporary": "true"})

	if _, ok := first.(*astral.Ack); !ok {
		t.Fatalf("first answered %v; want an ack", first)
	}
	msg, ok := second.(*astral.ErrorMessage)
	if !ok || !bytes.Contains([]byte(msg.Error()), []byte("is the root of live repository")) {
		t.Fatalf("second answered %v; want the live root error", second)
	}
	if len(store.repos) != 1 || store.repos["one"] == nil {
		t.Fatalf("registered %v; want only one", store.repos)
	}
}

// TestOpNewRepoPersistsEntry: without temporary the op answers ack and saves a writable
// entry; an omitted label is saved as the name.
func TestOpNewRepoPersistsEntry(t *testing.T) {
	mod, store := newOpModule(t, &attachAuth{verdict: true})
	photos, notes := t.TempDir(), t.TempDir()

	for _, args := range []map[string]any{
		{"path": photos, "name": "photos", "label": "Photos"},
		{"path": notes, "name": "notes"},
	} {
		if answer := newOpRoute(t, mod.OpNewRepo, "fs.new_repo", args); !newOpIsAck(answer) {
			t.Fatalf("answered %v; want an ack", answer)
		}
	}

	if _, ok := store.repos["photos"].(*Repository); !ok {
		t.Fatalf("registered %#v; want a repository named photos", store.repos)
	}
	want := map[string]RepoConfig{
		"photos": {Label: "Photos", Path: photos, Writable: true},
		"notes":  {Label: "notes", Path: notes, Writable: true},
	}
	got := treeEntries(t, mod)
	if len(got) != len(want) || got["photos"] != want["photos"] || got["notes"] != want["notes"] {
		t.Fatalf("tree holds %v; want %v", got, want)
	}
}

// TestOpNewRepoTemporaryWritesNoEntry: with temporary the repository is registered and the
// tree stays empty.
func TestOpNewRepoTemporaryWritesNoEntry(t *testing.T) {
	mod, store := newOpModule(t, &attachAuth{verdict: true})

	answer := newOpRoute(t, mod.OpNewRepo, "fs.new_repo", map[string]any{"path": t.TempDir(), "name": "t", "temporary": "true"})

	if _, ok := answer.(*astral.Ack); !ok {
		t.Fatalf("answered %v; want an ack", answer)
	}
	if store.repos["t"] == nil {
		t.Fatalf("registered %v; want t", store.repos)
	}
	newOpRequireNoEntries(t, mod)
}

// TestOpNewRepoUnsavableNameRollsBack: a name the tree cannot hold is answered with the save
// error and the repository is removed again.
func TestOpNewRepoUnsavableNameRollsBack(t *testing.T) {
	mod, store := newOpModule(t, &attachAuth{verdict: true})

	answer := newOpRoute(t, mod.OpNewRepo, "fs.new_repo", map[string]any{"path": t.TempDir(), "name": "a/b"})

	newOpRequireError(t, answer, errInvalidRepoName.Error())
	if len(store.repos) != 0 {
		t.Fatalf("registered %v; want the repository removed", store.repos)
	}
}
