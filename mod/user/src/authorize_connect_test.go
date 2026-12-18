package user

import (
	"errors"
	"os"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core/assets"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/resources"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func connectAction(actor *astral.Identity) *nodes.ConnectAction {
	return &nodes.ConnectAction{Action: authapi.NewAction(actor)}
}

// TestConnectAdmitsWhomAdminNetworkAdmitsAndMembers pins the split once
// AdminNetwork narrowed: the user-or-node rule and the member rule admit every
// caller AdminNetwork admits, and also a Member, which AdminNetwork refuses.
//
// why the power cells of TestMatrixTable again: the walk there also asks
// AuthorizeConnectAsNetworkAdmin, which admits whom AdminNetwork admits. This
// test asks the two direct rules alone.
func TestConnectAdmitsWhomAdminNetworkAdmitsAndMembers(t *testing.T) {
	nodeID, userID := astral.GenerateIdentity(), astral.GenerateIdentity()
	privileged, member, expelled := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	outsider := astral.GenerateIdentity()

	authority, mod := connectWalk(t, userID, nodeID)
	seedMember(t, authority, userID, nodeID, time.Hour)
	seedMember(t, authority, userID, privileged, time.Hour, managerRole)
	seedMember(t, authority, userID, member, time.Hour)
	seedMember(t, authority, userID, expelled, time.Hour)
	seedMember(t, authority, astral.GenerateIdentity(), outsider, time.Hour)
	seedBans(t, mod, sampleSigned(userID, expelled))

	cases := []struct {
		name           string
		actor          *astral.Identity
		connect, admin bool
	}{
		{"the user identity", userID, true, true},
		{"this node", nodeID, true, true},
		{"a Privileged node", privileged, true, true},
		{"a Member", member, true, false},
		{"an expelled member", expelled, false, false},
		{"a node in another user's swarm", outsider, false, false},
		{"a stranger", astral.GenerateIdentity(), false, false},
		{"a zero actor", &astral.Identity{}, false, false},
		{"a nil actor", nil, false, false},
	}

	for _, c := range cases {
		connect := mod.AuthorizeConnect(nil, connectAction(c.actor)) ||
			mod.AuthorizeMemberConnect(nil, connectAction(c.actor))
		admin := mod.AuthorizeAdminNetwork(nil, adminNetworkAction(c.actor))

		if connect != c.connect {
			t.Errorf("%s: Connect authorized %v; want %v", c.name, connect, c.connect)
		}
		if admin != c.admin {
			t.Errorf("%s: AdminNetwork authorized %v; want %v", c.name, admin, c.admin)
		}
	}
}

// TestConnectGrantsThisNodeBeforeAUserExists is the property the NAT link
// strategy depends on: an unclaimed node has an empty swarm, and it still
// queries its own nat and kcp ops as itself.
func TestConnectGrantsThisNodeBeforeAUserExists(t *testing.T) {
	nodeID := astral.GenerateIdentity()
	mod := &Module{node: &identityNode{id: nodeID}}

	if !mod.AuthorizeConnect(nil, connectAction(nodeID)) {
		t.Fatal("this node must connect to itself before a user exists")
	}

	if mod.AuthorizeConnect(nil, connectAction(astral.GenerateIdentity())) {
		t.Fatal("a stranger must not connect to an unclaimed node")
	}
}

// connectVerifier accepts every signature. Signature checks are the auth
// module's concern; these tests cover which contracts the walk honours.
//
// note: the embedded nil interface panics on any other method.
type connectVerifier struct{ cryptomod.Module }

func (connectVerifier) Verify(*cryptoapi.PublicKey, *cryptoapi.Signature, cryptoapi.SignableTextObject) error {
	return nil
}

// connectAssets hands the auth module the test's store and nothing else.
type connectAssets struct{ db *gorm.DB }

var _ assets.Assets = connectAssets{}

func (connectAssets) Res() resources.Resources            { return nil }
func (connectAssets) Read(string) ([]byte, error)         { return nil, os.ErrNotExist }
func (connectAssets) Write(string, []byte) error          { return os.ErrPermission }
func (connectAssets) ReadData(string) ([]byte, error)     { return nil, os.ErrNotExist }
func (connectAssets) WriteData(string, []byte) error      { return os.ErrPermission }
func (connectAssets) LoadYAML(string, interface{}) error  { return resources.ErrNotFound }
func (connectAssets) StoreYAML(string, interface{}) error { return os.ErrPermission }
func (a connectAssets) Database() *gorm.DB                { return a.db }

// connectWalk returns a user module whose user is userID, on node nodeID,
// with the real auth module walking chains over the module's authorizers, the
// network handlers, the manage_swarm bridge and the ban veto this module
// registers.
func connectWalk(t *testing.T, userID, nodeID *astral.Identity) (*authsrc.Module, *Module) {
	t.Helper()

	// why silent: an index lookup of a new contract logs "record not found".
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	l := log.New(nodeID)
	l.SetFilter(func(*log.Entry) bool { return false })

	loaded, err := authsrc.Loader{}.Load(&identityNode{id: nodeID}, connectAssets{db: gdb}, l)
	if err != nil {
		t.Fatalf("load auth: %v", err)
	}
	authority := loaded.(*authsrc.Module)
	authority.Crypto = connectVerifier{}

	mod := banModule(t, userID)
	mod.node = &identityNode{id: nodeID}
	mod.log = l
	mod.Deps.Auth = authority
	authority.Add(mod.Authorizers()...)
	authority.Add(mod.networkAuthorizers()...)
	authority.Add(authmod.NodeLocal(authmod.Func[*user.ManageSwarmAction](func(ctx *astral.Context, a *user.ManageSwarmAction) bool {
		return mod.holdsManagerRole(ctx, a.Actor())
	})))
	authority.AddVeto(mod.isBanned)
	// why: the module reads its members from SwarmState, and a node learns a
	// membership there before it indexes it; a test that indexes a membership
	// adds it to SwarmState too.
	authority.OnContractIndexed(func(sc *authapi.SignedContract) {
		if user.IsMembership(sc.Contract) {
			if _, err := mod.swarmState.Add(astral.NewContext(nil), sc); err != nil {
				t.Errorf("add the membership of %v: %v", sc.Subject, err)
			}
		}
	})

	return authority, mod
}

// indexPermit indexes an unexpired issuer→subject contract with one permit for
// action, delegable delegation hops further.
func indexPermit(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, action string, delegation uint8) {
	t.Helper()
	indexPermitObject(t, authority, issuer, subject, &authapi.Clause{Type: astral.String8(action), Delegation: astral.Uint8(delegation)})
}

// refusePermit checks that the index refuses the contract indexPermit would index.
func refusePermit(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, action string, delegation uint8) {
	t.Helper()
	refuseClause(t, authority, issuer, subject, &authapi.Clause{Type: astral.String8(action), Delegation: astral.Uint8(delegation)})
}

// refuseClause checks that the index refuses the contract indexPermitObject would index.
func refuseClause(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, p *authapi.Clause) {
	t.Helper()

	sig := &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: astral.Bytes16("unchecked")}
	sc := &authapi.SignedContract{Contract: &authapi.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Clauses:   []*authapi.Clause{p},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}, IssuerSig: sig, SubjectSig: sig}
	if err := authority.IndexContract(astral.NewContext(nil), sc); !errors.Is(err, authapi.ErrInvalidClause) {
		t.Fatalf("index a contract for %v: %v; want %v", p.Type, err, authapi.ErrInvalidClause)
	}
}

