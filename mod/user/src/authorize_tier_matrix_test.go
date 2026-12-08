package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	authmod "github.com/astralp2p/astrald/mod/auth"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	vfssrc "github.com/astralp2p/astrald/mod/vfs/src"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// tierWorld is a claimed node with the real auth module, the handlers
// addAuthorizers registers, the real vfs module's handlers and the ban veto,
// over memberships indexed as a sibling sync leaves them.
//
// The columns of the tier tests are its identities:
//   - user: the active contract's issuer;
//   - node: this node, claimed by the real claim contract;
//   - privileged: a sibling claimed by the real claim contract, Privileged;
//   - trusted, member: siblings adopted at Trusted and at Member;
//   - expelled: a Privileged sibling the user expelled;
//   - lapsed: a sibling whose only membership, Privileged, expired;
//   - other: a Privileged node of another user;
//   - stranger: an identity holding nothing.
//
// legacy holds a legacy management contract, user.NewNodeContract(true), and
// no membership.
type tierWorld struct {
	t         *testing.T
	authority *authsrc.Module
	mod       *Module

	user, node, privileged, trusted, member   *astral.Identity
	expelled, lapsed, other, stranger, legacy *astral.Identity

	// vfs names a VFS this node does not hold; no evaluator answers for it.
	vfs *astral.Identity
}

// tierColumns names the matrix columns, in the order of tierWorld.columns.
var tierColumns = []string{"user", "node", "privileged", "trusted", "member", "expelled", "lapsed", "other", "stranger"}

func (w *tierWorld) columns() []*astral.Identity {
	return []*astral.Identity{w.user, w.node, w.privileged, w.trusted, w.member, w.expelled, w.lapsed, w.other, w.stranger}
}

// nodesSelfRelay stands in for the nodes module's RelayFor rule
// (mod/nodes/src/authorizers.go): a node relays for its own identity.
//
// why a stand-in: the identity-lending rows walk RelayFor to its end, and the
// nodes module is not loaded here.
func nodesSelfRelay(_ *astral.Context, a *nodes.RelayForAction) bool {
	return a.Actor().IsEqual(a.ForID)
}

func newTierWorld(t *testing.T) *tierWorld {
	t.Helper()

	w := &tierWorld{t: t}
	ids := []**astral.Identity{&w.user, &w.node, &w.privileged, &w.trusted, &w.member,
		&w.expelled, &w.lapsed, &w.other, &w.stranger, &w.legacy}
	for _, id := range ids {
		*id = astral.GenerateIdentity()
	}

	// why silent: an index lookup of a new contract logs "record not found".
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	l := log.New(w.node)
	l.SetFilter(func(*log.Entry) bool { return false })

	loaded, err := authsrc.Loader{}.Load(&identityNode{id: w.node}, connectAssets{db: gdb}, l)
	if err != nil {
		t.Fatalf("load auth: %v", err)
	}
	w.authority = loaded.(*authsrc.Module)
	w.authority.Crypto = connectVerifier{}

	w.mod = banModule(t, w.user)
	w.mod.node = &identityNode{id: w.node}
	w.mod.log = l
	w.mod.Deps.Auth = w.authority
	w.mod.addAuthorizers()
	w.authority.AddVeto(w.mod.isBanned)
	w.authority.Add(authmod.Func[*nodes.RelayForAction](nodesSelfRelay))
	w.addVFSHandlers(l)

	w.index(newClaimContract(w.user, w.node))
	w.index(newClaimContract(w.user, w.privileged))
	w.index(user.NewMembership(w.user, w.trusted, user.TierTrusted, time.Hour))
	w.index(user.NewMembership(w.user, w.member, user.TierMember, time.Hour))
	w.index(newClaimContract(w.user, w.expelled))
	w.index(user.NewMembership(w.user, w.lapsed, user.TierPrivilegedMember, -time.Hour))
	w.index(newClaimContract(astral.GenerateIdentity(), w.other))

	legacy, err := user.NewNodeContract(w.user, w.legacy, true, time.Hour)
	if err != nil {
		t.Fatalf("legacy contract: %v", err)
	}
	w.index(legacy)

	if err := w.mod.db.StoreExpulsion(sampleSigned(w.user, w.expelled)); err != nil {
		t.Fatalf("store expulsion: %v", err)
	}
	w.mod.refreshBans()

	return w
}

