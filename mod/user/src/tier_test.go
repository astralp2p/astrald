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

	// why: user.NewMembership refuses a validity that is not positive, and an
	// expired row needs one.
	c := membershipOf(t, issuer, subject, tier, time.Hour)
	c.ExpiresAt = astral.Time(time.Now().Add(validity))

	sig := &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("unchecked")}
	sc := &auth.SignedContract{
		Contract:   c,
		IssuerSig:  sig,
		SubjectSig: sig,
	}
	if err := authority.IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("index %v membership: %v", tier, err)
	}
}

// checkTier marks the test failed unless TierOf(id) answers want, where ""
// means no tier.
func checkTier(t *testing.T, mod *Module, name string, id *astral.Identity, want user.Tier) {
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

	checkTier(t, mod, "a member", member, user.TierMember)
	checkTier(t, mod, "a trusted node", trusted, user.TierTrusted)
	checkTier(t, mod, "a privileged node", privileged, user.TierPrivilegedMember)
	checkTier(t, mod, "a node of another issuer", foreign, "")
	checkTier(t, mod, "a contract with two tier permits", twoPermits, "")
	checkTier(t, mod, "a stranger", stranger, "")
	checkTier(t, mod, "the zero identity", &astral.Identity{}, "")
	checkTier(t, mod, "nil", nil, "")

	unclaimed := &Module{Deps: Deps{Auth: authority}}
	checkTier(t, unclaimed, "a privileged node on an unclaimed node", privileged, "")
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

	checkTier(t, mod, "a node whose privileged membership expired", demoted, user.TierMember)
	checkTier(t, mod, "a node whose only membership expired", lapsed, "")
	checkTier(t, mod, "an expelled node", expelled, "")
	checkTier(t, mod, "a sibling", sibling, user.TierTrusted)

	sqlDB, err := mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	checkTier(t, mod, "an expelled node while the ban store cannot be read", expelled, "")
	checkTier(t, mod, "a sibling while the ban store cannot be read", sibling, "")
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
		for _, floor := range []user.Tier{user.TierMember, user.TierTrusted, user.TierPrivilegedMember, "", "owner"} {
			if got := mod.AtLeast(c.id, floor); got != c.want[floor] {
				t.Errorf("%s: AtLeast(%q) = %v, want %v", c.name, floor, got, c.want[floor])
			}
		}
	}
}
