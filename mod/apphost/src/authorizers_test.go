package apphost

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/objects"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var hostedRoleType = apphost.HostedIdentityRole{}.ObjectType()

// hostingClauses are the clause types of the hosting contract, in order.
var hostingClauses = []string{hostedRoleType}

// hostingVerifier accepts every signature. Signature checks are the auth
// module's concern; these tests cover which contracts the walk honours.
//
// note: the embedded nil interface panics on any other method.
type hostingVerifier struct{ cryptomod.Module }

func (hostingVerifier) Verify(*cryptoapi.PublicKey, *cryptoapi.Signature, cryptoapi.SignableTextObject) error {
	return nil
}

// hostingAuthority returns a module on node self over the real auth module,
// the one that walks chains on a node, with no handler of apphost registered.
func hostingAuthority(t *testing.T, self *astral.Identity) (*authsrc.Module, *Module) {
	t.Helper()

	// why silent: an index lookup of a new contract logs "record not found".
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// note: every connection to :memory: opens its own database, so the pool
	// holds one.
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	l := log.New(self)
	l.SetFilter(func(*log.Entry) bool { return false })

	node := &hostingNode{id: self}
	loaded, err := authsrc.Loader{}.Load(node, vfsAssets{db: gdb}, l)
	if err != nil {
		t.Fatalf("load auth: %v", err)
	}
	authority := loaded.(*authsrc.Module)
	authority.Crypto = hostingVerifier{}

	return authority, &Module{Deps: Deps{Auth: authority}, node: node, log: l}
}

// hostingWalk is hostingAuthority with the rows of Authorizers added, and the user module's rows stood in for by
// the swarm members and managers given.
func hostingWalk(t *testing.T, self *astral.Identity, members, managers []*astral.Identity) (*authsrc.Module, *Module) {
	t.Helper()

	authority, mod := hostingAuthority(t, self)
	authority.Add(mod.Authorizers()...)
	authority.Add(
		authmod.Func[*userapi.SwarmMemberRole](func(_ *astral.Context, a authapi.Authorizable) bool {
			return slices.ContainsFunc(members, a.Actor().IsEqual)
		}),
		authmod.Func[*userapi.SwarmManagerRole](func(_ *astral.Context, a authapi.Authorizable) bool {
			return slices.ContainsFunc(managers, a.Actor().IsEqual)
		}),
	)
	return authority, mod
}

// indexContract indexes an unexpired issuer→subject contract with one
// undelegable clause for each type.
func indexContract(t *testing.T, authority authmod.Module, issuer, subject *astral.Identity, types ...string) {
	t.Helper()

	if err := tryIndex(authority, issuer, subject, types...); err != nil {
		t.Fatalf("index contract: %v", err)
	}
}

// refuseContract checks that the index refuses the contract indexContract would index.
func refuseContract(t *testing.T, authority authmod.Module, issuer, subject *astral.Identity, types ...string) {
	t.Helper()

	if err := tryIndex(authority, issuer, subject, types...); !errors.Is(err, authapi.ErrInvalidClause) {
		t.Fatalf("index contract for %v: %v; want %v", types, err, authapi.ErrInvalidClause)
	}
}

func tryIndex(authority authmod.Module, issuer, subject *astral.Identity, types ...string) error {
	var clauses []*authapi.Clause
	for _, a := range types {
		clauses = append(clauses, &authapi.Clause{Type: astral.String8(a)})
	}

	sig := &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: astral.Bytes16("unchecked")}
	sc := &authapi.SignedContract{
		Contract: &authapi.Contract{
			Issuer:    issuer,
			Subject:   subject,
			Clauses:   clauses,
			ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
		},
		IssuerSig:  sig,
		SubjectSig: sig,
	}
	return authority.IndexContract(astral.NewContext(nil), sc)
}

func hostedRole(actor *astral.Identity) authapi.Authorizable {
	return &apphost.HostedIdentityRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(actor)}}
}

// appActions are the actions HostedIdentityRole backs in mod/apphost.
func appActions(actor *astral.Identity) []authapi.Authorizable {
	return []authapi.Authorizable{
		&apphost.RegisterHandlerAction{Check: authapi.NewCheck(actor)},
		&objects.ReadBlueprintAction{Check: authapi.NewCheck(actor)},
		&objects.RegisterBlueprintAction{Check: authapi.NewCheck(actor)},
		&authapi.UseBlueprintsAction{Action: authapi.NewAction(actor)},
	}
}

