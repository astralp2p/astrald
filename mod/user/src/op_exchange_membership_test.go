package user

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// TestExchangeAdmitsOnlyTheMembershipOfTheCaller: the op adds the caller's own
// membership that the user signed to the set before it authorizes, and adds
// nothing else the caller sends: a membership of another node, a membership
// of another user's swarm, or another contract of the user to the caller.
func TestExchangeAdmitsOnlyTheMembershipOfTheCaller(t *testing.T) {
	caller := astral.GenerateIdentity()
	for _, c := range []struct {
		name  string
		send  func(f *storeFixture) *auth.SignedContract
		admit bool
	}{
		{"own membership", func(f *storeFixture) *auth.SignedContract { return nodeContract(f.userID, caller) }, true},
		{"membership of another node", func(f *storeFixture) *auth.SignedContract {
			return nodeContract(f.userID, astral.GenerateIdentity())
		}, false},
		{"membership of another swarm", func(*storeFixture) *auth.SignedContract {
			return nodeContract(astral.GenerateIdentity(), caller)
		}, false},
		{"other contract of the user", func(f *storeFixture) *auth.SignedContract {
			return contractWith(f.userID, caller, "mod.user.see_swarm_action")
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFollowFixture(t)
			sent := c.send(f)
			before := SwarmIDsForTest(f.mod.swarmState)

			q := query.New(caller, f.nodeID, user.OpExchangeMembership, nil)
			if _, err := routeOp(t, f.mod.OpExchangeMembership, q, astral.OriginNetwork, sent); err != nil {
				t.Fatalf("route: %v", err)
			}

			held := f.mod.swarmState.Has(mustID(t, sent))
			if held != c.admit {
				t.Fatalf("the set holds the sent contract: %v; want %v", held, c.admit)
			}
			if got := len(SwarmIDsForTest(f.mod.swarmState)); !c.admit && got != len(before) {
				t.Fatalf("the set holds %d entries; want %d, nothing added", got, len(before))
			}
		})
	}
}

// TestExchangeEndsOnASilentOrWrongCaller: a caller that sends eos or an object
// that is no contract gets no answer, and a caller that sends nothing is
// dropped within exchangeWait; the set is unchanged.
func TestExchangeEndsOnASilentOrWrongCaller(t *testing.T) {
	caller := astral.GenerateIdentity()
	for _, c := range []struct {
		name string
		send astral.Object
	}{
		{"eos", &astral.EOS{}},
		{"no contract", &astral.Ack{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFollowFixture(t)
			before := SwarmIDsForTest(f.mod.swarmState)

			q := query.New(caller, f.nodeID, user.OpExchangeMembership, nil)
			objs, _ := routeOp(t, f.mod.OpExchangeMembership, q, astral.OriginNetwork, c.send)
			if len(objs) != 0 {
				t.Fatalf("the op answered %v; want nothing", objs)
			}
			if got := SwarmIDsForTest(f.mod.swarmState); !slices.EqualFunc(got, before, (*astral.ObjectID).IsEqual) {
				t.Fatalf("the set holds %v; want %v, nothing added", got, before)
			}
		})
	}

	t.Run("nothing", func(t *testing.T) {
		f := newFollowFixture(t)
		op := startOp(t, query.New(caller, f.nodeID, user.OpExchangeMembership, nil), astral.OriginNetwork,
			func(ctx *astral.Context, q *routing.IncomingQuery) error {
				return f.mod.OpExchangeMembership(ctx, q, opExchangeMembershipArgs{})
			})
		if objs, err := op.answered(t, exchangeWait+2*time.Second); err == nil || len(objs) != 0 {
			t.Fatalf("the op returned %v after it answered %v; want an error and nothing", err, objs)
		}
	})
}

// TestExchangeMembershipIsMounted: the module serves the op under the name the
// astral-go client queries.
func TestExchangeMembershipIsMounted(t *testing.T) {
	mod := &Module{}
	if err := mod.router.AddStructPrefix(mod, "Op"); err != nil {
		t.Fatalf("mount: %v", err)
	}

	name, ok := strings.CutPrefix(user.OpExchangeMembership, usermod.ModuleName+".")
	if !ok || !mod.router.HasRoute(name) {
		t.Fatalf("no route %q in scope %q for %q", name, usermod.ModuleName, user.OpExchangeMembership)
	}
}
