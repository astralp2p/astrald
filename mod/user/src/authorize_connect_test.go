package user

import (
	"os"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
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

// TestConnectAdmitsAnAdminNetworkContract pins AdminNetwork implying Connect:
// an identity whose only permit names mod.auth.admin_network_action, such as
// an appointed manager, may call the ops that check ConnectAction.
func TestConnectAdmitsAnAdminNetworkContract(t *testing.T) {
	userID, nodeID, manager := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := connectWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)

	indexPermit(t, authority, nodeID, manager, adminNetworkType, 0)

	if !authority.Authorize(ctx, connectAction(manager)) {
		t.Fatal("an admin_network permit must cover ConnectAction")
	}
}

// TestAdminNetworkLinkGivesConnectAction pins what the deny-list of
// authmod.RequestablePermit leaves open: Privileged node p answers a request
// of host h for AdminNetwork with the link p → h, delegable one hop. On p, h
// and the app h passes the permit to then hold ConnectAction, which no request
// may name.
//
// why h is no member: a member holds ConnectAction as itself
// (AuthorizeMemberConnect), which would hide the rule pinned here.
func TestAdminNetworkLinkGivesConnectAction(t *testing.T) {
	userID, p := astral.GenerateIdentity(), astral.GenerateIdentity()
	h, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := connectWalk(t, userID, p)
	ctx := astral.NewContext(nil)

	indexPermit(t, authority, p, h, adminNetworkType, 1)
	indexPermit(t, authority, h, app, adminNetworkType, 0)

	for name, id := range map[string]*astral.Identity{"the host": h, "its app": app} {
		if !authority.Authorize(ctx, connectAction(id)) {
			t.Errorf("%v lacks ConnectAction on p through the admin_network link", name)
		}
	}
}

// TestAdminNetworkRefusesAConnectContract pins the converse: Connect does not
// imply AdminNetwork.
func TestAdminNetworkRefusesAConnectContract(t *testing.T) {
	userID, nodeID, peer := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := connectWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)

	indexPermit(t, authority, userID, peer, connectType, 0)

	if !authority.Authorize(ctx, connectAction(peer)) {
		t.Fatal("a connect_action permit from the user must cover ConnectAction")
	}
	if authority.Authorize(ctx, adminNetworkAction(peer)) {
		t.Fatal("a connect_action permit must not cover AdminNetwork")
	}
}

// TestConnectChainsThroughAdminNetwork pins what the actor is at each hop of
// a ConnectAction walk. At the caller's level the actor is the caller, and
// AdminNetwork implies Connect for it. At a contract link the actor is the
// link's issuer: the user and this node admit Connect there, and neither a
// member nor AdminNetwork does, so a holder of an undelegable admin_network
// permit cannot hand ConnectAction on.
func TestConnectChainsThroughAdminNetwork(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()

	cases := []struct {
		name  string
		chain func(t *testing.T, a *authsrc.Module, caller *astral.Identity)
		want  bool
	}{
		{"a connect permit from the user", func(t *testing.T, a *authsrc.Module, caller *astral.Identity) {
			indexPermit(t, a, userID, caller, connectType, 0)
		}, true},
		{"a connect permit from this node", func(t *testing.T, a *authsrc.Module, caller *astral.Identity) {
			indexPermit(t, a, nodeID, caller, connectType, 0)
		}, true},
		{"admin_network delegated a hop by the user", func(t *testing.T, a *authsrc.Module, caller *astral.Identity) {
			manager := astral.GenerateIdentity()
			indexPermit(t, a, userID, manager, adminNetworkType, 1)
			indexPermit(t, a, manager, caller, adminNetworkType, 0)
		}, true},
		{"admin_network delegated past its permit", func(t *testing.T, a *authsrc.Module, caller *astral.Identity) {
			manager := astral.GenerateIdentity()
			indexPermit(t, a, userID, manager, adminNetworkType, 0)
			indexPermit(t, a, manager, caller, adminNetworkType, 0)
		}, false},
		{"connect from an undelegable admin_network holder", func(t *testing.T, a *authsrc.Module, caller *astral.Identity) {
			manager := astral.GenerateIdentity()
			indexPermit(t, a, userID, manager, adminNetworkType, 0)
			indexPermit(t, a, manager, caller, connectType, 0)
		}, false},
		{"connect from a delegable admin_network holder", func(t *testing.T, a *authsrc.Module, caller *astral.Identity) {
			manager := astral.GenerateIdentity()
			indexPermit(t, a, userID, manager, adminNetworkType, 1)
			indexPermit(t, a, manager, caller, connectType, 0)
		}, false},
		{"connect delegated a hop by the user", func(t *testing.T, a *authsrc.Module, caller *astral.Identity) {
			peer := astral.GenerateIdentity()
			indexPermit(t, a, userID, peer, connectType, 1)
			indexPermit(t, a, peer, caller, connectType, 0)
		}, true},
		{"connect delegated past its permit", func(t *testing.T, a *authsrc.Module, caller *astral.Identity) {
			peer := astral.GenerateIdentity()
			indexPermit(t, a, userID, peer, connectType, 0)
			indexPermit(t, a, peer, caller, connectType, 0)
		}, false},
		{"no permit", func(*testing.T, *authsrc.Module, *astral.Identity) {}, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			authority, _ := connectWalk(t, userID, nodeID)
			caller := astral.GenerateIdentity()
			c.chain(t, authority, caller)

			if got := authority.Authorize(astral.NewContext(nil), connectAction(caller)); got != c.want {
				t.Fatalf("Connect authorized %v; want %v", got, c.want)
			}
		})
	}
}