// addVFSHandlers loads the real vfs module on this node, over a store of its
// own, and registers its handlers of the three vfs actions as its
// addAuthorizers does: none NodeLocal.
//
// why the real module: the VFS rows' user and this-node cells are its root
// caller rule, and its handlers answer beside the Privileged VFS clauses.
// why registered here: addAuthorizers is unexported in mod/vfs/src.
func (w *tierWorld) addVFSHandlers(l *log.Logger) {
	w.t.Helper()

	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		w.t.Fatalf("open vfs db: %v", err)
	}
	loaded, err := vfssrc.Loader{}.Load(&identityNode{id: w.node}, connectAssets{db: gdb}, l)
	if err != nil {
		w.t.Fatalf("load vfs: %v", err)
	}
	vfs := loaded.(*vfssrc.Module)
	vfs.Auth = w.authority
	vfs.User = w.mod

	w.vfs = astral.GenerateIdentity()
	w.authority.Add(
		authmod.Func[*vfsapi.ReadAction](vfs.AuthorizeReadAction),
		authmod.Func[*vfsapi.WriteAction](vfs.AuthorizeWriteAction),
		authmod.Func[*vfsapi.ManageAction](vfs.AuthorizeManageAction),
	)
}

// index indexes c with signatures the test verifier accepts.
func (w *tierWorld) index(c *auth.Contract) {
	w.t.Helper()

	sig := &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("unchecked")}
	sc := &auth.SignedContract{Contract: c, IssuerSig: sig, SubjectSig: sig}
	if err := w.authority.IndexContract(astral.NewContext(nil), sc); err != nil {
		w.t.Fatalf("index contract: %v", err)
	}
}

// grant indexes an issuer→subject contract with one permit for action,
// delegable delegation hops further. A ServiceDiscovery permit carries the
// scope of the action's service, and a VFS read or write permit the action's
// VFS, since an unconstrained one covers nothing.
func (w *tierWorld) grant(issuer, subject *astral.Identity, action astral.Object, delegation uint8) {
	w.t.Helper()

	sc := permitContract(issuer, subject, action.ObjectType())
	permit := sc.Permits[0]
	permit.Delegation = astral.Uint8(delegation)
	var constraint astral.Object
	switch a := action.(type) {
	case *services.ServiceDiscoveryAction:
		constraint = &services.DiscoveryScope{Rules: []*services.DiscoveryRule{{Services: []astral.String8{a.Service}}}}
	case *vfsapi.ReadAction:
		constraint = a.VFSID
	case *vfsapi.WriteAction:
		constraint = a.VFSID
	}
	if constraint != nil {
		permit.Constraints = astral.NewBundle()
		if err := permit.Constraints.Append(constraint); err != nil {
			w.t.Fatalf("append constraint: %v", err)
		}
	}
	if err := w.authority.IndexContract(astral.NewContext(nil), sc); err != nil {
		w.t.Fatalf("index contract: %v", err)
	}
}

func (w *tierWorld) authorize(a auth.ActionObject) bool {
	return w.authority.Authorize(astral.NewContext(nil), a)
}

// tierRow is one action of the matrix: how to build it for an actor, and the
// verdict per column, one 'Y' or 'N' per tierColumns entry. A row that is not
// an auth action sets admits instead of action.
type tierRow struct {
	name   string
	action func(w *tierWorld, actor *astral.Identity) auth.ActionObject
	admits func(w *tierWorld, actor *astral.Identity) bool
	want   string
}

// verdict answers the row for actor.
func (r tierRow) verdict(w *tierWorld, actor *astral.Identity) bool {
	if r.admits != nil {
		return r.admits(w, actor)
	}
	return w.authorize(r.action(w, actor))
}

func newAction(actor *astral.Identity) auth.Action { return auth.NewAction(actor) }

