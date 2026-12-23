package nat

import (
	"errors"
	"slices"
	"testing"

	"github.com/astralp2p/astrald/mod/nat"
	servicesmod "github.com/astralp2p/astrald/mod/services"
)

// registrationCounter is a servicesmod.Registration that counts Changed calls.
type registrationCounter struct {
	changed int
}

func (r *registrationCounter) Changed() { r.changed++ }
func (r *registrationCounter) Close()   {}

// nativeRegistrar is a servicesmod.Module that answers RegisterNative with a
// fixed registration or error and keeps what it was asked to register.
//
// why: the embedded nil interface satisfies servicesmod.Module without
// implementing it; RegisterNative is the only method Prepare may call.
type nativeRegistrar struct {
	servicesmod.Module
	reg *registrationCounter
	err error

	names     []string
	evaluator servicesmod.Evaluator
}

func (m *nativeRegistrar) RegisterNative(names []string, e servicesmod.Evaluator) (servicesmod.Registration, error) {
	m.names, m.evaluator = names, e
	if m.err != nil {
		return nil, m.err
	}
	return m.reg, nil
}

func TestPrepareFailureLeavesNoRegistration(t *testing.T) {
	errX := errors.New("x")
	mod := &Module{Deps: Deps{Services: &nativeRegistrar{err: errX}}}

	if err := mod.Prepare(t.Context()); !errors.Is(err, errX) {
		t.Fatalf("Prepare() = %v; want %v", err, errX)
	}
	if mod.services != nil {
		t.Fatalf("services = %v; want nil after a failed registration", mod.services)
	}
}

func TestPrepareRegistersTheNatServiceNatively(t *testing.T) {
	reg := &registrationCounter{}
	registrar := &nativeRegistrar{reg: reg}
	mod := &Module{Deps: Deps{Services: registrar}}

	if err := mod.Prepare(t.Context()); err != nil {
		t.Fatalf("Prepare() = %v; want nil", err)
	}
	if want := []string{nat.ModuleName}; !slices.Equal(registrar.names, want) {
		t.Errorf("registered names %v; want %v", registrar.names, want)
	}
	if registrar.evaluator != servicesmod.Evaluator(mod) {
		t.Errorf("evaluator is %v; want the module itself", registrar.evaluator)
	}
	if mod.services != servicesmod.Registration(reg) {
		t.Fatalf("services = %v; want the registration the module returned", mod.services)
	}

	mod.SetEnabled(true)
	if reg.changed != 1 {
		t.Errorf("Changed called %d times after enabling; want 1", reg.changed)
	}
}
