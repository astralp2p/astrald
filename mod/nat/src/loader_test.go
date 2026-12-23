package nat

import (
	"testing"

	"github.com/astralp2p/astral-go/astral/log"
)

func TestLoaderLoadBuildsModuleWithHolePool(t *testing.T) {
	logger := log.New(nil)

	loaded, err := Loader{}.Load(nil, nil, logger)
	if err != nil {
		t.Fatalf("Load() error = %v; want nil", err)
	}
	mod, ok := loaded.(*Module)
	if !ok {
		t.Fatalf("Load() returned %T; want *Module", loaded)
	}
	if mod.pool == nil {
		t.Fatal("loaded module has no hole pool")
	}
	if mod.pool.Module != mod {
		t.Error("the hole pool does not point back at the loaded module")
	}
	if mod.log != logger {
		t.Error("loaded module does not use the logger it was given")
	}
	if mod.enabled.Load() {
		t.Error("loaded module starts enabled; want disabled until evaluated")
	}
}

// AddStructPrefix names an op by its snake-cased method name without the module prefix.
func TestLoaderLoadRoutesOpsWithoutModulePrefix(t *testing.T) {
	loaded, err := Loader{}.Load(nil, nil, log.New(nil))
	if err != nil {
		t.Fatalf("Load() error = %v; want nil", err)
	}
	mod := loaded.(*Module)

	for _, name := range []string{"list_holes", "node_consume_hole"} {
		if !mod.router.HasRoute(name) {
			t.Errorf("router has no route %q", name)
		}
	}
	if mod.router.HasRoute("nat.list_holes") {
		t.Error("router routes \"nat.list_holes\"; ops are named without the module prefix")
	}
}
