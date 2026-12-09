package apphost

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// provisionCall is one ProvisionApp call and the error it must answer.
type provisionCall struct {
	name            string
	grant, contract []*auth.Permit
	allowSudo       bool
	want            error
}

// deniedProvisionCalls asks for each action of the deny-list as a grant and
// as a contract permit, and, with sudo allowed, for each but sudo and for a
// sudo permit with constraints.
func deniedProvisionCalls() (calls []provisionCall) {
	sudo := auth.SudoAction{}.ObjectType()
	for _, action := range []string{
		sudo, nodes.RelayForAction{}.ObjectType(),
		user.MemberAction{}.ObjectType(), user.TrustedAction{}.ObjectType(), user.PrivilegedMemberAction{}.ObjectType(),
		user.AdminSwarmAction{}.ObjectType(), user.ApproveJoinAction{}.ObjectType(), user.ApproveExpelAction{}.ObjectType(),
		shell.ShellAction{}.ObjectType(), auth.ConfigureNodeStateAction{}.ObjectType(),
		auth.AdminManageAppsAction{}.ObjectType(), vfs.ManageAction{}.ObjectType(),
	} {
		calls = append(calls,
			provisionCall{action + " as grant", permits(action), nil, false, authmod.ErrNotRequestable},
			provisionCall{action + " as contract", nil, permits(action), false, authmod.ErrNotRequestable})
		if action != sudo {
			calls = append(calls, provisionCall{action + " with sudo allowed", nil, permits(action), true, authmod.ErrNotRequestable})
		}
	}

	constrained := sudoPermit()
	constrained.Constraints = astral.NewBundle()
	_ = constrained.Constraints.Append(astral.GenerateIdentity())
	return append(calls, provisionCall{"sudo with constraints and sudo allowed", nil, []*auth.Permit{constrained}, true, auth.ErrInvalidPermit})
}

// TestProvisionAppRefusesDeniedPermit: ProvisionApp refuses a grant or a
// contract permit that RequestablePermit (mod/auth) refuses before it writes
// anything. allowSudo lifts the refusal of mod.auth.sudo_action alone: every
// other denied action, and sudo with constraints it ignores, stay refused.
func TestProvisionAppRefusesDeniedPermit(t *testing.T) {
	steps := &registerSteps{}
	mod := serveAppsRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}

	for _, c := range deniedProvisionCalls() {
		token, err := mod.ProvisionApp(astral.NewContext(nil), c.grant, c.contract, c.allowSudo)
		if token != nil || !errors.Is(err, c.want) {
			t.Errorf("%v: answered token %v, error %v; want an error wrapping %q", c.name, token, err, c.want)
		}
		if got := steps.taken(); len(got) != 0 {
			t.Fatalf("%v: a refused provisioning took steps %q", c.name, got)
		}
	}
}
