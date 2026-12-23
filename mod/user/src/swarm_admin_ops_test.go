package user

import (
	"errors"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	dirapi "github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/mod/dir"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// adminOpsDir is a directory that resolves the names it holds and names the
// nodes it holds an alias for. Every other name and node is an error, as with
// the real directory.
type adminOpsDir struct {
	dir.Module
	names   map[string]*astral.Identity
	aliases map[string]string
}

func (d *adminOpsDir) ResolveIdentity(name string) (*astral.Identity, error) {
	if id, ok := d.names[name]; ok {
		return id, nil
	}
	return nil, errors.New("unknown name")
}

func (d *adminOpsDir) GetAlias(id *astral.Identity) (string, error) {
	if alias, ok := d.aliases[id.String()]; ok {
		return alias, nil
	}
	return "", errors.New("no alias")
}

// adminOpsFixture is a node whose authority grants every action and records
// each one, and whose directory is dir. A nil userID leaves the node unclaimed.
type adminOpsFixture struct {
	*receiverFixture
	authority *recordingAuth
	dir       *adminOpsDir
}

func newAdminOpsFixture(t *testing.T, userID *astral.Identity) *adminOpsFixture {
	t.Helper()

	f := &adminOpsFixture{
		receiverFixture: newReceiverFixture(t, userID),
		dir:             &adminOpsDir{names: map[string]*astral.Identity{}, aliases: map[string]string{}},
	}
	f.authority = &recordingAuth{Module: f.auth, verdict: true}
	f.mod.Deps.Auth = f.authority
	f.mod.Deps.Dir = f.dir
	f.mod.Deps.Crypto = signingCrypto{}
	return f
}

// route routes op as a local call from the user and returns what it answered.
func (f *adminOpsFixture) route(t *testing.T, op any, queryString string) []astral.Object {
	t.Helper()

	q := query.New(astral.GenerateIdentity(), f.nodeID, queryString, nil)
	objs, err := routeOp(t, op, q, astral.OriginLocal, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireNotAsked fails unless the op asked auth for no action.
func (f *adminOpsFixture) requireNotAsked(t *testing.T) {
	t.Helper()
	if asked := f.authority.recorded(); len(asked) != 0 {
		t.Fatalf("asked %v; want no authorization", asked)
	}
}

// requireNoBans fails if SwarmState holds a ban of the user.
func (f *adminOpsFixture) requireNoBans(t *testing.T) {
	t.Helper()
	if bans := f.mod.expulsionsBy(f.userID); len(bans) != 0 {
		t.Fatalf("stored %v; want no ban", bans)
	}
}

// requireEnd fails unless the last of objs is EOS, and returns the objects
// before it.
func requireEnd(t *testing.T, objs []astral.Object) []astral.Object {
	t.Helper()
	if len(objs) == 0 {
		t.Fatal("the op answered nothing; want EOS")
	}
	if _, ok := objs[len(objs)-1].(*astral.EOS); !ok {
		t.Fatalf("the op ended with %v; want EOS", objs[len(objs)-1])
	}
	return objs[:len(objs)-1]
}

// TestAdminOpsRefuseAnUnclaimedNode: an op that answers for the swarm of the
// active contract refuses a node with none before it authorizes anything.
func TestAdminOpsRefuseAnUnclaimedNode(t *testing.T) {
	for _, c := range []struct {
		name  string
		op    func(*Module) any
		query string
	}{
		{"user.expel", func(m *Module) any { return m.OpExpel }, "user.expel?identity=peer"},
		{"user.list_expelled", func(m *Module) any { return m.OpListExpelled }, "user.list_expelled"},
		{"user.swarm_status", func(m *Module) any { return m.OpSwarmStatus }, "user.swarm_status"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAdminOpsFixture(t, nil)
			f.dir.names["peer"] = astral.GenerateIdentity()

			objs := f.route(t, c.op(f.mod), c.query)

			requireRefusal(t, objs, user.ErrNoActiveContract.Error())
			f.requireNotAsked(t)
		})
	}
}

// TestExpelRefusesAnUnresolvableName: a name that resolves to nothing or to
// the zero identity names no node, and is refused before authorization.
func TestExpelRefusesAnUnresolvableName(t *testing.T) {
	for _, c := range []struct {
		name string
		want error
	}{
		{"nobody", dirapi.ErrUnknownIdentity},
		{"anyone", astral.ErrZeroIdentity},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAdminOpsFixture(t, astral.GenerateIdentity())
			f.dir.names["anyone"] = astral.Anyone

			objs := f.route(t, f.mod.OpExpel, "user.expel?identity="+c.name)

			requireRefusal(t, objs, c.want.Error())
			f.requireNotAsked(t)
			f.requireNoBans(t)
		})
	}
}

