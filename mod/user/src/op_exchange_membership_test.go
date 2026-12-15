package user

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// heldMembershipAuth grants an action only to an actor whose membership the set of
// mod holds, as SeeSwarm admits a member by the membership this node holds.
type heldMembershipAuth struct {
	authmod.Module
	mod *Module
}

func (a *heldMembershipAuth) Authorize(_ *astral.Context, action auth.ActionObject) bool {
	held := false
	a.mod.swarmState.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		held = ok && sc.Subject.IsEqual(action.Actor()) && user.IsMembership(sc.Contract)
		return !held
	})
	return held
}

// exchange sends presented as caller in user.exchange_membership and returns
// what the op answered.
func exchange(t *testing.T, f *storeFixture, caller *astral.Identity, presented astral.Object) []astral.Object {
	t.Helper()
	q := query.New(caller, f.nodeID, user.OpExchangeMembership, nil)
	objs, err := routeOp(t, f.mod.OpExchangeMembership, q, astral.OriginNetwork, presented)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// requireActiveContract fails unless obj is the active contract of mod.
func requireActiveContract(t *testing.T, mod *Module, obj astral.Object) {
	t.Helper()
	sc, ok := obj.(*auth.SignedContract)
	if !ok {
		t.Fatalf("the op answered %v; want a contract", obj.ObjectType())
	}
	if want := mustID(t, mod.ActiveContract()); !mustID(t, sc).IsEqual(want) {
		t.Fatalf("the op answered the contract %v; want the active contract %v", mustID(t, sc), want)
	}
}

// TestExchangeMembershipAdmitsOnlyTheCallersOwnMembership: the op adds the
// caller's own membership that the user signed to the set before it
// authorizes, and adds nothing else the caller presents: a membership of
// another node, a membership of another user's swarm, or another contract of
// the user to the caller.
func TestExchangeMembershipAdmitsOnlyTheCallersOwnMembership(t *testing.T) {
	caller := astral.GenerateIdentity()
	for _, c := range []struct {
		name    string
		present func(f *storeFixture) *auth.SignedContract
		admit   bool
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
			presented := c.present(f)
			before := SwarmIDsForTest(f.mod.swarmState)

			exchange(t, f, caller, presented)

			held := f.mod.swarmState.Has(mustID(t, presented))
			if held != c.admit {
				t.Fatalf("the set holds the presented contract: %v; want %v", held, c.admit)
			}
			if got := len(SwarmIDsForTest(f.mod.swarmState)); !c.admit && got != len(before) {
				t.Fatalf("the set holds %d entries; want %d, nothing added", got, len(before))
			}
		})
	}
}

// TestExchangeMembershipRefusesASilentOrWrongPresentation: a caller that sends
// eos, an object that is no contract, or nothing within presentWait is
// answered an error_message, and the set is unchanged. The query stays open,
// so the silent caller's refusal comes from the bound alone.
func TestExchangeMembershipRefusesASilentOrWrongPresentation(t *testing.T) {
	for _, c := range []struct {
		name    string
		present astral.Object // nil sends nothing
	}{
		{"eos", &astral.EOS{}},
		{"no contract", &astral.Ack{}},
		{"nothing", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFollowFixture(t)
			f.addMember(t)
			before := SwarmIDsForTest(f.mod.swarmState)

			start := time.Now()
			rig := startRig(t, f.mod.OpExchangeMembership, astral.GenerateIdentity(), user.OpExchangeMembership)
			if c.present != nil {
				if err := channel.NewSender(rig.in).Send(c.present); err != nil {
					t.Fatalf("present %v: %v", c.present.ObjectType(), err)
				}
			}

			if obj := rig.next(t); obj.ObjectType() != "error_message" {
				t.Fatalf("the op answered %v; want an error_message", obj.ObjectType())
			}
			if took, bound := time.Since(start), presentWait+2*time.Second; took > bound {
				t.Fatalf("the refusal came after %v; want within %v", took, bound)
			}
			if got := SwarmIDsForTest(f.mod.swarmState); !slices.EqualFunc(got, before, (*astral.ObjectID).IsEqual) {
				t.Fatalf("the set holds %v; want %v, nothing added", got, before)
			}
		})
	}
}

