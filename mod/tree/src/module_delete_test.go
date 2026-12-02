package tree

import (
	"context"
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
)

// newModuleDeleteTree returns an in-memory tree that stores a string8 at each path.
func newModuleDeleteTree(t *testing.T, paths ...string) (*Module, *astral.Context) {
	t.Helper()

	mod := newConfigureNodeStateTree(t, &recordingAuth{verdict: true})
	ctx := astral.NewContext(context.Background())
	for _, path := range paths {
		value := astral.String8(path)
		if err := mod.Set(ctx, path, &value); err != nil {
			t.Fatalf("Set(%s): %v", path, err)
		}
	}

	return mod, ctx
}

// Delete of a path no node holds returns the lookup error and removes nothing.
func TestModuleDeleteMissingPath(t *testing.T) {
	mod, ctx := newModuleDeleteTree(t, "/keep")

	_, want := tree.Query(ctx, mod.Root(), "/missing", false)
	if want == nil {
		t.Fatal("Query(/missing) succeeded; want not found")
	}

	err := mod.Delete(ctx, "/missing")
	if err == nil || err.Error() != want.Error() {
		t.Errorf("Delete(/missing) err = %v; want %v", err, want)
	}
	if n := countRows(t, mod); n != 1 {
		t.Errorf("Delete(/missing) left %d nodes; want 1", n)
	}
}

// Delete of a node with a subnode returns tree.ErrNodeHasSubnodes and keeps both nodes.
func TestModuleDeleteNodeWithSubnodes(t *testing.T) {
	mod, ctx := newModuleDeleteTree(t, "/a/b")

	if err := mod.Delete(ctx, "/a"); !errors.Is(err, tree.ErrNodeHasSubnodes) {
		t.Errorf("Delete(/a) err = %v; want %v", err, tree.ErrNodeHasSubnodes)
	}
	if n := countRows(t, mod); n != 2 {
		t.Errorf("Delete(/a) left %d nodes; want 2", n)
	}

	got, err := mod.Get(ctx, "/a/b")
	if err != nil {
		t.Fatalf("Get(/a/b) after refused delete: %v", err)
	}
	if s, ok := got.(*astral.String8); !ok || string(*s) != "/a/b" {
		t.Errorf("Get(/a/b) = %v; want /a/b", got)
	}
}

// Delete of a leaf removes its node and keeps the parent.
func TestModuleDeleteLeaf(t *testing.T) {
	mod, ctx := newModuleDeleteTree(t, "/a/b")

	if err := mod.Delete(ctx, "/a/b"); err != nil {
		t.Fatalf("Delete(/a/b): %v", err)
	}
	if n := countRows(t, mod); n != 1 {
		t.Errorf("Delete(/a/b) left %d nodes; want 1", n)
	}
	if _, err := tree.Query(ctx, mod.Root(), "/a/b", false); err == nil {
		t.Error("Query(/a/b) after Delete succeeded; want not found")
	}
}