// TestOpExpelRefusesTheSwarmUser: an authorized caller that names the user of
// the swarm is refused, and no ban is stored.
func TestOpExpelRefusesTheSwarmUser(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newAdminOpsFixture(t, userID)
	f.dir.names["user"] = userID

	objs := f.route(t, f.mod.OpExpel, "user.expel?identity=user")

	requireRefusal(t, objs, usermod.ErrExpelSwarmUser.Error())
	if asked := f.authority.recorded(); len(asked) != 1 {
		t.Fatalf("asked %v; want one authorization", asked)
	}
	f.requireNoBans(t)
	if head := f.mod.swarmState.Head(); head != 0 {
		t.Fatalf("the swarm state holds %d entries; want none", head)
	}
}

// TestExpelAsksForTheExpelActionOnTheNode: the action user.expel authorizes
// names the caller and the resolved node, and the signed ban the op answers
// names the node and the user, and is the ban the swarm holds.
func TestExpelAsksForTheExpelActionOnTheNode(t *testing.T) {
	userID, peer := astral.GenerateIdentity(), astral.GenerateIdentity()
	f := newAdminOpsFixture(t, userID)
	f.dir.names["peer"] = peer

	objs := f.route(t, f.mod.OpExpel, "user.expel?identity=peer")

	if len(objs) != 1 {
		t.Fatalf("the op answered %v; want one ban", objs)
	}
	ban, ok := objs[0].(*user.SignedExpulsion)
	if !ok || !ban.Subject.IsEqual(peer) || !ban.Issuer.IsEqual(userID) {
		t.Fatalf("the op answered %v; want the ban of %v by %v", objs[0], peer, userID)
	}
	asked := f.authority.recorded()
	if len(asked) != 1 {
		t.Fatalf("asked %v; want one authorization", asked)
	}
	a, ok := asked[0].(*user.ExpelNodeAction)
	if !ok || !a.SubjectID.IsEqual(peer) {
		t.Fatalf("asked %v; want the expel_node action on %v", asked[0], peer)
	}
	if held := f.mod.expulsionsBy(userID); len(held) != 1 || !held[0].Subject.IsEqual(peer) {
		t.Fatalf("the swarm holds %v; want the ban of %v", held, peer)
	}
}

// TestListExpelledStreamsEOSAloneWithoutBans: a swarm that expelled no node
// streams EOS and nothing else.
func TestListExpelledStreamsEOSAloneWithoutBans(t *testing.T) {
	f := newAdminOpsFixture(t, astral.GenerateIdentity())

	objs := f.route(t, f.mod.OpListExpelled, "user.list_expelled")

	if rest := requireEnd(t, objs); len(rest) != 0 {
		t.Fatalf("the op streamed %v; want no ban", rest)
	}
}

// memberStream is a swarm of the user that holds the node itself, the
// member linked and the member unlinked, in a fixture whose directory names
// no one.
type memberStream struct {
	*adminOpsFixture
	linked, unlinked *astral.Identity
}

func newMemberStream(t *testing.T) *memberStream {
	t.Helper()

	f := newAdminOpsFixture(t, astral.GenerateIdentity())
	s := &memberStream{adminOpsFixture: f, linked: astral.GenerateIdentity(), unlinked: astral.GenerateIdentity()}
	for _, node := range []*astral.Identity{f.nodeID, s.linked, s.unlinked} {
		f.seedMember(nodeContract(f.userID, node))
	}
	f.nodes.linked = []*astral.Identity{f.nodeID, s.linked}
	return s
}

// TestListSiblingsStreamsTheLinkedMembersAlone: user.list_siblings streams the
// members that have a link, leaving out the node itself and every member
// without a link, and ends with EOS.
func TestListSiblingsStreamsTheLinkedMembersAlone(t *testing.T) {
	s := newMemberStream(t)

	objs := requireEnd(t, s.route(t, s.mod.OpListSiblings, "user.list_siblings"))

	if len(objs) != 1 {
		t.Fatalf("the op streamed %v; want the linked sibling", objs)
	}
	if id, ok := objs[0].(*astral.Identity); !ok || !id.IsEqual(s.linked) {
		t.Fatalf("the op streamed %v; want %v", objs[0], s.linked)
	}
	asked := s.authority.recorded()
	if len(asked) != 1 {
		t.Fatalf("asked %v; want one authorization", asked)
	}
	if _, ok := asked[0].(*user.SeeSwarmAction); !ok {
		t.Fatalf("asked %v; want the see_swarm action", asked[0])
	}
}