// TestExchangeMembershipAnswersThisNodesMembership: a caller that presents its
// own membership is answered this node's membership, the active contract, and
// nothing else.
func TestExchangeMembershipAnswersThisNodesMembership(t *testing.T) {
	f := newFollowFixture(t)
	f.mod.Auth = &heldMembershipAuth{Module: f.auth, mod: f.mod}
	caller := astral.GenerateIdentity()

	objs := exchange(t, f, caller, nodeContract(f.userID, caller))

	if len(objs) != 1 {
		t.Fatalf("the op answered %v; want one contract", objs)
	}
	requireActiveContract(t, f.mod, objs[0])
}

// TestExchangeMembershipRefusesAnotherSwarmsMembership: a caller that presents
// a membership another user signed is answered not permitted, never this
// node's membership, and the set does not hold the presented one.
func TestExchangeMembershipRefusesAnotherSwarmsMembership(t *testing.T) {
	f := newFollowFixture(t)
	f.mod.Auth = &heldMembershipAuth{Module: f.auth, mod: f.mod}
	caller := astral.GenerateIdentity()
	presented := nodeContract(astral.GenerateIdentity(), caller)

	objs := exchange(t, f, caller, presented)

	if len(objs) != 1 || objs[0].ObjectType() != "error_message" {
		t.Fatalf("the op answered %v; want one error_message", objs)
	}
	if got, want := objs[0].(astral.Error).Error(), auth.ErrNotPermitted.Error(); got != want {
		t.Fatalf("the op answered %q; want %q", got, want)
	}
	if f.mod.swarmState.Has(mustID(t, presented)) {
		t.Fatal("the set holds the membership of another swarm")
	}
}

// TestExchangeMembershipWaitsForReady: before the module is ready, the op
// reads nothing and answers nothing; once ready, it admits the presented
// membership and answers this node's. A context that ends first ends the
// wait, with nothing answered.
func TestExchangeMembershipWaitsForReady(t *testing.T) {
	t.Run("ready", func(t *testing.T) {
		f := newFollowFixture(t)
		f.mod.ready = make(chan struct{})
		f.mod.Auth = &readyGatedAuth{Module: f.auth, ready: f.mod.ready}
		caller := astral.GenerateIdentity()
		presented := nodeContract(f.userID, caller)

		rig := startRig(t, f.mod.OpExchangeMembership, caller, user.OpExchangeMembership)
		// why aside: the pipe holds the send until the op reads, after ready.
		sent := make(chan error, 1)
		go func() { sent <- channel.NewSender(rig.in).Send(presented) }()
		select {
		case obj := <-rig.objs:
			t.Fatalf("the op answered %v before ready", obj)
		case <-time.After(200 * time.Millisecond):
		}
		if f.mod.swarmState.Has(mustID(t, presented)) {
			t.Fatal("the op admitted the membership before ready")
		}

		close(f.mod.ready)
		requireActiveContract(t, f.mod, rig.next(t))
		if err := <-sent; err != nil {
			t.Fatalf("present: %v", err)
		}
		if !f.mod.swarmState.Has(mustID(t, presented)) {
			t.Fatal("the set lacks the presented membership")
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		f := newFollowFixture(t)
		f.mod.ready = make(chan struct{})
		caller := astral.GenerateIdentity()
		op := startOp(t, query.New(caller, f.nodeID, user.OpExchangeMembership, nil), astral.OriginNetwork,
			func(ctx *astral.Context, q *routing.IncomingQuery) error {
				return f.mod.OpExchangeMembership(ctx, q, opExchangeMembershipArgs{})
			})
		op.requireWaiting(t, 100*time.Millisecond)

		op.cancel()
		objs, err := op.answered(t, 10*time.Second)
		if !errors.Is(err, context.Canceled) || len(objs) != 0 {
			t.Fatalf("the op returned %v after it answered %v; want %v and nothing", err, objs, context.Canceled)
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
