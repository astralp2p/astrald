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

// note: ProvisionApp answers an access token that authenticates as the app it
// minted, which is neither the node nor the zero identity.
func TestProvisionAppIssuesATokenThatAuthenticates(t *testing.T) {
	mod := hostingRegistrar(t)
	mod.User = &addingUser{}

	token, err := mod.ProvisionApp(astral.NewContext(nil), nil)
	if err != nil {
		t.Fatalf("ProvisionApp: %v", err)
	}
	if token == nil || token.Identity.IsZero() || token.Identity.IsEqual(mod.node.Identity()) {
		t.Fatalf("ProvisionApp answered %v; want a token for a freshly minted app", token)
	}

	id, err := mod.AuthenticateToken(string(token.Token))
	if err != nil || !id.IsEqual(token.Identity) {
		t.Fatalf("the token authenticates as %v (%v); want %v", id, err, token.Identity)
	}
}

// failingSwarmUser is a claimed user module whose SwarmAdd fails.
// note: the embedded nil interface panics on any other method.
type failingSwarmUser struct {
	addingUser
	err error
}

func (u *failingSwarmUser) SwarmAdd(*astral.Context, astral.Object) (*astral.ObjectID, error) {
	return nil, u.err
}

// note: a hosting contract the swarm state refuses fails the provisioning, so
// the app is not handed a token it cannot use.
func TestProvisionAppAnswersNoTokenWhenTheSwarmRefusesTheContract(t *testing.T) {
	mod := hostingRegistrar(t)
	refusal := errors.New("swarm refused")
	mod.User = &failingSwarmUser{err: refusal}

	token, err := mod.ProvisionApp(astral.NewContext(nil), nil)
	if token != nil || !errors.Is(err, refusal) {
		t.Fatalf("ProvisionApp answered token %v, error %v; want the swarm refusal", token, err)
	}

	var rows []dbAccessToken
	if err := mod.db.Find(&rows).Error; err != nil {
		t.Fatalf("list tokens: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("a failed provisioning stored %d tokens; want none", len(rows))
	}
}

// note: a clause ProvisionApp refuses, and a hosting contract the index
// refuses, each answer an error and issue no token.
func TestProvisionAppIssuesNoTokenOnAFailedProvisioning(t *testing.T) {
	refused := errors.New("index refused")
	cases := []struct {
		name    string
		steps   *registerSteps
		clauses []*authapi.Clause
		want    error
	}{
		{"invalid clause", &registerSteps{}, unconstrainedClauses(user.SwarmManagerRole{}.ObjectType()), authapi.ErrInvalidClause},
		{"index refused", &registerSteps{indexErr: refused}, nil, refused},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mod := hostingRegistrar(t)
			mod.Auth = registerAuth{steps: c.steps}
			mod.Crypto = registerKeys{steps: c.steps}
			mod.Objects = registerStore{steps: c.steps}

			token, err := mod.ProvisionApp(astral.NewContext(nil), c.clauses)
			if token != nil || !errors.Is(err, c.want) {
				t.Fatalf("ProvisionApp answered token %v, error %v; want error %v", token, err, c.want)
			}

			var rows []dbAccessToken
			if err := mod.db.Find(&rows).Error; err != nil {
				t.Fatalf("list tokens: %v", err)
			}
			if len(rows) != 0 {
				t.Fatalf("a failed provisioning stored %d tokens; want none", len(rows))
			}
		})
	}
}
