package gateway

import (
	"context"
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	servicesmod "github.com/astralp2p/astrald/mod/services"
)

// servicesFake is a services module that records what RegisterNative was given.
type servicesFake struct {
	err       error
	names     []string
	evaluator servicesmod.Evaluator
}

func (s *servicesFake) RegisterNative(names []string, e servicesmod.Evaluator) (servicesmod.Registration, error) {
	s.names = names
	s.evaluator = e
	return nil, s.err
}

func TestPrepareRegistersGatewayService(t *testing.T) {
	fake := &servicesFake{}
	mod := &Module{Deps: Deps{Services: fake}}

	if err := mod.Prepare(context.Background()); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if len(fake.names) != 1 || fake.names[0] != "gateway" {
		t.Fatalf("registered names = %v, want [gateway]", fake.names)
	}
	if fake.evaluator != servicesmod.Evaluator(mod) {
		t.Fatal("the module is not the registered evaluator")
	}
}

func TestPrepareReturnsRegisterNativeError(t *testing.T) {
	want := errors.New("name taken")
	mod := &Module{Deps: Deps{Services: &servicesFake{err: want}}}

	if err := mod.Prepare(context.Background()); !errors.Is(err, want) {
		t.Fatalf("Prepare = %v, want %v", err, want)
	}
}

// The offering depends only on whether the node runs as a gateway, not on the
// caller or the service name.
func TestEvaluateOffersGatewayWhenEnabled(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		mod := &Module{}
		mod.config.Gateway.Enabled = enabled

		update := mod.Evaluate(astral.GenerateIdentity(), "gateway")
		if update == nil {
			t.Fatalf("enabled=%v: Evaluate returned nil", enabled)
		}
		if bool(update.Available) != enabled {
			t.Fatalf("enabled=%v: Available = %v", enabled, update.Available)
		}
	}
}
