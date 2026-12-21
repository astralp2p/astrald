package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
	"gorm.io/gorm"
)

func testDB(t testing.TB) *DB {
	t.Helper()

	gdb, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	db := &DB{DB: gdb}
	if err := db.AutoMigrate(&dbMnemonic{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func sampleSigned(issuer, subject *astral.Identity) *user.SignedExpulsion {
	return &user.SignedExpulsion{
		Expulsion: &user.Expulsion{
			Issuer:     issuer,
			Subject:    subject,
			ExpelledAt: astral.Time(time.Unix(1700000000, 123456789).UTC()),
		},
		IssuerSig: &crypto.Signature{
			Scheme: crypto.SchemeASN1,
			Data:   astral.Bytes16("dummy-signature-bytes"),
		},
	}
}

// bareStore returns a SwarmState in memory that checks nothing, admits every
// entry and runs no hook.
func bareStore() *swarmstate.Store {
	accept := func(swarmstate.View, astral.Object) swarmstate.Verdict { return swarmstate.Accept }
	return swarmstate.New(newMemFiles(), swarmstate.UserKinds(), func(astral.Object) error { return nil }, accept)
}

// withoutBans gives mod the empty ban set that Run builds from an empty
// SwarmState.
//
// note: a module without a ban set models one Run has not loaded yet, and
// every ban check fails closed in it.
func withoutBans(mod *Module) *Module {
	mod.bans.Store(&banSet{})
	return mod
}

// seedBans adds bans to the SwarmState of mod, a bare one when mod has none,
// and rebuilds the ban set.
//
// note: a SwarmState with the module's hook runs it; a receiverFixture seeds
// its bans with seedBan instead.
func seedBans(t testing.TB, mod *Module, bans ...*user.SignedExpulsion) {
	t.Helper()
	if mod.swarmState == nil {
		mod.swarmState = bareStore()
	}
	for _, ban := range bans {
		if _, err := mod.swarmState.Add(astral.NewContext(nil), ban); err != nil {
			t.Fatalf("add the ban on %v: %v", ban.Subject, err)
		}
	}
	mod.refreshBans()
}

// laterBan is sampleSigned signed at a later time, so its entry differs.
func laterBan(issuer, subject *astral.Identity) *user.SignedExpulsion {
	ban := sampleSigned(issuer, subject)
	ban.ExpelledAt = astral.Time(ban.ExpelledAt.Time().Add(time.Minute))
	return ban
}

// TestExpulsionsOfKeepsTheFirstBanOfAPair: the set lists each issuer and
// subject pair once, with the ban the set holds first, in set order; a ban of
// the same subject by another issuer is its own pair.
func TestExpulsionsOfKeepsTheFirstBanOfAPair(t *testing.T) {
	issuer, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	s1, s2 := astral.GenerateIdentity(), astral.GenerateIdentity()
	first, again := sampleSigned(issuer, s1), laterBan(issuer, s1)
	second, foreign := sampleSigned(issuer, s2), sampleSigned(other, s1)
	mod := &Module{}
	seedBans(t, mod, first, second, again, foreign)

	got := expulsionsOf(mod.swarmState)
	want := []*user.SignedExpulsion{first, second, foreign}
	if !sameBans(t, got, want) {
		t.Errorf("expulsionsOf listed %v; want the first ban of each pair, in set order", got)
	}
	if !sameBans(t, []*user.SignedExpulsion{mod.banOf(issuer, s1)}, want[:1]) {
		t.Error("banOf does not answer the first ban of the pair")
	}
	if !sameBans(t, mod.expulsionsBy(issuer), want[:2]) {
		t.Error("expulsionsBy(issuer) does not list the first ban of each of its subjects")
	}
}

// sameBans reports whether got and want hold the same entries in the same
// order.
func sameBans(t *testing.T, got, want []*user.SignedExpulsion) bool {
	t.Helper()
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] == nil || *mustID(t, got[i]) != *mustID(t, want[i]) {
			return false
		}
	}
	return true
}
