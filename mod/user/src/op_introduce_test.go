package user

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// introduceFixture is a claimed, ready member whose directory names another
// member "target", the swarm's user "user", the zero identity "anyone" and
// itself "self", and whose authority grants every action. Its node routes no
// query, so a refusal that lets the op reach the target fails the test.
type introduceFixture struct {
	*carryFixture
	authority *verdictIndexAuth
	target    *astral.Identity
}

func newIntroduceFixture(t *testing.T) *introduceFixture {
	t.Helper()
	f := &introduceFixture{carryFixture: newCarryFixture(t), target: astral.GenerateIdentity()}
	f.authority = &verdictIndexAuth{indexAuth: f.auth, verdict: true}
	f.mod.Auth = f.authority
	f.mod.Dir = &namedDir{names: map[string]*astral.Identity{
		"target": f.target,
		"user":   f.userID,
		"anyone": astral.Anyone,
		"self":   f.nodeID,
	}}
	return f
}

// introduce routes user.introduce of node from caller with origin and returns
// what the op answered.
func (f *introduceFixture) introduce(t *testing.T, caller *astral.Identity, origin, node string) []astral.Object {
	t.Helper()
	q := query.New(caller, f.nodeID, "user.introduce?identity="+node, nil)
	objs, err := routeOp(t, f.mod.OpIntroduce, q, origin, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireRefused fails unless objs is the refusal want and the set holds
// the entries before, and nothing new.
func (f *introduceFixture) requireRefused(t *testing.T, objs []astral.Object, want error, before []*astral.ObjectID) {
	t.Helper()
	requireRefusal(t, objs, want.Error())
	f.requireUnchanged(t, before)
}

// requireNotAsked fails unless the op asked auth for no action.
func (f *introduceFixture) requireNotAsked(t *testing.T) {
	t.Helper()
	if asked := f.authority.actions(); len(asked) != 0 {
		t.Fatalf("asked %v; want no authorization", asked)
	}
}

// TestIntroduceRefusesNetworkOrigin: user.introduce that a member relays as
// the user arrives with the network origin and is refused before
// authorization.
func TestIntroduceRefusesNetworkOrigin(t *testing.T) {
	f := newIntroduceFixture(t)
	before := SwarmIDsForTest(f.mod.swarmState)

	objs := f.introduce(t, f.userID, astral.OriginNetwork, "target")

	f.requireRefused(t, objs, astral.NewErrOriginNotAllowed(astral.OriginNetwork), before)
	f.requireNotAsked(t)
}

// TestIntroduceRefusesSelfAndUser: a name that resolves to this node or to
// the swarm's user is refused with ErrIntroduceSelf before authorization.
func TestIntroduceRefusesSelfAndUser(t *testing.T) {
	for _, node := range []string{"self", "user"} {
		t.Run(node, func(t *testing.T) {
			f := newIntroduceFixture(t)
			before := SwarmIDsForTest(f.mod.swarmState)

			f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, node), usermod.ErrIntroduceSelf, before)
			f.requireNotAsked(t)
		})
	}
}

// TestIntroduceRefusesUnknownOrZeroNode: a name that resolves to nothing or
// to the zero identity is refused before authorization.
func TestIntroduceRefusesUnknownOrZeroNode(t *testing.T) {
	for _, c := range []struct {
		node string
		want error
	}{
		{"nobody", dir.ErrUnknownIdentity},
		{"anyone", astral.ErrZeroIdentity},
	} {
		t.Run(c.node, func(t *testing.T) {
			f := newIntroduceFixture(t)
			before := SwarmIDsForTest(f.mod.swarmState)

			f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, c.node), c.want, before)
			f.requireNotAsked(t)
		})
	}
}

// TestIntroduceRefusesCallerWithoutAdminSwarmOrBanned: a caller that auth
// refuses the AdminSwarm action on the target gets auth.ErrNotPermitted, and
// the action asked names the caller and the target; a caller that auth
// grants it but the user banned gets the same refusal.
func TestIntroduceRefusesCallerWithoutAdminSwarmOrBanned(t *testing.T) {
	t.Run("without AdminSwarm", func(t *testing.T) {
		f := newIntroduceFixture(t)
		f.authority.verdict = false
		before := SwarmIDsForTest(f.mod.swarmState)

		f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, "target"), auth.ErrNotPermitted, before)

		asked := f.authority.actions()
		if len(asked) != 1 {
			t.Fatalf("asked %v; want one authorization", asked)
		}
		a, ok := asked[0].(*user.AdminSwarmAction)
		if !ok || !a.Actor().IsEqual(f.userID) || !a.Subject.IsEqual(f.target) {
			t.Fatalf("asked %v; want the AdminSwarm action of %v on %v", asked, f.userID, f.target)
		}
	})
	t.Run("banned", func(t *testing.T) {
		f := newIntroduceFixture(t)
		caller := astral.GenerateIdentity()
		f.add(t, sampleSignedValid(f.userID, caller))
		before := SwarmIDsForTest(f.mod.swarmState)

		f.requireRefused(t, f.introduce(t, caller, astral.OriginLocal, "target"), auth.ErrNotPermitted, before)
	})
}

// TestIntroduceRefusesExpelledTarget: a target the user expelled is refused
// with user.ErrExpelled after authorization.
func TestIntroduceRefusesExpelledTarget(t *testing.T) {
	f := newIntroduceFixture(t)
	f.add(t, sampleSignedValid(f.userID, f.target))
	before := SwarmIDsForTest(f.mod.swarmState)

	f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, "target"), user.ErrExpelled, before)
}

// TestIntroduceRefusesUnclaimedNodeAndExpiredContract: a node without an
// active contract has no swarm to introduce to, and a node whose active
// contract has expired is refused after authorization.
func TestIntroduceRefusesUnclaimedNodeAndExpiredContract(t *testing.T) {
	t.Run("unclaimed", func(t *testing.T) {
		f := newIntroduceFixture(t)
		if err := f.mod.config.ActiveContract.Clear(f.mod.ctx); err != nil {
			t.Fatal(err)
		}
		before := SwarmIDsForTest(f.mod.swarmState)

		f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, "target"), user.ErrNoActiveContract, before)
		f.requireNotAsked(t)
	})
	t.Run("expired", func(t *testing.T) {
		f := newIntroduceFixture(t)
		expired := nodeContract(f.userID, f.nodeID)
		expired.ExpiresAt = astral.Time(time.Now().Add(-time.Minute))
		if err := f.mod.config.ActiveContract.Set(nil, expired); err != nil {
			t.Fatal(err)
		}
		before := SwarmIDsForTest(f.mod.swarmState)

		f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, "target"), auth.ErrContractExpired, before)
	})
}

// TestIntroducePushesNoContract: op_introduce.go names no Push and no objects
// module, so the op pushes nothing; the named node admits this node's
// membership only from a read this node makes.
func TestIntroducePushesNoContract(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "op_introduce.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if s, ok := n.(*ast.SelectorExpr); ok && (s.Sel.Name == "Push" || s.Sel.Name == "Objects") {
			t.Errorf("%v: op_introduce.go names %v; the op pushes nothing", fset.Position(s.Pos()), s.Sel.Name)
		}
		return true
	})
}
