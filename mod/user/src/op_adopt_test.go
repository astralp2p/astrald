package user

import (
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/dir"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// adminSwarmFixture is a claimed, ready member for the ops that ask for an
// action over a node they name (user.adopt, user.introduce). Its
// directory names another node "target", the swarm's user "user", the zero
// identity "anyone" and itself "self", its authority grants every action
// and records each one, and it appointed no manager. Its node routes no
// query, so a refusal that lets the op reach the target fails the test.
type adminSwarmFixture struct {
	*carryFixture
	authority *recordingAuth
	target    *astral.Identity
}

func newAdminSwarmFixture(t *testing.T) *adminSwarmFixture {
	t.Helper()
	f := &adminSwarmFixture{carryFixture: newCarryFixture(t), target: astral.GenerateIdentity()}
	f.authority = &recordingAuth{Module: f.auth, verdict: true}
	f.mod.Auth = f.authority
	f.mod.Sys = &tokenIssuer{}
	f.mod.Dir = &namedDir{names: map[string]*astral.Identity{
		"target": f.target,
		"user":   f.userID,
		"anyone": astral.Anyone,
		"self":   f.nodeID,
	}}
	return f
}

// adopt routes user.adopt of node from the user with origin and returns what
// the op answered.
func (f *adminSwarmFixture) adopt(t *testing.T, origin, node string) []astral.Object {
	t.Helper()
	q := query.New(f.userID, f.nodeID, "user.adopt?node="+node, nil)
	objs, err := routeOp(t, f.mod.OpAdopt, q, origin, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// introduce routes user.introduce of node from caller with origin and returns
// what the op answered.
func (f *adminSwarmFixture) introduce(t *testing.T, caller *astral.Identity, origin, node string) []astral.Object {
	t.Helper()
	q := query.New(caller, f.nodeID, "user.introduce?identity="+node, nil)
	objs, err := routeOp(t, f.mod.OpIntroduce, q, origin, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireRefused fails unless objs is the refusal want and the set holds the
// entries before, and nothing new.
func (f *adminSwarmFixture) requireRefused(t *testing.T, objs []astral.Object, want error, before []*astral.ObjectID) {
	t.Helper()
	requireRefusal(t, objs, want.Error())
	f.requireUnchanged(t, before)
}

// requireNotAsked fails unless the op asked auth for no action.
func (f *adminSwarmFixture) requireNotAsked(t *testing.T) {
	t.Helper()
	if asked := f.authority.recorded(); len(asked) != 0 {
		t.Fatalf("asked %v; want no authorization", asked)
	}
}

// TestAdoptRefusesNetworkOrigin: user.adopt that a member relays as the user
// arrives with the network origin and is refused before authorization.
func TestAdoptRefusesNetworkOrigin(t *testing.T) {
	f := newAdminSwarmFixture(t)
	before := SwarmIDsForTest(f.mod.swarmState)

	objs := f.adopt(t, astral.OriginNetwork, "target")

	f.requireRefused(t, objs, astral.NewErrOriginNotAllowed(astral.OriginNetwork), before)
	f.requireNotAsked(t)
}

// TestAdoptRefusesCallerWithoutAdoptNode: a caller that auth refuses the
// adopt_node action on the target gets auth.ErrNotPermitted, and the action
// it was asked names the caller, the target and no power.
func TestAdoptRefusesCallerWithoutAdoptNode(t *testing.T) {
	f := newAdminSwarmFixture(t)
	f.authority.verdict = false
	before := SwarmIDsForTest(f.mod.swarmState)

	f.requireRefused(t, f.adopt(t, astral.OriginLocal, "target"), auth.ErrNotPermitted, before)

	asked := f.authority.recorded()
	if len(asked) != 1 {
		t.Fatalf("asked %v; want one authorization", asked)
	}
	a, ok := asked[0].(*userapi.AdoptNodeAction)
	if !ok || !a.Actor().IsEqual(f.userID) || !a.NodeID.IsEqual(f.target) || len(a.Powers) != 0 {
		t.Fatalf("asked %v; want the adopt_node action of %v on %v", asked, f.userID, f.target)
	}
}

// TestAdoptActionNamesTheRolesOfThePowers: the adopt_node action names the
// role each power word names.
func TestAdoptActionNamesTheRolesOfThePowers(t *testing.T) {
	a := adoptAction(astral.GenerateIdentity(), astral.GenerateIdentity(), []string{"manage_swarm", "manage_user_data"})
	want := []astral.String8{
		astral.String8(userapi.SwarmManagerRole{}.ObjectType()),
		astral.String8(userapi.SwarmTrustedMemberRole{}.ObjectType()),
	}
	if !slices.Equal(a.Powers, want) {
		t.Fatalf("Powers %q; want %q", a.Powers, want)
	}
}

// TestAdoptRefusesZeroSelfAndUnknownNode: a name that resolves to nothing, to
// the zero identity or to this node is refused before authorization.
func TestAdoptRefusesZeroSelfAndUnknownNode(t *testing.T) {
	for _, c := range []struct {
		node string
		want error
	}{
		{"nobody", dir.ErrUnknownIdentity},
		{"anyone", astral.ErrZeroIdentity},
		{"self", userapi.ErrJoinSelf},
	} {
		t.Run(c.node, func(t *testing.T) {
			f := newAdminSwarmFixture(t)
			before := SwarmIDsForTest(f.mod.swarmState)

			f.requireRefused(t, f.adopt(t, astral.OriginLocal, c.node), c.want, before)
			f.requireNotAsked(t)
		})
	}
}

// TestAdoptRefusesTargetThatIsAlreadyAMember: a target whose membership in
// force the set holds is refused, and so is an expelled target that holds
// one.
func TestAdoptRefusesTargetThatIsAlreadyAMember(t *testing.T) {
	f := newAdminSwarmFixture(t)
	f.add(t, nodeContract(f.userID, f.target))
	before := SwarmIDsForTest(f.mod.swarmState)
	f.requireRefused(t, f.adopt(t, astral.OriginLocal, "target"), usermod.ErrNodeAlreadyMember, before)

	f.add(t, sampleSignedValid(f.userID, f.target))
	before = SwarmIDsForTest(f.mod.swarmState)
	f.requireRefused(t, f.adopt(t, astral.OriginLocal, "target"), userapi.ErrExpelled, before)
}

// TestAdoptRefusesUnclaimedNode: a node without an active contract has no
// swarm to bring a node into.
func TestAdoptRefusesUnclaimedNode(t *testing.T) {
	f := newAdminSwarmFixture(t)
	if err := f.mod.config.ActiveContract.Clear(f.mod.ctx); err != nil {
		t.Fatal(err)
	}
	before := SwarmIDsForTest(f.mod.swarmState)

	f.requireRefused(t, f.adopt(t, astral.OriginLocal, "target"), userapi.ErrNoActiveContract, before)
}
