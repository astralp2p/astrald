package mobile

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	servicesmod "github.com/astralp2p/astrald/mod/services"
)

type fakeServices struct {
	names []string
	eval  servicesmod.Evaluator
	reg   *fakeRegistration
	err   error
}

func (f *fakeServices) RegisterNative(names []string, e servicesmod.Evaluator) (servicesmod.Registration, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.names, f.eval = names, e
	f.reg = &fakeRegistration{}
	return f.reg, nil
}

// note: fakeRegistration counts the calls it receives.
type fakeRegistration struct {
	changed int
	closed  int
}

func (r *fakeRegistration) Changed() { r.changed++ }
func (r *fakeRegistration) Close()   { r.closed++ }

type playerEvaluator struct{ offered string }

func (p playerEvaluator) Available(caller, _ string) bool { return caller != p.offered }
func (playerEvaluator) Operations(string) string          { return "player.play, player.pause" }

func TestRegisterServiceAdvertisesThroughTheServicesModule(t *testing.T) {
	refused := astral.GenerateIdentity()
	mod := &fakeServices{}
	reg, err := registerService(mod, "player", playerEvaluator{offered: refused.String()})
	if err != nil || reg == nil {
		t.Fatalf("register: %v", err)
	}
	if len(mod.names) != 1 || mod.names[0] != "player" {
		t.Fatalf("registered %v; want player", mod.names)
	}

	u := mod.eval.Evaluate(astral.GenerateIdentity(), "player")
	if u == nil || !bool(u.Available) || u.Info == nil {
		t.Fatalf("offering %+v; want available with info", u)
	}
	ops, ok := u.Info.Objects()[0].(*services.OperationsList)
	if !ok || len(ops.Operations) != 2 || ops.Operations[1] != "player.pause" {
		t.Fatalf("operations %+v; want player.play and player.pause", u.Info.Objects())
	}

	if u := mod.eval.Evaluate(refused, "player"); u != nil {
		t.Fatalf("offered %+v to a caller the evaluator refuses", u)
	}
}

func TestRegisterServiceRejectsInvalidInput(t *testing.T) {
	if _, err := registerService(&fakeServices{}, "a,,b", playerEvaluator{}); err == nil {
		t.Fatal("accepted an invalid name list")
	}
	if _, err := registerService(&fakeServices{}, "player", nil); err == nil {
		t.Fatal("accepted a nil evaluator")
	}
	if _, err := NewNode().RegisterService("player", playerEvaluator{}); err == nil {
		t.Fatal("registered on a node that is not running")
	}
}

// GrantServiceDiscovery writes no grant and always answers an error.
func TestGrantServiceDiscoveryIsRemoved(t *testing.T) {
	if err := NewNode().GrantServiceDiscovery(astral.GenerateIdentity().String(), "contacts-backend"); err == nil {
		t.Fatal("GrantServiceDiscovery answered no error")
	}
}

func TestServiceRegistrationChanged(t *testing.T) {
	mod := &fakeServices{}
	reg, err := registerService(mod, "player", playerEvaluator{})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	reg.Changed()

	if mod.reg.changed != 1 || mod.reg.closed != 0 {
		t.Fatalf("registration saw %d Changed and %d Close calls, want 1 and 0", mod.reg.changed, mod.reg.closed)
	}
}

func TestServiceRegistrationClose(t *testing.T) {
	mod := &fakeServices{}
	reg, err := registerService(mod, "player", playerEvaluator{})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	reg.Close()

	if mod.reg.closed != 1 || mod.reg.changed != 0 {
		t.Fatalf("registration saw %d Close and %d Changed calls, want 1 and 0", mod.reg.closed, mod.reg.changed)
	}
}

func TestRegisterServiceRegisterNativeError(t *testing.T) {
	errX := errors.New("register failed")

	reg, err := registerService(&fakeServices{err: errX}, "player", playerEvaluator{})
	if reg != nil || !errors.Is(err, errX) {
		t.Fatalf("registerService() = (%v, %v), want (nil, %v)", reg, err, errX)
	}
}

func TestRegisterServiceModuleUnavailable(t *testing.T) {
	n := nodeSetupRunningNode(t)

	reg, err := n.RegisterService("player", playerEvaluator{})
	if reg != nil || !errors.Is(err, core.ErrModuleUnavailable{}) {
		t.Fatalf("RegisterService() = (%v, %v), want ErrModuleUnavailable", reg, err)
	}
	if want := "module services unavailable"; err.Error() != want {
		t.Fatalf("RegisterService() error = %q, want %q", err, want)
	}
}
