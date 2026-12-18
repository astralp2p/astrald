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
	"github.com/astralp2p/astral-go/lib/routing"
)

// TestIntroduceRefusesNetworkOrigin: user.introduce that a member relays as
// the user arrives with the network origin and is refused before
// authorization.
func TestIntroduceRefusesNetworkOrigin(t *testing.T) {
	f := newAdminSwarmFixture(t)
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
			f := newAdminSwarmFixture(t)
			before := SwarmIDsForTest(f.mod.swarmState)

			f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, node), user.ErrIntroduceSelf, before)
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
			f := newAdminSwarmFixture(t)
			before := SwarmIDsForTest(f.mod.swarmState)

			f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, c.node), c.want, before)
			f.requireNotAsked(t)
		})
	}
}

// TestIntroduceRefusesCallerWithoutIntroduceNodeOrBanned: a caller that auth
// refuses the introduce_node action on the target gets auth.ErrNotPermitted,
// and the action asked names the caller and the target; a caller that auth
// grants it but the user banned gets the same refusal.
func TestIntroduceRefusesCallerWithoutIntroduceNodeOrBanned(t *testing.T) {
	t.Run("without introduce_node", func(t *testing.T) {
		f := newAdminSwarmFixture(t)
		f.authority.verdict = false
		before := SwarmIDsForTest(f.mod.swarmState)

		f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, "target"), auth.ErrNotPermitted, before)

		asked := f.authority.recorded()
		if len(asked) != 1 {
			t.Fatalf("asked %v; want one authorization", asked)
		}
		a, ok := asked[0].(*user.IntroduceNodeAction)
		if !ok || !a.Actor().IsEqual(f.userID) || !a.SubjectID.IsEqual(f.target) {
			t.Fatalf("asked %v; want the introduce_node action of %v on %v", asked, f.userID, f.target)
		}
	})
	t.Run("banned", func(t *testing.T) {
		f := newAdminSwarmFixture(t)
		caller := astral.GenerateIdentity()
		f.add(t, sampleSignedValid(f.userID, caller))
		before := SwarmIDsForTest(f.mod.swarmState)

		f.requireRefused(t, f.introduce(t, caller, astral.OriginLocal, "target"), auth.ErrNotPermitted, before)
	})
}

// TestIntroduceRefusesExpelledTarget: a target the user expelled is refused
// with user.ErrExpelled after authorization.
func TestIntroduceRefusesExpelledTarget(t *testing.T) {
	f := newAdminSwarmFixture(t)
	f.add(t, sampleSignedValid(f.userID, f.target))
	before := SwarmIDsForTest(f.mod.swarmState)

	f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, "target"), user.ErrExpelled, before)
}

// TestIntroduceRefusesUnclaimedNodeAndExpiredContract: a node without an
// active contract has no swarm to introduce to, and a node whose active
// contract has expired is refused after authorization.
func TestIntroduceRefusesUnclaimedNodeAndExpiredContract(t *testing.T) {
	t.Run("unclaimed", func(t *testing.T) {
		f := newAdminSwarmFixture(t)
		if err := f.mod.config.ActiveContract.Clear(f.mod.ctx); err != nil {
			t.Fatal(err)
		}
		before := SwarmIDsForTest(f.mod.swarmState)

		f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, "target"), user.ErrNoActiveContract, before)
		f.requireNotAsked(t)
	})
	t.Run("expired", func(t *testing.T) {
		f := newAdminSwarmFixture(t)
		expired := nodeContract(f.userID, f.nodeID)
		expired.ExpiresAt = astral.Time(time.Now().Add(-time.Minute))
		if err := setActive(f.mod, f.userID, expired); err != nil {
			t.Fatal(err)
		}
		before := SwarmIDsForTest(f.mod.swarmState)

		f.requireRefused(t, f.introduce(t, f.userID, astral.OriginLocal, "target"), auth.ErrContractExpired, before)
	})
}

// TestIntroduceWaitsForReady: before Run builds the ban set and the module is
// ready, user.introduce answers nothing; once both, a target the user expelled
// is answered user.ErrExpelled and a caller the user banned is answered not
// permitted.
func TestIntroduceWaitsForReady(t *testing.T) {
	banned := astral.GenerateIdentity()
	for _, c := range []struct {
		name   string
		caller func(f *adminSwarmFixture) *astral.Identity
		want   error
	}{
		{"expelled target", func(f *adminSwarmFixture) *astral.Identity { return f.userID }, user.ErrExpelled},
		{"banned caller", func(*adminSwarmFixture) *astral.Identity { return banned }, auth.ErrNotPermitted},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newAdminSwarmFixture(t)
			f.add(t, sampleSignedValid(f.userID, f.target))
			f.add(t, sampleSignedValid(f.userID, banned))
			before := SwarmIDsForTest(f.mod.swarmState)
			// note: the module as it starts: no ban set and not ready.
			f.mod.bans.Store(nil)
			f.mod.ready = make(chan struct{})

			q := query.New(c.caller(f), f.nodeID, "user.introduce?identity=target", nil)
			op := startOp(t, q, astral.OriginLocal, func(ctx *astral.Context, q *routing.IncomingQuery) error {
				return f.mod.OpIntroduce(ctx, q, opIntroduceArgs{Identity: "target"})
			})
			op.requireWaiting(t, 200*time.Millisecond)

			f.mod.refreshBans()
			close(f.mod.ready)
			objs, _ := op.answered(t, 10*time.Second)
			f.requireRefused(t, objs, c.want, before)
		})
	}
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
