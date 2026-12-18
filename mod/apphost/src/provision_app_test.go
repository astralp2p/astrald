package apphost

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// TestProvisionAppRefusesInvalidClause: ProvisionApp refuses, before it writes anything, every clause
// authapi.ValidateClause refuses as requested: a role at Delegation 0, sudo and every other action that is not grantable.
func TestProvisionAppRefusesInvalidClause(t *testing.T) {
	steps := &registerSteps{}
	mod := hostingRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}

	for _, typ := range []string{
		user.SwarmManagerRole{}.ObjectType(), user.SwarmMemberRole{}.ObjectType(), apphost.HostedIdentityRole{}.ObjectType(),
		authapi.SudoAction{}.ObjectType(), shell.SudoAction{}.ObjectType(), apphost.HostedAppAction{}.ObjectType(),
		user.MemberAction{}.ObjectType(), user.ManageSwarmAction{}.ObjectType(), user.AdoptNodeAction{}.ObjectType(),
		shell.ShellAction{}.ObjectType(), authapi.AdminNetworkAction{}.ObjectType(), authapi.StoreObjectsAction{}.ObjectType(),
		authapi.ServeObjectsAction{}.ObjectType(), vfs.ManageAction{}.ObjectType(),
	} {
		token, err := mod.ProvisionApp(astral.NewContext(nil), permits(typ))
		if token != nil || !errors.Is(err, authapi.ErrInvalidClause) {
			t.Errorf("%v: answered token %v, error %v; want ErrInvalidClause", typ, token, err)
		}
		if got := steps.taken(); len(got) != 0 {
			t.Fatalf("%v: a refused provisioning took steps %q", typ, got)
		}
	}
}
