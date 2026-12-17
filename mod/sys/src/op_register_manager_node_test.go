package sys_test

import (
	"strings"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/sys"
	sysclient "github.com/astralp2p/astral-go/api/sys/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// TestManagerKeepsSudo: on a fresh node wired as astrald wires it,
// sys.register_manager refuses a mod.shell.shell_action permit, which the
// deny-list of ProvisionApp keeps from the manager, and a permit for an
// unknown action, and leaves the node fresh; it signs a mod.auth.sudo_action
// contract permit into the manager's node→app contract (chain decision 4,
// proposed).
func TestManagerKeepsSudo(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	authority := n.Modules().Find(authmod.ModuleName).(authmod.Module)
	client := sysclient.New(n.Identity(), core.NewClientAs(n.Node, n.Identity()))
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	for _, c := range []struct {
		action string
		want   error
	}{
		{shell.ShellAction{}.ObjectType(), authmod.ErrNotRequestable},
		{"mod.user.shell_action", authapi.ErrInvalidPermit},
	} {
		permit := &authapi.Permit{Action: astral.String8(c.action)}
		token, err := client.RegisterManager(ctx, &sys.RegisterManagerRequest{Name: "manager", ContractPermits: []*authapi.Permit{permit}})
		if err == nil || !strings.Contains(err.Error(), c.want.Error()) {
			t.Fatalf("a manager asking for %v: token %v, error %v; want %q", c.action, token, err, c.want)
		}
	}

	sudoPermit := &authapi.Permit{Action: astral.String8(authapi.SudoAction{}.ObjectType())}
	token, err := client.RegisterManager(ctx, &sys.RegisterManagerRequest{Name: "manager", ContractPermits: []*authapi.Permit{sudoPermit}})
	if err != nil {
		t.Fatalf("a manager asking for sudo after a refused call: %v; want a token", err)
	}
	held, err := authority.SignedContracts().WithIssuer(n.Identity()).WithSubject(token.Identity).WithAction(&authapi.SudoAction{}).Find(ctx)
	if err != nil || len(held) != 1 {
		t.Fatalf("node→manager contracts with sudo: %d, %v; want 1", len(held), err)
	}
}
