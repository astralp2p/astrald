package auth

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// TestQueryOriginMark: a context marked with a local origin, empty or "local", is a local
// query, and a child of it is one too; a context marked with a network or an mcp origin, and an
// unmarked one, are not. The mark leaves the original context as it was, keeps identity and
// zone, and Detach drops it.
func TestQueryOriginMark(t *testing.T) {
	id := astral.GenerateIdentity()
	ctx := astral.NewContext(nil).WithIdentity(id).WithZone(astral.ZoneDevice)

	for origin, local := range map[string]bool{
		"":                   true,
		astral.OriginLocal:   true,
		astral.OriginNetwork: false,
		astral.OriginMCP:     false,
		"web":                false,
	} {
		if got := IsLocalQuery(WithQueryOrigin(ctx, origin)); got != local {
			t.Errorf("a query of origin %q is local: %v; want %v", origin, got, local)
		}
	}
	if IsLocalQuery(ctx) {
		t.Fatal("an unmarked context is a local query")
	}

	marked := WithQueryOrigin(ctx, astral.OriginLocal)
	if IsLocalQuery(ctx) {
		t.Fatal("WithQueryOrigin marked the original context")
	}
	if !marked.Identity().IsEqual(id) || marked.Zone() != astral.ZoneDevice {
		t.Fatalf("the marked context has identity %v and zone %v; want %v and %v", marked.Identity(), marked.Zone(), id, astral.ZoneDevice)
	}
	child, cancel := marked.WithCancel()
	defer cancel()
	if !IsLocalQuery(child) {
		t.Fatal("a child of a marked context lost the mark")
	}
	if IsLocalQuery(marked.Detach()) {
		t.Fatal("a detached context kept the mark")
	}
}
