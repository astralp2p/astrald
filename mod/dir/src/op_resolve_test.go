package dir

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

func opResolveIdentity(t *testing.T, mod *Module, name string) *astral.Identity {
	t.Helper()

	answer := receiveFirst(t, mod.OpResolve, "dir.resolve?identity="+name)
	id, ok := answer.(*astral.Identity)
	if !ok {
		t.Fatalf("dir.resolve?identity=%s answered %T (%v); want an identity", name, answer, answer)
	}
	return id
}

func TestOpResolveLocalnode(t *testing.T) {
	mod, nodeID := newResolveDir(t)

	if got := opResolveIdentity(t, mod, "localnode"); !got.IsEqual(nodeID) {
		t.Fatalf("dir.resolve?identity=localnode answered %v; want the node identity %v", got, nodeID)
	}
}

func TestOpResolveAlias(t *testing.T) {
	mod, _ := newResolveDir(t)
	bob := astral.GenerateIdentity()
	mustSetAlias(t, mod, bob, "bob")

	if got := opResolveIdentity(t, mod, "bob"); !got.IsEqual(bob) {
		t.Fatalf("dir.resolve?identity=bob answered %v; want the aliased identity %v", got, bob)
	}
}

func TestOpResolveUnknownName(t *testing.T) {
	mod, _ := newResolveDir(t)

	answer := receiveFirst(t, mod.OpResolve, "dir.resolve?identity=nobody")

	msg, ok := answer.(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("dir.resolve?identity=nobody answered %T (%v); want an error_message", answer, answer)
	}
	if got, want := msg.Error(), "unknown identity: nobody"; got != want {
		t.Fatalf("dir.resolve?identity=nobody answered error %q; want %q", got, want)
	}
}
