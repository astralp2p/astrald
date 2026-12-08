package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
)

// indexMembership indexes an issuer→subject membership at tier that expires
// after validity; a negative validity indexes one that has already expired.
func indexMembership(t *testing.T, authority *authsrc.Module, issuer, subject *astral.Identity, tier user.Tier, validity time.Duration) {
	t.Helper()

	sig := &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("unchecked")}
	sc := &auth.SignedContract{
		Contract:   user.NewMembership(issuer, subject, tier, validity),
		IssuerSig:  sig,
		SubjectSig: sig,
	}
	if err := authority.IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("index %v membership: %v", tier, err)
	}
}

// requireTier fails unless TierOf(id) answers want, where "" means no tier.
func requireTier(t *testing.T, mod *Module, name string, id *astral.Identity, want user.Tier) {
	t.Helper()

	got, ok := mod.TierOf(id)
	if got != want || ok != (want != "") {
		t.Errorf("%s: TierOf = %q, %v; want %q, %v", name, got, ok, want, want != "")
	}
}

// TestTierOfHighestActive: a node holding several active memberships from the
// user has the highest of their tiers, whatever order they were indexed in. A
// membership from another issuer, a contract with two tier permits, and no
// identity give no tier.
func TestTierOfHighestActive(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	member, trusted, privileged := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	foreign, twoPermits, stranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	indexMembership(t, authority, userID, member, user.TierMember, time.Hour)
	indexMembership(t, authority, userID, trusted, user.TierTrusted, time.Hour)
	indexMembership(t, authority, userID, trusted, user.TierMember, time.Hour)
	indexMembership(t, authority, userID, privileged, user.TierMember, time.Hour)
	indexMembership(t, authority, userID, privileged, user.TierPrivilegedMember, time.Hour)
	indexMembership(t, authority, userID, privileged, user.TierTrusted, time.Hour)
	indexMembership(t, authority, astral.GenerateIdentity(), foreign, user.TierPrivilegedMember, time.Hour)
	indexMembership(t, authority, userID, foreign, user.TierMember, -time.Minute)
	err := authority.IndexContract(astral.NewContext(nil), contractWith(userID, twoPermits,
		user.TierMember.Action(), user.TierPrivilegedMember.Action()))
	if err != nil {
		t.Fatalf("index a contract with two tier permits: %v", err)
	}

	requireTier(t, mod, "a member", member, user.TierMember)
	requireTier(t, mod, "a trusted node", trusted, user.TierTrusted)
	requireTier(t, mod, "a privileged node", privileged, user.TierPrivilegedMember)
	requireTier(t, mod, "a node of another issuer", foreign, "")
	requireTier(t, mod, "a contract with two tier permits", twoPermits, "")
	requireTier(t, mod, "a stranger", stranger, "")
	requireTier(t, mod, "the zero identity", &astral.Identity{}, "")
	requireTier(t, mod, "nil", nil, "")

	unclaimed := &Module{Deps: Deps{Auth: authority}}
	requireTier(t, unclaimed, "a privileged node on an unclaimed node", privileged, "")
}

// TestTierOfIgnoresExpiredAndExpelled: an expired membership counts for
// nothing, so a node falls back to its highest active tier; an expelled node
// has no tier at any tier it holds; and an unreadable ban store gives no node a
// tier (fail closed).
func TestTierOfIgnoresExpiredAndExpelled(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	demoted, lapsed, expelled, sibling := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	indexMembership(t, authority, userID, demoted, user.TierPrivilegedMember, -time.Minute)
	indexMembership(t, authority, userID, demoted, user.TierMember, time.Hour)
	indexMembership(t, authority, userID, lapsed, user.TierTrusted, -time.Minute)
	indexMembership(t, authority, userID, expelled, user.TierPrivilegedMember, time.Hour)
	indexMembership(t, authority, userID, sibling, user.TierTrusted, time.Hour)
	if err := mod.db.StoreExpulsion(sampleSigned(userID, expelled)); err != nil {
		t.Fatalf("store expulsion: %v", err)
	}

	requireTier(t, mod, "a node whose privileged membership expired", demoted, user.TierMember)
	requireTier(t, mod, "a node whose only membership expired", lapsed, "")
	requireTier(t, mod, "an expelled node", expelled, "")
	requireTier(t, mod, "a sibling", sibling, user.TierTrusted)

	sqlDB, err := mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	requireTier(t, mod, "an expelled node while the ban store cannot be read", expelled, "")
	requireTier(t, mod, "a sibling while the ban store cannot be read", sibling, "")
}

// TestAtLeastOrder: the tiers rank Member below Trusted below Privileged, and
// a node is at least every tier up to its own. A stranger is at least no tier,
// and no node is at least a tier that does not exist.
func TestAtLeastOrder(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := connectWalk(t, userID, nodeID)
	member, trusted, privileged := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	indexMembership(t, authority, userID, member, user.TierMember, time.Hour)
	indexMembership(t, authority, userID, trusted, user.TierTrusted, time.Hour)
	indexMembership(t, authority, userID, privileged, user.TierPrivilegedMember, time.Hour)

	for _, c := range []struct {
		name string
		id   *astral.Identity
		want map[user.Tier]bool
	}{
		{"a member", member, map[user.Tier]bool{user.TierMember: true}},
		{"a trusted node", trusted, map[user.Tier]bool{user.TierMember: true, user.TierTrusted: true}},
		{"a privileged node", privileged, map[user.Tier]bool{user.TierMember: true, user.TierTrusted: true, user.TierPrivilegedMember: true}},
		{"a stranger", astral.GenerateIdentity(), map[user.Tier]bool{}},
	} {
		for _, min := range []user.Tier{user.TierMember, user.TierTrusted, user.TierPrivilegedMember, "", "owner"} {
			if got := mod.AtLeast(c.id, min); got != c.want[min] {
				t.Errorf("%s: AtLeast(%q) = %v, want %v", c.name, min, got, c.want[min])
			}
		}
	}
}
