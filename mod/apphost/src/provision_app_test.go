package apphost

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
)

// TestProvisionAppRefusesInvalidClause: ProvisionApp refuses, before it writes anything, every clause
// authapi.ValidateClause refuses as requested: a role at Delegation 0 and an action with constraints it takes not.
func TestProvisionAppRefusesInvalidClause(t *testing.T) {
	steps := &registerSteps{}
	mod := hostingRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}

	var clauses []*authapi.Clause
	for _, typ := range []string{
		user.SwarmManagerRole{}.ObjectType(), user.SwarmMemberRole{}.ObjectType(), apphost.HostedIdentityRole{}.ObjectType(),
	} {
		clauses = append(clauses, unconstrainedClauses(typ)...)
	}
	for _, typ := range []string{
		shell.SudoAction{}.ObjectType(), user.AdoptNodeAction{}.ObjectType(), shell.OpenShellAction{}.ObjectType(),
		objects.StoreObjectAction{}.ObjectType(), apphost.HoldObjectAction{}.ObjectType(), vfs.ManageAction{}.ObjectType(),
	} {
		clauses = append(clauses, constrainedClause(typ))
	}

	for _, c := range clauses {
		typ := c.Type
		token, err := mod.ProvisionApp(astral.NewContext(nil), []*authapi.Clause{c})
		if token != nil || !errors.Is(err, authapi.ErrInvalidClause) {
			t.Errorf("%v: answered token %v, error %v; want ErrInvalidClause", typ, token, err)
		}
		if got := steps.taken(); len(got) != 0 {
			t.Fatalf("%v: a refused provisioning took steps %q", typ, got)
		}
	}
}
