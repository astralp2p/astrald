package auth

import (
	"errors"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// vfsReadChain is a module where only root holds vfs.OwnerRole, a chain root that backs reading any VFS.
func vfsReadChain(t *testing.T, root *astral.Identity) *Module {
	t.Helper()

	mod := admitModule(t)
	mod.Add(
		authmod.Func[*vfs.OwnerRole](func(_ *astral.Context, r *vfs.OwnerRole) bool { return r.Actor().IsEqual(root) }),
		authmod.ByRole[*vfs.OwnerRole, *vfs.ReadAction](),
	)
	return mod
}

func vfsRead(delegation uint8, vfses ...*astral.Identity) *authapi.Clause {
	cs := astral.NewBundle()
	for _, id := range vfses {
		if err := cs.Append(id); err != nil {
			panic(err)
		}
	}
	return &authapi.Clause{Type: astral.String8(vfs.ReadAction{}.ObjectType()), Constraints: cs, Delegation: astral.Uint8(delegation)}
}

func readOf(actor, vfsID *astral.Identity) *vfs.ReadAction {
	return &vfs.ReadAction{Check: authapi.NewCheck(actor), VFSID: vfsID}
}

func role(typ string, delegation uint8) *authapi.Clause {
	return &authapi.Clause{Type: astral.String8(typ), Delegation: astral.Uint8(delegation)}
}

// TestIndexRefusesInvalidClauses: the index refuses, and stores nothing of, a contract with a role
// delegable past its subject, constraints an action takes not, a type that is no action, a bare role check or a nil clause,
// beside a valid clause.
func TestIndexRefusesInvalidClauses(t *testing.T) {
	for name, bad := range map[string]*authapi.Clause{
		"swarm_member_role at delegation 1": role(user.SwarmMemberRole{}.ObjectType(), 1),
		"a constrained adopt_node_action":   {Type: astral.String8(user.AdoptNodeAction{}.ObjectType()), Constraints: ackBundle(t)},
		"an object that is no action":       {Type: "string8"},
		"a bare role check":                 {Type: astral.String8(authapi.RoleCheck{}.ObjectType())},
		"a nil clause":                      nil,
	} {
		t.Run(name, func(t *testing.T) {
			mod := admitModule(t)
			sc := signedContract(astral.GenerateIdentity(), astral.GenerateIdentity(), time.Hour, testClause(0), bad)

			err := mod.IndexContract(astral.NewContext(nil), sc)
			if !errors.Is(err, authapi.ErrInvalidContract) || !errors.Is(err, authapi.ErrInvalidClause) {
				t.Fatalf("IndexContract: %v; want ErrInvalidContract wrapping ErrInvalidClause", err)
			}
			if mod.db.contractExists(objectIDOf(t, sc)) {
				t.Fatal("a refused contract was stored")
			}
		})
	}
}

// TestIndexAdmitsMembershipRoles: a membership, whose role clauses sit at Delegation 0, is indexed.
func TestIndexAdmitsMembershipRoles(t *testing.T) {
	mod := admitModule(t)
	c, err := user.NewMembership(astral.GenerateIdentity(), astral.GenerateIdentity(), nil, astral.Time(time.Now().Add(time.Hour)), user.SwarmManagerRole{}.ObjectType())
	if err != nil {
		t.Fatal(err)
	}
	sc := &authapi.SignedContract{Contract: c, IssuerSig: dummySig(), SubjectSig: dummySig()}

	if err := mod.IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("IndexContract: %v", err)
	}
	if !mod.db.contractExists(objectIDOf(t, sc)) {
		t.Fatal("the membership was not stored")
	}
}

// TestVFSReadContractChains: an indexed vfs.read_action clause with constraints delegates as any
// clause does: it attenuates by constraints at every link, expires, and passes only as far as
// each link's Delegation allows.
func TestVFSReadContractChains(t *testing.T) {
	root, mid, app, v, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	type link struct {
		issuer, subject *astral.Identity
		clause          *authapi.Clause
		validFor        time.Duration
	}
	for _, c := range []struct {
		name  string
		links []link
		want  bool
	}{
		{"no contract", nil, false},
		{"one link from the root", []link{{root, app, vfsRead(0, v), time.Hour}}, true},
		{"an expired contract", []link{{root, app, vfsRead(0, v), -time.Hour}}, false},
		{"constraints naming another VFS", []link{{root, app, vfsRead(0, other), time.Hour}}, false},
		{"an issuer that holds no chain root", []link{{mid, app, vfsRead(0, v), time.Hour}}, false},
		{"a re-delegation the root link forbids", []link{
			{root, mid, vfsRead(0, v), time.Hour},
			{mid, app, vfsRead(0, v), time.Hour},
		}, false},
		{"a re-delegation the root link allows", []link{
			{root, mid, vfsRead(1, v, other), time.Hour},
			{mid, app, vfsRead(0, v), time.Hour},
		}, true},
		{"a re-delegation the lower link narrows away", []link{
			{root, mid, vfsRead(1, v), time.Hour},
			{mid, app, vfsRead(0, other), time.Hour},
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod := vfsReadChain(t, root)
			for _, l := range c.links {
				if err := mod.IndexContract(astral.NewContext(nil), signedContract(l.issuer, l.subject, l.validFor, l.clause)); err != nil {
					t.Fatalf("IndexContract: %v", err)
				}
			}

			if got := mod.Authorize(astral.NewContext(nil), readOf(app, v)); got != c.want {
				t.Fatalf("authorized %v; want %v", got, c.want)
			}
		})
	}
}

// TestStoredContractWithInvalidClauseGrantsNothing: a contract the index stored before the clause
// rule grants nothing, not even through its valid clauses.
func TestStoredContractWithInvalidClauseGrantsNothing(t *testing.T) {
	root, app, v := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	for name, c := range map[string]struct {
		clauses []*authapi.Clause
		want    bool
	}{
		"valid clauses only":             {[]*authapi.Clause{vfsRead(0, v)}, true},
		"beside a delegable role":        {[]*authapi.Clause{vfsRead(0, v), role(user.SwarmMemberRole{}.ObjectType(), 1)}, false},
		"beside an unknown type":         {[]*authapi.Clause{vfsRead(0, v), {Type: "mod.nope.action"}}, false},
		"beside a constrained see_swarm": {[]*authapi.Clause{vfsRead(0, v), {Type: astral.String8(user.SeeSwarmAction{}.ObjectType()), Constraints: ackBundle(t)}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			mod := vfsReadChain(t, root)
			storeContract(t, mod, signedContract(root, app, time.Hour, c.clauses...))

			if got := mod.Authorize(astral.NewContext(nil), readOf(app, v)); got != c.want {
				t.Fatalf("authorized %v; want %v", got, c.want)
			}
		})
	}
}
