package shell

import (
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	shellapi "github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
)

func TestOnlyTheNodeOpensAShellWithoutAGrant(t *testing.T) {
	node := astral.GenerateIdentity()
	mod := &Module{node: routedNode{id: node}}

	handlers := mod.Authorizers()
	if len(handlers) != 1 || handlers[0].ActionType() != (shellapi.OpenShellAction{}).ObjectType() {
		t.Fatalf("Authorizers = %v; want the open_shell row alone", handlers)
	}

	ctx := astral.NewContext(nil)
	for actor, want := range map[*astral.Identity]bool{node: true, astral.GenerateIdentity(): false, astral.Anyone: false} {
		if got := handlers[0].Authorize(ctx, &shellapi.OpenShellAction{Check: authapi.NewCheck(actor)}); got != want {
			t.Errorf("open_shell for %v = %v; want %v", actor, got, want)
		}
	}
}