// TestHostedIdentityRole: this node and a swarm member hold the role, and so does the subject of a contract either
// issues for it. The subject of a contract from any other identity, or of a contract for another type, does not.
func TestHostedIdentityRole(t *testing.T) {
	self, member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	app, memberApp, outsiderApp, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := hostingWalk(t, self, []*astral.Identity{member}, nil)
	indexContract(t, authority, self, app, hostedRoleType)
	indexContract(t, authority, member, memberApp, hostedRoleType)
	indexContract(t, authority, outsider, outsiderApp, hostedRoleType)
	indexContract(t, authority, self, other, objects.ReadObjectAction{}.ObjectType())
	ctx := astral.NewContext(nil)

	for _, tc := range []struct {
		name  string
		actor *astral.Identity
		want  bool
	}{
		{"this node", self, true},
		{"a swarm member", member, true},
		{"an app this node hosts", app, true},
		{"an app a member hosts", memberApp, true},
		{"an app an outsider hosts", outsiderApp, false},
		{"the subject of a contract for another type", other, false},
		{"an outsider", outsider, false},
		{"the zero identity", &astral.Identity{}, false},
	} {
		if got := authority.Authorize(ctx, hostedRole(tc.actor)); got != tc.want {
			t.Errorf("%s: holds HostedIdentityRole = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestHostedIdentityRoleBacksTheAppActions: an app this node hosts registers a handler and reads and registers
// blueprints through the role alone; an identity with no hosting contract does none of it.
func TestHostedIdentityRoleBacksTheAppActions(t *testing.T) {
	self, app, stranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := hostingWalk(t, self, nil, nil)
	indexContract(t, authority, self, app, hostedRoleType)
	ctx := astral.NewContext(nil)

	for _, a := range appActions(app) {
		if !authority.Authorize(ctx, a) {
			t.Errorf("a hosted app was refused %v", a.ObjectType())
		}
	}
	for _, a := range appActions(stranger) {
		if authority.Authorize(ctx, a) {
			t.Errorf("an identity with no hosting contract was allowed %v", a.ObjectType())
		}
	}
}

// TestHostedIdentityRoleIsNotPassedOn: an app that issues the role to another identity hands on nothing, since the
// clause of its own contract allows no hop.
func TestHostedIdentityRoleIsNotPassedOn(t *testing.T) {
	self, app, delegate := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := hostingWalk(t, self, nil, nil)
	indexContract(t, authority, self, app, hostedRoleType)
	indexContract(t, authority, app, delegate, hostedRoleType)

	if authority.Authorize(astral.NewContext(nil), hostedRole(delegate)) {
		t.Fatal("an app passed HostedIdentityRole on")
	}
}

// TestNodeRowsOfApphost: this node manages handlers, queries, tokens and holds; an app it hosts does none of it,
// nor does the subject of a link from this node that names each action, since the index refuses that link.
func TestNodeRowsOfApphost(t *testing.T) {
	self, app, linked := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := hostingWalk(t, self, nil, nil)
	indexContract(t, authority, self, app, hostedRoleType)
	refuseContract(t, authority, self, linked,
		apphost.ManageHandlerAction{}.ObjectType(),
		apphost.CancelQueryAction{}.ObjectType(),
		apphost.ManageTokenAction{}.ObjectType(),
		apphost.HoldObjectAction{}.ObjectType(),
	)
	ctx := astral.NewContext(nil)
	actions := func(actor *astral.Identity) []authapi.Authorizable {
		return []authapi.Authorizable{
			&apphost.ManageHandlerAction{Check: authapi.NewCheck(actor)},
			&apphost.CancelQueryAction{Check: authapi.NewCheck(actor)},
			&apphost.ManageTokenAction{Check: authapi.NewCheck(actor)},
			&apphost.HoldObjectAction{Check: authapi.NewCheck(actor)},
		}
	}

	for _, a := range actions(self) {
		if !authority.Authorize(ctx, a) {
			t.Errorf("this node was refused %v", a.ObjectType())
		}
	}
	for _, a := range actions(app) {
		if authority.Authorize(ctx, a) {
			t.Errorf("a hosted app was allowed %v", a.ObjectType())
		}
	}
	for _, a := range actions(linked) {
		if authority.Authorize(ctx, a) {
			t.Errorf("a link from this node carried %v", a.ObjectType())
		}
	}
}

// TestHoldObjectFollowsStoreObjects: an identity a handler allows StoreObjects holds objects. The index refuses a
// StoreObjects contract to an app and a hold contract from it, so the app and its delegate hold none.
func TestHoldObjectFollowsStoreObjects(t *testing.T) {
	self, user, app, other, delegate := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := hostingWalk(t, self, nil, nil)
	authority.Add(authmod.Func[*authapi.StoreObjectsAction](func(_ *astral.Context, a authapi.Authorizable) bool {
		return a.Actor().IsEqual(user)
	}))
	refuseContract(t, authority, user, app, authapi.StoreObjectsAction{}.ObjectType())
	refuseContract(t, authority, app, delegate, apphost.HoldObjectAction{}.ObjectType())
	ctx := astral.NewContext(nil)

	for _, tc := range []struct {
		name  string
		actor *astral.Identity
		want  bool
	}{
		{"the user", user, true},
		{"an app refused a StoreObjects contract", app, false},
		{"an app without one", other, false},
		{"the subject of the app's hold contract", delegate, false},
	} {
		a := &apphost.HoldObjectAction{Check: authapi.NewCheck(tc.actor)}
		if got := authority.Authorize(ctx, a); got != tc.want {
			t.Errorf("%s: holds = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestManagerApprovesAppRegistration: a manager approves a registration; a member, this node with the switch off
// and the zero identity do not.
func TestManagerApprovesAppRegistration(t *testing.T) {
	self, manager, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := hostingWalk(t, self, []*astral.Identity{manager, member}, []*astral.Identity{manager})
	ctx := astral.NewContext(nil)

	for _, tc := range []struct {
		name  string
		actor *astral.Identity
		want  bool
	}{
		{"a manager", manager, true},
		{"a member", member, false},
		{"this node with the switch off", self, false},
		{"the zero identity", &astral.Identity{}, false},
	} {
		a := &apphost.ApproveAppRegistrationAction{Action: authapi.NewAction(tc.actor), RequestID: &astral.ObjectID{}}
		if got := authority.Authorize(ctx, a); got != tc.want {
			t.Errorf("%s: approves = %v, want %v", tc.name, got, tc.want)
		}
	}
}
