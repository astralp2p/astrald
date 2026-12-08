package services

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/services/src/coordinator"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// The three gates that read a sibling's standing without asking the auth
// module follow its tier: a Trusted node or a Member carries no discovery
// without names, sees no open offerings, and loses a carry it holds.

// tierUser is the member set both nodes of a visibility swarm share.
func tierUser(v *visibilitySwarm) *swarmUser { return v.a.User.(*swarmUser) }

// A carry without names is admitted from a Privileged sibling and refused from
// a Trusted one and a Member.
func TestCarryWithoutNamesNeedsAPrivilegedCarrier(t *testing.T) {
	for _, tc := range []struct {
		tier  userapi.Tier
		admit bool
	}{
		{userapi.TierPrivilegedMember, true},
		{userapi.TierTrusted, false},
		{userapi.TierMember, false},
	} {
		t.Run(string(tc.tier), func(t *testing.T) {
			v := newVisibilitySwarm()
			nodeA := v.a.node.Identity()
			tierUser(v).setTier(nodeA, tc.tier)
			advertise(t, v.b, "radio", available)

			c := open(t, v.b.OpDiscover, nodeA, "services.discover?for="+v.app.String(), true)
			if !tc.admit {
				msg := expect[*astral.ErrorMessage](t, c)
				if msg.Error() != errRelayForRefused.Error() {
					t.Fatalf("refused with %q; want %q", msg.Error(), errRelayForRefused)
				}
				return
			}
			offered, _ := collect(t, c)
			if !equal(offered, "radio") {
				t.Fatalf("offered %v; want radio", offered)
			}
		})
	}
}

// A sibling sees open offerings when its tier is Privileged.
func TestIsSwarmCallerFollowsTheTier(t *testing.T) {
	v := newVisibilitySwarm()
	nodeB := v.b.node.Identity()
	ctx := astral.NewContext(nil)

	for _, tc := range []struct {
		tier userapi.Tier
		want bool
	}{
		{userapi.TierPrivilegedMember, true},
		{userapi.TierTrusted, false},
		{userapi.TierMember, false},
	} {
		tierUser(v).setTier(nodeB, tc.tier)
		if got := v.a.isSwarmCaller(ctx, nodeB); got != tc.want {
			t.Errorf("a %s sibling: swarm caller %v; want %v", tc.tier, got, tc.want)
		}
	}
}

// tierAuth is permitAuth whose ServiceDiscovery verdict for a swarm node
// follows that node's tier, as the user module's AuthorizeServiceDiscovery
// rules: a Privileged node discovers on this node.
type tierAuth struct {
	*permitAuth
	user *swarmUser
}

func (a *tierAuth) Authorize(ctx *astral.Context, action auth.ActionObject) bool {
	d, ok := action.(*services.ServiceDiscoveryAction)
	if !ok || !slices.ContainsFunc(a.nodes, d.Actor().IsEqual) {
		return a.permitAuth.Authorize(ctx, action)
	}
	tier, ok := a.user.TierOf(d.Actor())
	return ok && usermod.AtLeast(tier, userapi.TierPrivilegedMember)
}

// A follow carried for an app closes once its carrier is no longer Privileged,
// on the authority change that records it: a withdrawn membership, or an
// indexed one naming the carrier.
func TestCarryClosesWhenTheCarrierLosesPrivileged(t *testing.T) {
	for name, change := range map[string]func(v *visibilitySwarm, carrier *astral.Identity){
		"membership withdrawn": func(v *visibilitySwarm, _ *astral.Identity) {
			v.auth.withdrawn(astral.GenerateIdentity())
		},
		"membership indexed": func(v *visibilitySwarm, carrier *astral.Identity) {
			v.auth.indexed(&auth.SignedContract{Contract: userapi.NewMembership(astral.GenerateIdentity(), carrier, userapi.TierTrusted, time.Hour)})
		},
	} {
		t.Run(name, func(t *testing.T) {
			v := newVisibilitySwarm()
			ta := &tierAuth{permitAuth: v.auth, user: tierUser(v)}
			v.a.Auth, v.b.Auth = ta, ta
			ctx, cancel := astral.NewContext(nil).WithCancel()
			t.Cleanup(cancel)
			for _, mod := range []*Module{v.a, v.b} {
				mod.watchAuthority()
				go mod.runRechecks(ctx)
			}

			nodeA := v.a.node.Identity()
			_, radio := advertise(t, v.b, "radio", available)

			c := open(t, v.a.OpDiscover, v.app, "services.discover?services=radio&reach=swarm&follow=true", false)
			offered, _ := collect(t, c)
			if !equal(offered, "radio") {
				t.Fatalf("offered %v; want the sibling's radio", offered)
			}

			tierUser(v).setTier(nodeA, userapi.TierTrusted)
			change(v, nodeA)
			expectRemoved(t, c, radio, services.CauseMemberLost)
		})
	}
}

// A carried follow names its services, so the re-check of a follow never takes
// carryAllowed's branch without names: the op refuses that follow from a
// Privileged carrier before the carry is admitted. The branch, kept for a
// carry without names, still follows the carrier's tier.
func TestCarryWithoutNamesIsNeverAFollow(t *testing.T) {
	v := newVisibilitySwarm()
	nodeA := v.a.node.Identity()
	tierUser(v).setTier(nodeA, userapi.TierPrivilegedMember)

	c := open(t, v.b.OpDiscover, nodeA, "services.discover?for="+v.app.String()+"&follow=true", true)
	msg := expect[*astral.ErrorMessage](t, c)
	if msg.Error() != errFollowWithoutNames.Error() {
		t.Fatalf("refused with %q; want %q", msg.Error(), errFollowWithoutNames)
	}

	ctx := astral.NewContext(nil)
	d := &discovery{request: coordinator.Request{Caller: v.app, All: true, Follow: true}, carrier: nodeA}
	for _, tc := range []struct {
		tier  userapi.Tier
		allow bool
	}{
		{userapi.TierPrivilegedMember, true},
		{userapi.TierTrusted, false},
		{userapi.TierMember, false},
	} {
		tierUser(v).setTier(nodeA, tc.tier)
		if got := v.b.carryAllowed(ctx, d); got != tc.allow {
			t.Errorf("a %s carrier: carry without names allowed %v; want %v", tc.tier, got, tc.allow)
		}
	}
}