// indexPermitObject indexes an unexpired issuer→subject contract carrying p.
func indexPermitObject(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, p *authapi.Clause) {
	t.Helper()

	indexUnchecked(t, authority, &authapi.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Clauses:   []*authapi.Clause{p},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	})
}

// indexUnchecked indexes c with signatures that connectVerifier accepts
// unchecked.
func indexUnchecked(t *testing.T, authority *authsrc.Module, c *authapi.Contract) {
	t.Helper()

	sig := &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: astral.Bytes16("unchecked")}
	sc := &authapi.SignedContract{Contract: c, IssuerSig: sig, SubjectSig: sig}
	if err := authority.IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("index contract: %v", err)
	}
}

var (
	adminNetworkType = authapi.AdminNetworkAction{}.ObjectType()
	connectType      = nodes.ConnectAction{}.ObjectType()
)

// TestNoContractCarriesConnect: the index refuses every contract that names
// mod.auth.admin_network_action or mod.nodes.connect_action, whoever signs it
// and however far it delegates, so its subject holds neither action.
func TestNoContractCarriesConnect(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := connectWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)

	for _, c := range []struct {
		issuer     *astral.Identity
		action     string
		delegation uint8
	}{
		{userID, connectType, 0},
		{nodeID, connectType, 0},
		{userID, connectType, 1},
		{userID, adminNetworkType, 0},
		{nodeID, adminNetworkType, 1},
	} {
		subject := astral.GenerateIdentity()
		refusePermit(t, authority, c.issuer, subject, c.action, c.delegation)
		if authority.Authorize(ctx, connectAction(subject)) || authority.Authorize(ctx, adminNetworkAction(subject)) {
			t.Errorf("the subject of a refused %v contract holds Connect or AdminNetwork", c.action)
		}
	}
}

