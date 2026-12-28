package sys

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// TestANodeWithoutServicesStarts: Run must not reach a provider that does not
// exist.
func TestANodeWithoutServicesStarts(t *testing.T) {
	mod := &Module{log: log.New(nil)}
	if err := mod.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if err := mod.Run(astral.NewContext(t.Context())); err != nil {
		t.Fatalf("run: %v", err)
	}
}
