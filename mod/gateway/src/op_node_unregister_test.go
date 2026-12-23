package gateway

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// A caller without a registration gets an error_message naming it.
func TestOpNodeUnregisterAnswersNotRegistered(t *testing.T) {
	mod := &Module{log: log.New(astral.GenerateIdentity())}

	w := newRecordingWriter()
	if err := route(t, mod.OpNodeUnregister, astral.GenerateIdentity(), "gateway.node_unregister", w); err != nil {
		t.Fatalf("gateway.node_unregister was refused: %v", err)
	}

	if got := w.refusal(t); got != "node not registered" {
		t.Errorf("error_message: got %q, want %q", got, "node not registered")
	}
}
