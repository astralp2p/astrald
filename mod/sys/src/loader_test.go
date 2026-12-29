package sys

import (
	"strings"
	"testing"

	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/astral/log"
	sysmod "github.com/astralp2p/astrald/mod/sys"
)

func TestLoaderLoadMountsTheOps(t *testing.T) {
	l := log.New(nil)
	loaded, err := Loader{}.Load(nil, nil, l)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	mod, ok := loaded.(*Module)
	if !ok {
		t.Fatalf("load returned %T; want *Module", loaded)
	}
	if mod.log != l {
		t.Fatal("the module does not log to the given logger")
	}

	for _, method := range []string{sysapi.MethodRegisterManager, sysapi.MethodBattery, sysapi.MethodDevice} {
		name, ok := strings.CutPrefix(method, sysmod.ModuleName+".")
		if !ok || !mod.router.HasRoute(name) {
			t.Errorf("no route %q in scope %q for %q", name, sysmod.ModuleName, method)
		}
	}
}
