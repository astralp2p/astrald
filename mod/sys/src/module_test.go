package sys

import (
	"testing"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// TestANodeWithoutServicesStarts: such a node offers no service, and answers the
// ops all the same.
func TestANodeWithoutServicesStarts(t *testing.T) {
	loaded, err := Loader{}.Load(nil, nil, log.New(nil))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	mod := loaded.(*Module)
	if err := mod.Prepare(t.Context()); err != nil {
		t.Fatalf("prepare: %v", err)
	}

	ctx, cancel := astral.NewContext(t.Context()).WithCancel()
	done := make(chan error, 1)
	go func() { done <- mod.Run(ctx) }()
	if _, ok := routeSending(t, mod.OpDevice, localQuery(sysapi.MethodDevice), &astral.EOS{}).answer(t).(*sysapi.DeviceClass); !ok {
		t.Fatal("sys.device answers no device class first")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
}
