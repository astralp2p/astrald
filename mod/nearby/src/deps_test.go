package nearby

import (
	"errors"
	"testing"

	nearbyapi "github.com/astralp2p/astral-go/api/nearby"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	nearbymod "github.com/astralp2p/astrald/mod/nearby"
)

// failingCreateNode is a tree.Node over an in-memory tree whose Create fails for the
// node named failName, at any depth.
type failingCreateNode struct {
	inner    *memNode
	failName string
	err      error
}

var _ tree.Node = &failingCreateNode{}

func (n *failingCreateNode) wrap(sub tree.Node) tree.Node {
	return &failingCreateNode{inner: sub.(*memNode), failName: n.failName, err: n.err}
}

func (n *failingCreateNode) Get(ctx *astral.Context, follow bool) (<-chan astral.Object, error) {
	return n.inner.Get(ctx, follow)
}

func (n *failingCreateNode) Set(ctx *astral.Context, object astral.Object) error {
	return n.inner.Set(ctx, object)
}

func (n *failingCreateNode) Delete(ctx *astral.Context) error { return n.inner.Delete(ctx) }

func (n *failingCreateNode) Sub(ctx *astral.Context) (map[string]tree.Node, error) {
	subs, err := n.inner.Sub(ctx)
	if err != nil {
		return nil, err
	}
	for name, sub := range subs {
		subs[name] = n.wrap(sub)
	}
	return subs, nil
}

func (n *failingCreateNode) Create(ctx *astral.Context, name string) (tree.Node, error) {
	if name == n.failName {
		return nil, n.err
	}
	sub, err := n.inner.Create(ctx, name)
	if err != nil {
		return nil, err
	}
	return n.wrap(sub), nil
}

// bindSettings returns the error of the tree when it cannot create the mode node, or the
// silent_listen node.
func TestBindSettingsReturnsATreeCreateError(t *testing.T) {
	errCreate := errors.New("create refused")
	cases := []struct {
		name     string
		failName string
	}{
		{"mode", "mode"},
		{"silent_listen", "silent_listen"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, astral.GenerateIdentity())
			root := &failingCreateNode{inner: newMemNode(), failName: tc.failName, err: errCreate}

			if err := h.mod.bindSettings(astral.NewContext(nil), root); !errors.Is(err, errCreate) {
				t.Fatalf("bindSettings() = %v; want %v", err, errCreate)
			}
		})
	}
}

// A mode above Stealth in the config, which validate would have refused, fails the sync
// and leaves the stored mode as it was.
func TestSyncConfigRefusesAnInvalidModeAndKeepsTheStoredOne(t *testing.T) {
	h := newHarness(t, astral.GenerateIdentity())
	root := newMemNode()
	ctx := astral.NewContext(nil)
	_ = root.at(t, modePath).Set(ctx, modePtr(nearbyapi.ModeVisible))

	h.mod.config.Mode = modePtr(3)
	if err := h.mod.bindSettings(ctx, root); !errors.Is(err, nearbymod.ErrInvalidMode) {
		t.Fatalf("bindSettings() = %v; want %v", err, nearbymod.ErrInvalidMode)
	}

	if got := h.mod.Mode(); got != nearbyapi.ModeVisible {
		t.Fatalf("Mode() = %v; want the stored %v", got, nearbyapi.ModeVisible)
	}
	if m, ok := root.at(t, modePath).value.(*nearbyapi.Mode); !ok || *m != nearbyapi.ModeVisible {
		t.Fatalf("tree %v holds %v; want %v", modePath, root.at(t, modePath).value, nearbyapi.ModeVisible)
	}
}
