package services

import (
	"testing"
)

// note: TestLoaderLoadBuildsModuleWithCoordinatorAndOps: Load needs no dependency, and
// the module it returns carries the coordinator and routes the Op* methods under
// their snake-cased names.
func TestLoaderLoadBuildsModuleWithCoordinatorAndOps(t *testing.T) {
	m, err := Loader{}.Load(nil, nil, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	mod, ok := m.(*Module)
	if !ok {
		t.Fatalf("Load returned %T; want *Module", m)
	}
	if mod.coord == nil {
		t.Fatal("Load left the coordinator nil; native modules register against it from Prepare")
	}
	for _, name := range []string{"advertise", "discover"} {
		if !mod.router.HasRoute(name) {
			t.Errorf("router has no route %q after Load", name)
		}
	}
	if mod.router.HasRoute("missing") {
		t.Error("router reports a route for an op that does not exist")
	}
}