// TestListSiblingsOnAnUnclaimedNodeStreamsEOSAlone: a node without a swarm has
// no siblings, and answers an authorized caller with EOS alone.
func TestListSiblingsOnAnUnclaimedNodeStreamsEOSAlone(t *testing.T) {
	f := newAdminOpsFixture(t, nil)

	objs := f.route(t, f.mod.OpListSiblings, "user.list_siblings")

	if rest := requireEnd(t, objs); len(rest) != 0 {
		t.Fatalf("the op streamed %v; want no sibling", rest)
	}
}

// TestSwarmStatusStreamsEveryActiveNode: user.swarm_status streams one entry
// per active node, with its alias when the directory holds one and its link
// state, then EOS.
func TestSwarmStatusStreamsEveryActiveNode(t *testing.T) {
	s := newMemberStream(t)
	s.dir.aliases[s.linked.String()] = "a"

	objs := requireEnd(t, s.route(t, s.mod.OpSwarmStatus, "user.swarm_status"))

	got := map[string]*user.SwarmMember{}
	for _, obj := range objs {
		m, ok := obj.(*user.SwarmMember)
		if !ok {
			t.Fatalf("the op streamed %v; want a swarm member", obj)
		}
		got[m.Identity.String()] = m
	}
	if len(objs) != 3 || len(got) != 3 {
		t.Fatalf("the op streamed %v; want one entry per node", objs)
	}
	for _, c := range []struct {
		node   *astral.Identity
		alias  string
		linked bool
	}{
		{s.nodeID, "", true},
		{s.linked, "a", true},
		{s.unlinked, "", false},
	} {
		m := got[c.node.String()]
		if m == nil || string(m.Alias) != c.alias || bool(m.Linked) != c.linked {
			t.Errorf("entry of %v is %v; want alias %q, linked %v", c.node, m, c.alias, c.linked)
		}
	}
}

// TestSwarmStatusLeavesOutAnExpelledNode: a node the user expelled is no
// active node and is absent from the stream.
func TestSwarmStatusLeavesOutAnExpelledNode(t *testing.T) {
	s := newMemberStream(t)
	s.seedBan(s.unlinked)

	objs := requireEnd(t, s.route(t, s.mod.OpSwarmStatus, "user.swarm_status"))

	nodes := []*astral.Identity{}
	for _, obj := range objs {
		m, ok := obj.(*user.SwarmMember)
		if !ok {
			t.Fatalf("the op streamed %v; want a swarm member", obj)
		}
		nodes = append(nodes, m.Identity)
	}
	if len(nodes) != 2 || slices.ContainsFunc(nodes, s.unlinked.IsEqual) {
		t.Fatalf("the op streamed %v; want the node and the linked member alone", nodes)
	}
}

// TestAdoptRefusesAnInvalidPowerList: a power the user module does not know,
// and a power named twice, are refused before the node is resolved or
// authorization is asked.
func TestAdoptRefusesAnInvalidPowerList(t *testing.T) {
	for _, c := range []struct {
		name, powers, want string
	}{
		{"unknown", "bogus", `"bogus" is not a power`},
		{"twice", "manage_swarm,manage_swarm", `power "manage_swarm" named twice`},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAdminSwarmFixture(t)
			before := SwarmIDsForTest(f.mod.swarmState)

			q := query.New(f.userID, f.nodeID, "user.adopt?node=target&powers="+c.powers, nil)
			objs, err := routeOp(t, f.mod.OpAdopt, q, astral.OriginLocal, nil)
			if err != nil {
				t.Fatalf("route: %v", err)
			}

			requireRefusal(t, objs, c.want)
			f.requireUnchanged(t, before)
			f.requireNotAsked(t)
		})
	}
}

// TestAdoptAsksForTheRolesOfTheNamedPowers: the action the caller is refused
// names a role for each power of the list, in the order the list sorts to.
func TestAdoptAsksForTheRolesOfTheNamedPowers(t *testing.T) {
	f := newAdminSwarmFixture(t)
	f.authority.verdict = false
	before := SwarmIDsForTest(f.mod.swarmState)

	q := query.New(f.userID, f.nodeID, "user.adopt?node=target&powers=manage_user_data,manage_swarm", nil)
	objs, err := routeOp(t, f.mod.OpAdopt, q, astral.OriginLocal, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	f.requireRefused(t, objs, auth.ErrNotPermitted, before)
	asked := f.authority.recorded()
	if len(asked) != 1 {
		t.Fatalf("asked %v; want one authorization", asked)
	}
	a, ok := asked[0].(*user.AdoptNodeAction)
	want := []astral.String8{
		astral.String8(user.SwarmManagerRole{}.ObjectType()),
		astral.String8(user.SwarmTrustedMemberRole{}.ObjectType()),
	}
	if !ok || !slices.Equal(a.Powers, want) {
		t.Fatalf("asked %v; want the adopt_node action with the roles %q", asked[0], want)
	}
}
