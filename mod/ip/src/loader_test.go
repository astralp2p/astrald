package ip

import (
	"testing"

	"github.com/astralp2p/astral-go/lib/routing"
)

// TestLoadBuildsModuleWithOpRouter: Load needs no node, assets or logger and
// returns a module whose router serves the module's ops.
func TestLoadBuildsModuleWithOpRouter(t *testing.T) {
	got, err := Loader{}.Load(nil, nil, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	mod, ok := got.(*Module)
	if !ok {
		t.Fatalf("Load returned %T; want *Module", got)
	}

	router, ok := mod.Router().(*routing.OpRouter)
	if !ok || router == nil {
		t.Fatalf("Router() = %T; want a non-nil *routing.OpRouter", mod.Router())
	}

	for _, name := range []string{"local_addrs", "public_ip_candidates", "default_gateway"} {
		if !router.HasRoute(name) {
			t.Errorf("router has no route %q", name)
		}
	}
}