// TestConnectRefusesABannedAdminNetworkHolder: a caller the user banned is
// refused ConnectAction even though it holds an admin_network permit, because
// the veto runs before either Connect handler is asked.
func TestConnectRefusesABannedAdminNetworkHolder(t *testing.T) {
	userID, nodeID, manager := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)

	indexPermit(t, authority, userID, manager, adminNetworkType, 0)
	if !authority.Authorize(ctx, connectAction(manager)) {
		t.Fatal("an admin_network permit must cover ConnectAction before the ban")
	}

	seedBans(t, mod, sampleSigned(userID, manager))

	if authority.Authorize(ctx, connectAction(manager)) {
		t.Fatal("a banned admin_network holder must not hold ConnectAction")
	}
}

// TestExpelledMembersContractGrantsNothing: the ban veto, fed from SwarmState,
// refuses an expelled member at every hop of a walk: the member acting as
// itself, and the subject of a contract the member signed under a delegable
// permit from the user. A subject whose chain skips the member keeps its
// grant.
func TestExpelledMembersContractGrantsNothing(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, viaMember, direct := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)

	seedMember(t, authority, userID, member, time.Hour)
	indexPermit(t, authority, userID, member, adminNetworkType, 1)
	indexPermit(t, authority, member, viaMember, adminNetworkType, 0)
	indexPermit(t, authority, userID, direct, adminNetworkType, 0)
	for name, id := range map[string]*astral.Identity{"the member": member, "its subject": viaMember, "a direct subject": direct} {
		if !authority.Authorize(ctx, adminNetworkAction(id)) {
			t.Fatalf("%s lacks AdminNetwork before the ban", name)
		}
	}

	seedBans(t, mod, sampleSigned(userID, member))

	if authority.Authorize(ctx, adminNetworkAction(member)) {
		t.Error("the expelled member holds AdminNetwork as itself")
	}
	if authority.Authorize(ctx, adminNetworkAction(viaMember)) {
		t.Error("a contract the expelled member signed still grants AdminNetwork")
	}
	if !authority.Authorize(ctx, adminNetworkAction(direct)) {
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
// and a mod.nodes.connect_action contract it signs gives its subject nothing
// here, because the member clause answers only for the caller.
func TestConnectActionDelegatedByMemberIsRefused(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	member, outsider := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	ctx := astral.NewContext(nil)

	seedMember(t, authority, userID, member, time.Hour)
	indexPermit(t, authority, member, outsider, connectType, 0)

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
