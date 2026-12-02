package mcp

import (
	"testing"

	"github.com/astralp2p/astral-go/api/messaging"
)

// note: a negative max_children asks for no replies past the default, and
// reaches the request as 0 rather than as a wrapped sixteen-bit value.
func TestReadRequestOfClampsANegativeMaxChildrenToZero(t *testing.T) {
	req, err := readRequestOf(readMessagesIn{MaxChildren: -3})
	if err != nil {
		t.Fatalf("readRequestOf: %v", err)
	}

	if req.MaxChildren != 0 {
		t.Fatalf("max_children reached the request as %v, want 0", req.MaxChildren)
	}
}

// note: a max_children past the module's bound reaches the request clamped to
// it; 500 fits sixteen bits, so this is the bound and not the wire width.
func TestReadRequestOfClampsMaxChildrenToTheModuleBound(t *testing.T) {
	req, err := readRequestOf(readMessagesIn{MaxChildren: 500})
	if err != nil {
		t.Fatalf("readRequestOf: %v", err)
	}

	if req.MaxChildren != messaging.MaxChildren {
		t.Fatalf("max_children reached the request as %v, want %v", req.MaxChildren, messaging.MaxChildren)
	}
}

// note: a ref naming a box other than inbox or outbox refuses the whole read
// before any request is built.
func TestReadRequestOfRefusesABoxThatIsNotInboxOrOutbox(t *testing.T) {
	id := messaging.NewMessageID()

	req, err := readRequestOf(readMessagesIn{IDs: []messageRefIn{{Box: "trash", ID: id.String()}}})

	if err == nil || err.Error() != "box is inbox or outbox, not trash" {
		t.Fatalf("error %v, want the box refusal", err)
	}
	if req != nil {
		t.Fatalf("a refused read built request %+v", req)
	}
}
