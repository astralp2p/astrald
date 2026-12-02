package core

import (
	"context"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/resources"
)

// runNewNode creates a node over memory resources holding config as node.yaml.
// note: Node.Run replaces the process-wide lib/astrald default client; the
// cleanup restores it.
func runNewNode(t *testing.T, config string) *Node {
	t.Helper()
	prev := astrald.Default()
	t.Cleanup(func() { astrald.SetDefault(prev) })

	res := resources.NewMemResources()
	if err := res.Write("node.yaml", []byte(config)); err != nil {
		t.Fatal(err)
	}
	node, err := NewNode(astral.GenerateIdentity(), res)
	if err != nil {
		t.Fatalf("NewNode: %v", err)
	}
	node.log.SetFilter(func(*log.Entry) bool { return false })
	return node
}

// runWithin runs node and fails the test when Run does not return in time.
// why no early-return check: core/modules.go:52 documents that Modules.Run
// blocks until the context ends, while runModules returns once every module
// returns; the conflict is open on the ticket, so no test pins either side.
func runWithin(t *testing.T, node *Node) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- node.Run(ctx) }()

	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("Node.Run did not return")
		return nil
	}
}

func TestNodeRunWithoutModulesReturnsNil(t *testing.T) {
	node := runNewNode(t, "modules: []\n")

	if err := runWithin(t, node); err != nil {
		t.Fatalf("Node.Run error = %v, want nil", err)
	}
	if node.StartedAt().IsZero() {
		t.Error("StartedAt() is zero after Run")
	}
	adapter, ok := astrald.Default().Router.(*routerAdapter)
	if !ok || adapter.Router != astral.Router(node) {
		t.Errorf("default lib/astrald client routes through %v, want the node", astrald.Default().Router)
	}
}

func TestNodeRunReturnsModuleLoadError(t *testing.T) {
	const name = "core-test-run-unregistered"
	if _, found := modules.Get(name); found {
		t.Fatalf("module %q is registered", name)
	}
	node := runNewNode(t, "modules: ["+name+"]\n")

	err := runWithin(t, node)
	if want := "module manager: load " + name + ": module not found"; err == nil || err.Error() != want {
		t.Fatalf("Node.Run error = %v, want %q", err, want)
	}
}
