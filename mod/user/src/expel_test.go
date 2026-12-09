package user

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	cryptosrc "github.com/astralp2p/astrald/mod/crypto/src"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// banModule builds a Module backed by an in-memory ban store, with issuer set as
// the active contract's issuer so IssueMembership's expelled guard can run.
func banModule(t testing.TB, issuer *astral.Identity) *Module {
	t.Helper()
	mod := &Module{db: testDB(t)}
	// seed the active-contract store directly; the tree.Value is unbound in tests,
	// so Set updates its local cache and ActiveContract() reads it back.
	err := mod.config.ActiveContract.Set(nil, &auth.SignedContract{Contract: &auth.Contract{Issuer: issuer}})
	if err != nil {
		t.Fatalf("seed active contract: %v", err)
	}
	return mod
}

// TestModule_isExpelled covers the guard's decision: a subject reads as expelled
// only for the issuer that banned it.
func TestModule_isExpelled(t *testing.T) {
	issuer := astral.GenerateIdentity()
	banned := astral.GenerateIdentity()
	allowed := astral.GenerateIdentity()

	mod := banModule(t, issuer)
	if err := mod.db.StoreExpulsion(sampleSigned(issuer, banned)); err != nil {
		t.Fatalf("store: %v", err)
	}

	if !mod.isExpelled(issuer, banned) {
		t.Error("banned subject not reported as expelled")
	}
	if mod.isExpelled(issuer, allowed) {
		t.Error("un-banned subject reported as expelled")
	}
	// a ban is scoped to its issuer; another issuer's swarm is unaffected
	if mod.isExpelled(astral.GenerateIdentity(), banned) {
		t.Error("ban leaked across issuers")
	}
}

// TestIssueMembership_RefusesExpelled proves the guard refuses a banned subject
// with user.ErrExpelled before any contract is minted — covering both OpAdopt and
// OpRequestMembership, which issue through this single chokepoint.
func TestIssueMembership_RefusesExpelled(t *testing.T) {
	issuer := astral.GenerateIdentity()
	banned := astral.GenerateIdentity()

	mod := banModule(t, issuer)
	if err := mod.db.StoreExpulsion(sampleSigned(issuer, banned)); err != nil {
		t.Fatalf("store: %v", err)
	}

	// nil ctx is safe: the guard returns before ctx is read.
	_, err := mod.IssueMembership(nil, banned, user.TierMember)
	if !errors.Is(err, user.ErrExpelled) {
		t.Fatalf("expected ErrExpelled, got %v", err)
	}
}

// TestIssueMembership_UnheldIssuerKey: an issuer key the node does not hold
// fails with one "sign as issuer: " prefix, not two.
func TestIssueMembership_UnheldIssuerKey(t *testing.T) {
	mod := banModule(t, astral.GenerateIdentity())
	mod.Auth = &authsrc.Module{Deps: authsrc.Deps{Crypto: &cryptosrc.Module{}}}

	_, err := mod.IssueMembership(astral.NewContext(nil), astral.GenerateIdentity(), user.TierMember)
	if err == nil {
		t.Fatal("IssueMembership signed with an issuer key the node does not hold")
	}
	if want := "sign as issuer: no signing scheme available for key "; !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("IssueMembership err = %q; want prefix %q", err, want)
	}
}

// pushed is one push a targetPusher recorded.
type pushed struct {
	target *astral.Identity
	obj    astral.Object
}

// targetPusher records every push and answers it with nil.
type targetPusher struct {
	objectsmod.Module
	pushes chan pushed
}

func (p *targetPusher) Push(_ *astral.Context, target *astral.Identity, obj astral.Object) error {
	p.pushes <- pushed{target: target, obj: obj}
	return nil
}

// forgingCrypto signs with a signature the fixtures refuse.
type forgingCrypto struct{ markerCrypto }

func (forgingCrypto) Sign(*astral.Context, *crypto.PublicKey, crypto.SignableTextObject) (*crypto.Signature, error) {
	return forgedSig(), nil
}

// TestExpelAddsExpulsionToStore: Expel adds the ban it answers to SwarmState,
// and the store's hook records the ban, refuses the subject and closes its
// links before the push to the subject starts.
func TestExpelAddsExpulsionToStore(t *testing.T) {
	subject := astral.GenerateIdentity()
	f, steps := orderedFixture(t, subject)
	f.mod.Deps.Crypto = signingCrypto{}

	signed, err := f.mod.Expel(astral.NewContext(nil), subject)
	if err != nil {
		t.Fatalf("Expel: %v", err)
	}

	stored, ok := f.mod.swarmState.Get(mustID(t, signed))
	if !ok {
		t.Fatal("the swarm state lacks the ban Expel answered")
	}
	ban, _ := stored.(*user.SignedExpulsion)
	if ban.IsNil() || !ban.Subject.IsEqual(subject) || !ban.Issuer.IsEqual(f.userID) {
		t.Fatalf("the swarm state holds %v; want the user's ban of %v", stored, subject)
	}
	if head := f.mod.swarmState.Head(); head != 1 {
		t.Fatalf("the swarm state holds %d entries; want the ban alone", head)
	}
	bans, err := f.mod.db.Expulsions(f.userID)
	if err != nil || len(bans) != 1 || !bans[0].Subject.IsEqual(subject) {
		t.Fatalf("the ban table holds %v, %v; want the ban of %v", bans, err, subject)
	}
	if !f.mod.isBanned(subject) {
		t.Fatal("the subject is not banned")
	}
	requireSteps(t, steps, "close", "push", "enforce")
}

// TestExpelPushesToSubjectOnly: Expel pushes the ban to the subject alone; the
// members of the swarm pull it from SwarmState.
func TestExpelPushesToSubjectOnly(t *testing.T) {
	f := newReceiverFixture(t, astral.GenerateIdentity())
	pusher := &targetPusher{pushes: make(chan pushed, testPushBuffer)}
	f.mod.Deps.Objects = pusher
	f.mod.Deps.Crypto = signingCrypto{}
	f.addSibling()
	f.addSibling()
	subject := f.addSibling()

	signed, err := f.mod.Expel(astral.NewContext(nil), subject)
	if err != nil {
		t.Fatalf("Expel: %v", err)
	}

	select {
	case p := <-pusher.pushes:
		if !p.target.IsEqual(subject) || p.obj != signed {
			t.Fatalf("pushed %v to %v; want the ban to the subject %v", p.obj, p.target, subject)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the ban was not pushed to the subject")
	}
	select {
	case p := <-pusher.pushes:
		t.Fatalf("pushed %v to %v; want one push, to the subject", p.obj, p.target)
	case <-time.After(quiet):
	}
}

// TestExpelStopsWhenTheStoreRefuses: a ban that SwarmState refuses is neither
// recorded nor pushed, and Expel answers the refusal.
func TestExpelStopsWhenTheStoreRefuses(t *testing.T) {
	subject := astral.GenerateIdentity()
	f, steps := orderedFixture(t, subject)
	f.mod.Deps.Crypto = forgingCrypto{}

	if _, err := f.mod.Expel(astral.NewContext(nil), subject); !errors.Is(err, swarmstate.ErrRejected) {
		t.Fatalf("Expel err = %v; want %v", err, swarmstate.ErrRejected)
	}
	if head := f.mod.swarmState.Head(); head != 0 {
		t.Fatalf("the swarm state holds %d entries; want none", head)
	}
	if n := expulsionRowCount(t, f.mod.db); n != 0 {
		t.Fatalf("expulsion rows = %d, want 0", n)
	}
	requireSteps(t, steps)
}
