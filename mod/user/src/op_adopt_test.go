package user

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/dir"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// adminSwarmFixture is a claimed, ready member for the ops that ask for the
// AdminSwarm action over a node they name (user.adopt, user.introduce). Its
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

// TestAdoptRefusesCallerWithoutAdminSwarm: a caller that auth refuses the
// AdminSwarm action on the target gets auth.ErrNotPermitted, and the action
// it was asked names the caller and the target.
func TestAdoptRefusesCallerWithoutAdminSwarm(t *testing.T) {
	f := newAdminSwarmFixture(t)
	f.authority.verdict = false
	before := SwarmIDsForTest(f.mod.swarmState)

	f.requireRefused(t, f.adopt(t, astral.OriginLocal, "target"), auth.ErrNotPermitted, before)

	asked := f.authority.recorded()
	if len(asked) != 1 {
		t.Fatalf("asked %v; want one authorization", asked)
	}
	a, ok := asked[0].(*userapi.AdminSwarmAction)
	if !ok || !a.Actor().IsEqual(f.userID) || !a.Subject.IsEqual(f.target) {
		t.Fatalf("asked %v; want the AdminSwarm action of %v on %v", asked, f.userID, f.target)
	}
}

// actionAuth answers each authorization with allow. Any other method panics
// (recordingAuth).
type actionAuth struct {
	*recordingAuth
	allow func(auth.ActionObject) bool
}

func (a actionAuth) Authorize(_ *astral.Context, action auth.ActionObject) bool {
	return a.allow(action)
}

// TestMayAdoptAdmitsTheUserTheNodeAndItsManager: the user passes on the
// AdminSwarm action. This node and its manager pass on this node's
// manage_swarm power, and fail without it. Any other caller fails.
func TestMayAdoptAdmitsTheUserTheNodeAndItsManager(t *testing.T) {
	f := newAdminSwarmFixture(t)
	manager := astral.GenerateIdentity()
	f.mod.Sys = &tokenIssuer{manager: manager}

	for _, c := range []struct {
		name    string
		caller  *astral.Identity
		manages bool
		want    bool
	}{
		{"the user", f.userID, false, true},
		{"this node", f.nodeID, true, true},
		{"the manager", manager, true, true},
		{"another caller", astral.GenerateIdentity(), true, false},
		{"the zero identity", astral.Anyone, true, false},
		{"this node without the power", f.nodeID, false, false},
		{"the manager without the power", manager, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.mod.Auth = actionAuth{recordingAuth: f.authority, allow: func(action auth.ActionObject) bool {
				switch a := action.(type) {
				case *userapi.AdminSwarmAction:
					return a.Actor().IsEqual(f.userID) && a.Subject.IsEqual(f.target)
				case *userapi.ManageSwarmAction:
					return c.manages && a.Actor().IsEqual(f.nodeID)
				}
				return false
			}}
			if got := f.mod.mayAdopt(astral.NewContext(nil), c.caller, f.target); got != c.want {
				t.Fatalf("mayAdopt(%v) = %v; want %v", c.caller, got, c.want)
			}
		})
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
