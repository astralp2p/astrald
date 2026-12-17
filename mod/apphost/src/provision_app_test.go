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
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// provisionCall is one ProvisionApp call and the error it must answer.
type provisionCall struct {
	name      string
	permits   []*authapi.Clause
	allowSudo bool
	want      error
}

// deniedProvisionCalls asks for each action of the deny-list, and, with sudo
// allowed, for each but sudo and for a sudo permit with constraints.
func deniedProvisionCalls() (calls []provisionCall) {
	sudo := authapi.SudoAction{}.ObjectType()
	for _, action := range []string{
		sudo, apphost.HostedAppAction{}.ObjectType(),
		user.MemberAction{}.ObjectType(), user.ManageSwarmAction{}.ObjectType(), user.ManageUserDataAction{}.ObjectType(),
		user.AdminSwarmAction{}.ObjectType(), user.ApproveJoinAction{}.ObjectType(), user.ApproveExpelAction{}.ObjectType(),
		shell.ShellAction{}.ObjectType(), authapi.ConfigureNodeStateAction{}.ObjectType(),
		authapi.AdminManageAppsAction{}.ObjectType(), vfs.ManageAction{}.ObjectType(),
	} {
		calls = append(calls, provisionCall{action, permits(action), false, authmod.ErrNotRequestable})
		if action != sudo {
			calls = append(calls, provisionCall{action + " with sudo allowed", permits(action), true, authmod.ErrNotRequestable})
		}
	}

	constrained := sudoPermit()
	constrained.Constraints = astral.NewBundle()
	_ = constrained.Constraints.Append(astral.GenerateIdentity())
	return append(calls, provisionCall{"sudo with constraints and sudo allowed", []*authapi.Clause{constrained}, true, authapi.ErrInvalidClause})
}

// TestProvisionAppRefusesDeniedPermit: ProvisionApp refuses a permit that
// RequestablePermit (mod/auth) refuses before it writes anything. allowSudo
// lifts the refusal of mod.auth.sudo_action alone: every other denied action,
// and sudo with constraints it ignores, stay refused.
func TestProvisionAppRefusesDeniedPermit(t *testing.T) {
	steps := &registerSteps{}
	mod := serveAppsRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}

	for _, c := range deniedProvisionCalls() {
		token, err := mod.ProvisionApp(astral.NewContext(nil), c.permits, c.allowSudo)
		if token != nil || !errors.Is(err, c.want) {
			t.Errorf("%v: answered token %v, error %v; want an error wrapping %q", c.name, token, err, c.want)
		}
		if got := steps.taken(); len(got) != 0 {
			t.Fatalf("%v: a refused provisioning took steps %q", c.name, got)
		}
	}
}