// TestConnectRefusesABannedMember: a member holds ConnectAction as itself
// until the user bans it, because the veto runs before either Connect handler
// is asked.
func TestConnectRefusesABannedMember(t *testing.T) {
	userID, nodeID, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)

	seedMember(t, authority, userID, member, time.Hour)
	if !authority.Authorize(ctx, connectAction(member)) {
		t.Fatal("a member must hold ConnectAction before the ban")
	}

	seedBans(t, mod, sampleSigned(userID, member))

	if authority.Authorize(ctx, connectAction(member)) {
		t.Fatal("a banned member must not hold ConnectAction")
	}
}

// TestExpelledMembersContractGrantsNothing: the ban veto, fed from SwarmState,
// refuses an expelled member at every hop of a walk: the member acting as
// itself, and the subject of a contract the member signed under a delegable
// object read from the user. A subject whose chain skips the member keeps its
// grant.
func TestExpelledMembersContractGrantsNothing(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, viaMember, direct := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)
	read := func(id *astral.Identity) *objects.ReadObjectAction {
		return &objects.ReadObjectAction{Check: authapi.NewCheck(id)}
	}

	seedMember(t, authority, userID, member, time.Hour)
	indexPermit(t, authority, userID, member, readObjectType, 1)
	indexPermit(t, authority, member, viaMember, readObjectType, 0)
	indexPermit(t, authority, userID, direct, readObjectType, 0)
	for name, id := range map[string]*astral.Identity{"the member": member, "its subject": viaMember, "a direct subject": direct} {
		if !authority.Authorize(ctx, read(id)) {
			t.Fatalf("%s lacks the object read before the ban", name)
		}
	}

	seedBans(t, mod, sampleSigned(userID, member))

	if authority.Authorize(ctx, read(member)) {
		t.Error("the expelled member reads objects as itself")
	}
	if authority.Authorize(ctx, read(viaMember)) {
		t.Error("a contract the expelled member signed still grants the read")
	}
	if !authority.Authorize(ctx, read(direct)) {
		t.Error("the ban of the member refuses a subject whose chain skips it")
	}
}

// connectAsking is adminNetworkContracts that fails the test when anything
// asks it to authorize ConnectAction.
type connectAsking struct {
	*adminNetworkContracts
	t *testing.T
}

func (a connectAsking) Authorize(_ *astral.Context, action authapi.ActionObject) bool {
	if _, ok := action.(*nodes.ConnectAction); ok {
		a.t.Fatal("AuthorizeAdminNetwork asked for ConnectAction; AuthorizeConnectAsNetworkAdmin would recurse")
	}
	return false
}

// TestAdminNetworkNeverAsksConnect guards the implication against recursion:
// AuthorizeConnectAsNetworkAdmin asks for AdminNetwork, so AdminNetwork's
// handler must never ask for ConnectAction.
func TestAdminNetworkNeverAsksConnect(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := banModule(t, userID)
	mod.node = &identityNode{id: nodeID}
	mod.Deps.Auth = connectAsking{adminNetworkContracts: &adminNetworkContracts{}, t: t}

	for _, actor := range []*astral.Identity{userID, nodeID, astral.GenerateIdentity()} {
		mod.AuthorizeAdminNetwork(nil, adminNetworkAction(actor))
	}
}

// TestConnectActionDelegatedByMemberIsRefused: a member connects as itself,
// and the index refuses a mod.nodes.connect_action contract it signs, so its
// subject gets nothing.
func TestConnectActionDelegatedByMemberIsRefused(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)

	seedMember(t, authority, userID, member, time.Hour)
	refusePermit(t, authority, member, outsider, connectType, 0)

	if !mod.IsSwarmMember(member) {
		t.Fatal("the member is not in the local swarm")
	}
	if !authority.Authorize(ctx, connectAction(member)) {
		t.Fatal("a member acting as itself must hold ConnectAction")
	}
	if authority.Authorize(ctx, connectAction(outsider)) {
		t.Fatal("a connect_action contract signed by a member must not cover its subject")
	}
}
