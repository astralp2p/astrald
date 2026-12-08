package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// TestTierOfReportsTheHighestActiveTier: a node holding several memberships
// reads at the highest one that is unexpired, whatever order they came in.
func TestTierOfReportsTheHighestActiveTier(t *testing.T) {
	w := newTierWorld(t)

	cases := []struct {
		name  string
		tiers []user.Tier
		ttl   []time.Duration
		want  user.Tier
	}{
		{"Member then Privileged", []user.Tier{user.TierMember, user.TierPrivilegedMember}, []time.Duration{time.Hour, time.Hour}, user.TierPrivilegedMember},
		{"Privileged then Member", []user.Tier{user.TierPrivilegedMember, user.TierMember}, []time.Duration{time.Hour, time.Hour}, user.TierPrivilegedMember},
		{"Trusted and Member", []user.Tier{user.TierTrusted, user.TierMember}, []time.Duration{time.Hour, time.Hour}, user.TierTrusted},
		{"an expired Privileged and an active Member", []user.Tier{user.TierPrivilegedMember, user.TierMember}, []time.Duration{-time.Hour, time.Hour}, user.TierMember},
	}
	for _, c := range cases {
		id := astral.GenerateIdentity()
		for i, tier := range c.tiers {
			w.index(user.NewMembership(w.user, id, tier, c.ttl[i]))
		}
		if got, ok := w.mod.TierOf(id); !ok || got != c.want {
			t.Errorf("%s: TierOf %q, %v; want %q", c.name, got, ok, c.want)
		}
	}
}

// TestAnExpiredHigherMembershipFallsBack: a node whose Privileged membership
// lapsed while a Member one stays reads as a Member, and is refused SeeObjects.
func TestAnExpiredHigherMembershipFallsBack(t *testing.T) {
	w := newTierWorld(t)
	id := astral.GenerateIdentity()
	w.index(user.NewMembership(w.user, id, user.TierPrivilegedMember, -time.Hour))
	w.index(user.NewMembership(w.user, id, user.TierMember, time.Hour))

	if w.authorize(&auth.SeeObjectsAction{Action: auth.NewAction(id)}) {
		t.Fatal("a node whose Privileged membership lapsed still reads objects")
	}
}

// TestTierOfIgnoresWhatIsNoMembershipOfTheUser: a membership another user
// issued, and a contract carrying no tier permit, give no tier.
func TestTierOfIgnoresWhatIsNoMembershipOfTheUser(t *testing.T) {
	w := newTierWorld(t)

	for name, id := range map[string]*astral.Identity{
		"another user's node":        w.other,
		"a legacy management node":   w.legacy,
		"an expelled Privileged":     w.expelled,
		"a lapsed Privileged":        w.lapsed,
		"a stranger":                 w.stranger,
		"a zero identity":            {},
		"a nil identity":             nil,
		"the user, who is no member": w.user,
	} {
		if tier, ok := w.mod.TierOf(id); ok {
			t.Errorf("%s: TierOf %q; want no tier", name, tier)
		}
	}
}

// TestTierOfFailsClosed: on an unclaimed node, and when the ban store cannot
// be read, nobody has a tier.
func TestTierOfFailsClosed(t *testing.T) {
	unclaimed := &Module{node: &identityNode{id: astral.GenerateIdentity()}}
	if tier, ok := unclaimed.TierOf(astral.GenerateIdentity()); ok {
		t.Errorf("unclaimed node: TierOf %q; want no tier", tier)
	}

	w := newTierWorld(t)
	sqlDB, err := w.mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	for i, id := range w.columns() {
		if tier, ok := w.mod.TierOf(id); ok {
			t.Errorf("%s, ban store closed: TierOf %q; want no tier", tierColumns[i], tier)
		}
	}
}

// TestTierOfAnswersExactlyForSwarmMembers: TierOf reads the member set
// IsSwarmMember reads, so the two agree on every identity.
func TestTierOfAnswersExactlyForSwarmMembers(t *testing.T) {
	w := newTierWorld(t)

	for i, id := range append(w.columns(), w.legacy) {
		name := "legacy"
		if i < len(tierColumns) {
			name = tierColumns[i]
		}
		_, ok := w.mod.TierOf(id)
		if member := w.mod.IsSwarmMember(id); ok != member {
			t.Errorf("%s: TierOf ok %v; IsSwarmMember %v", name, ok, member)
		}
	}
}
