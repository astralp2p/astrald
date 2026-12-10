package user

import (
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// verdictIndexAuth is an auth index that answers every action with verdict
// and records the actions it is asked for.
type verdictIndexAuth struct {
	*indexAuth
	verdict bool

	mu    sync.Mutex
	asked []auth.ActionObject
}

func (a *verdictIndexAuth) Authorize(_ *astral.Context, action auth.ActionObject) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = append(a.asked, action)
	return a.verdict
}

func (a *verdictIndexAuth) actions() []auth.ActionObject {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]auth.ActionObject(nil), a.asked...)
}

// adoptFixture is a claimed, ready carrier whose directory names an
// unclaimed node "target", the zero identity "anyone" and itself "self", and
// whose authority grants every action. Its node routes no query, so a
// refusal that lets the adoption reach the target fails the test.
type adoptFixture struct {
	*carryFixture
	authority *verdictIndexAuth
	target    *astral.Identity
}

func newAdoptFixture(t *testing.T) *adoptFixture {
	t.Helper()
	f := &adoptFixture{carryFixture: newCarryFixture(t), target: astral.GenerateIdentity()}
	f.authority = &verdictIndexAuth{indexAuth: f.auth, verdict: true}
	f.mod.Auth = f.authority
	f.mod.Dir = &namedDir{names: map[string]*astral.Identity{
		"target": f.target,
		"anyone": astral.Anyone,
		"self":   f.nodeID,
	}}
	return f
}

// adopt routes user.adopt of node from the user with origin and returns what
// the op answered.
func (f *adoptFixture) adopt(t *testing.T, origin, node string) []astral.Object {
	t.Helper()
	q := query.New(f.userID, f.nodeID, "user.adopt?node="+node, nil)
	objs, err := routeOp(t, f.mod.OpAdopt, q, origin, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireRefused fails unless objs is the refusal want and the set holds
// nothing new.
func (f *adoptFixture) requireRefused(t *testing.T, objs []astral.Object, want error, before []*astral.ObjectID) {
	t.Helper()
	requireRefusal(t, objs, want.Error())
	f.requireUnchanged(t, before)
}

// TestAdoptRefusesNetworkOrigin: user.adopt that a member relays as the user
// arrives with the network origin and is refused before authorization.
func TestAdoptRefusesNetworkOrigin(t *testing.T) {
	f := newAdoptFixture(t)
	before := SwarmIDsForTest(f.mod.swarmState)

	objs := f.adopt(t, astral.OriginNetwork, "target")

	f.requireRefused(t, objs, astral.NewErrOriginNotAllowed(astral.OriginNetwork), before)
	if asked := f.authority.actions(); len(asked) != 0 {
		t.Fatalf("asked %v; want no authorization", asked)
	}
}

// TestAdoptRefusesCallerWithoutAdminSwarm: a caller that auth refuses the
// AdminSwarm action on the target gets auth.ErrNotPermitted, and the action
// it was asked names the caller and the target.
func TestAdoptRefusesCallerWithoutAdminSwarm(t *testing.T) {
	f := newAdoptFixture(t)
	f.authority.verdict = false
	before := SwarmIDsForTest(f.mod.swarmState)

	f.requireRefused(t, f.adopt(t, astral.OriginLocal, "target"), auth.ErrNotPermitted, before)

	asked := f.authority.actions()
	if len(asked) != 1 {
		t.Fatalf("asked %v; want one authorization", asked)
	}
	a, ok := asked[0].(*user.AdminSwarmAction)
	if !ok || !a.Actor().IsEqual(f.userID) || !a.Subject.IsEqual(f.target) {
		t.Fatalf("asked %v; want the AdminSwarm action of %v on %v", asked, f.userID, f.target)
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
		{"self", user.ErrJoinSelf},
	} {
		t.Run(c.node, func(t *testing.T) {
			f := newAdoptFixture(t)
			before := SwarmIDsForTest(f.mod.swarmState)

			f.requireRefused(t, f.adopt(t, astral.OriginLocal, c.node), c.want, before)
			if asked := f.authority.actions(); len(asked) != 0 {
				t.Fatalf("asked %v; want no authorization", asked)
			}
		})
	}
}

// TestAdoptRefusesTargetThatIsAlreadyAMember: a target whose membership in
// force the set holds is refused, and so is an expelled target that holds
// one.
func TestAdoptRefusesTargetThatIsAlreadyAMember(t *testing.T) {
	f := newAdoptFixture(t)
	f.add(t, nodeContract(f.userID, f.target))
	before := SwarmIDsForTest(f.mod.swarmState)
	f.requireRefused(t, f.adopt(t, astral.OriginLocal, "target"), usermod.ErrNodeAlreadyMember, before)

	f.add(t, sampleSignedValid(f.userID, f.target))
	before = SwarmIDsForTest(f.mod.swarmState)
	f.requireRefused(t, f.adopt(t, astral.OriginLocal, "target"), user.ErrExpelled, before)
}

// TestAdoptRefusesUnclaimedNode: a node without an active contract has no
// swarm to bring a node into.
func TestAdoptRefusesUnclaimedNode(t *testing.T) {
	f := newAdoptFixture(t)
	if err := f.mod.config.ActiveContract.Clear(f.mod.ctx); err != nil {
		t.Fatal(err)
	}
	before := SwarmIDsForTest(f.mod.swarmState)

	f.requireRefused(t, f.adopt(t, astral.OriginLocal, "target"), user.ErrNoActiveContract, before)
}