// tierRows are the matrix rows after phase 3: a Member keeps connectivity and
// the swarm reads only; Trusted adds object reads; Privileged keeps the
// member-wide rules, network administration and service discovery included,
// and adds this node's state, its blueprints, and VFS reads and writes.
//
//	columns: user node privileged trusted member expelled lapsed other stranger
func tierRows() []tierRow {
	return []tierRow{
		{"RelayFor as the user", func(w *tierWorld, a *astral.Identity) auth.ActionObject {
			return &nodes.RelayForAction{Action: newAction(a), ForID: w.user}
		}, nil, "YNNNNNNNN"},
		{"Sudo as the user", func(w *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.SudoAction{Action: newAction(a), AsID: w.user}
		}, nil, "YNNNNNNNN"},
		{"ConnectAction", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &nodes.ConnectAction{Action: newAction(a)}
		}, nil, "YYYYYNNNN"},
		{"AdminNetwork", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.AdminNetworkAction{Action: newAction(a)}
		}, nil, "YYYNNNNNN"},
		{"SeeSwarm", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &user.SeeSwarmAction{Action: newAction(a)}
		}, nil, "YYYYYNNNN"},
		{"AdminSwarm", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &user.AdminSwarmAction{Action: newAction(a)}
		}, nil, "YNNNNNNNN"},
		{"SeeObjects", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.SeeObjectsAction{Action: newAction(a)}
		}, nil, "YYYYNNNNN"},
		{"StoreObjects", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.StoreObjectsAction{Action: newAction(a)}
		}, nil, "YYNNNNNNN"},
		{"AdminObjects", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.AdminObjectsAction{Action: newAction(a)}
		}, nil, "YYNNNNNNN"},
		// note: this node is Privileged and still refused; a token-less local
		// caller is promoted to it.
		{"ServiceDiscovery on this node", func(w *tierWorld, a *astral.Identity) auth.ActionObject {
			return &services.ServiceDiscoveryAction{Action: newAction(a), Service: "player", NodeID: w.node}
		}, nil, "YNYNNNNNN"},
		{"ServiceDiscovery on another node", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &services.ServiceDiscoveryAction{Action: newAction(a), Service: "player", NodeID: astral.GenerateIdentity()}
		}, nil, "YNNNNNNNN"},
		{"ServeObjects as the indexer", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.ServeObjectsAction{Action: newAction(a), Role: auth.RoleIndexer}
		}, nil, "YNNNNNNNN"},
		{"SeeNodeState", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.SeeNodeStateAction{Action: newAction(a)}
		}, nil, "YYYNNNNNN"},
		{"UseBlueprints", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.UseBlueprintsAction{Action: newAction(a)}
		}, nil, "YYYNNNNNN"},
		{"AdminManageApps", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.AdminManageAppsAction{Action: newAction(a)}
		}, nil, "YYNNNNNNN"},
		{"ConfigureNodeState", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.ConfigureNodeStateAction{Action: newAction(a)}
		}, nil, "YYNNNNNNN"},
		{"ServeApps", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &auth.ServeAppsAction{Action: newAction(a)}
		}, nil, "YYNNNNNNN"},
		{"Shell", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &shell.ShellAction{Action: newAction(a)}
		}, nil, "YYNNNNNNN"},
		// note: the user and this node are vfs's root callers; Privileged alone
		// reads and writes a VFS of this node, and no tier manages one (matrix,
		// operator 2026-12-08).
		{"VFS read", func(w *tierWorld, a *astral.Identity) auth.ActionObject {
			return &vfsapi.ReadAction{Action: newAction(a), VFSID: w.vfs}
		}, nil, "YYYNNNNNN"},
		{"VFS write", func(w *tierWorld, a *astral.Identity) auth.ActionObject {
			return &vfsapi.WriteAction{Action: newAction(a), VFSID: w.vfs}
		}, nil, "YYYNNNNNN"},
		{"VFS manage", func(_ *tierWorld, a *astral.Identity) auth.ActionObject {
			return &vfsapi.ManageAction{Action: newAction(a)}
		}, nil, "YYNNNNNNN"},
		// note: the nodes module admits a relayer by IsSwarmMember
		// (mod/nodes/src/authorizers.go admitsRelayer), which counts every
		// tier; the user is no node and relays nothing.
		{"Relayer admission", nil, func(w *tierWorld, a *astral.Identity) bool {
			return w.mod.IsSwarmMember(a)
		}, "NYYYYNNNN"},
	}
}

// TestTierMatrix asks the real auth module, at the first level of the walk,
// every action of the matrix for every column. Each cell is asserted, so a
// change to any rule fails the cells it flips.
func TestTierMatrix(t *testing.T) {
	w := newTierWorld(t)

	for _, row := range tierRows() {
		if len(row.want) != len(tierColumns) {
			t.Fatalf("%s: %d cells; want %d", row.name, len(row.want), len(tierColumns))
		}
		for i, actor := range w.columns() {
			want := row.want[i] == 'Y'
			if got := row.verdict(w, actor); got != want {
				t.Errorf("%s, %s: authorized %v; want %v", row.name, tierColumns[i], got, want)
			}
		}
	}
}

// TestTierMatrixFixtureTiers pins the fixture the matrix reads: each column
// holds the tier its name says, and the legacy holder is no member.
func TestTierMatrixFixtureTiers(t *testing.T) {
	w := newTierWorld(t)

	want := map[*astral.Identity]user.Tier{
		w.node:       user.TierPrivilegedMember,
		w.privileged: user.TierPrivilegedMember,
		w.trusted:    user.TierTrusted,
		w.member:     user.TierMember,
	}
	for i, id := range w.columns() {
		tier, ok := w.mod.TierOf(id)
		if wt, member := want[id]; member != ok || tier != wt {
			t.Errorf("%s: TierOf %q, %v; want %q, %v", tierColumns[i], tier, ok, wt, member)
		}
	}
	if tier, ok := w.mod.TierOf(w.legacy); ok {
		t.Errorf("legacy: TierOf %q; want no tier", tier)
	}
}
