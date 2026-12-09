package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// bannedModule is banModule on a node of its own, which isBanned exempts.
func bannedModule(t *testing.T, issuer *astral.Identity) *Module {
	t.Helper()
	mod := banModule(t, issuer)
	nodeID := astral.GenerateIdentity()
	mod.node = &identityNode{id: nodeID}
	mod.log = log.New(nodeID)
	return mod
}

// TestIsBannedReadsTheActiveUsersBans: a subject the active user banned is
// banned, any other identity is not, and a ban made under another issuer
// reaches nobody.
func TestIsBannedReadsTheActiveUsersBans(t *testing.T) {
	issuer := astral.GenerateIdentity()
	banned, allowed, foreign := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := bannedModule(t, issuer)
	seedBans(t, mod, sampleSigned(issuer, banned), sampleSigned(astral.GenerateIdentity(), foreign))

	if !mod.isBanned(banned) {
		t.Error("banned subject: want banned")
	}
	if mod.isBanned(allowed) {
		t.Error("unbanned identity: want not banned")
	}
	if mod.isBanned(foreign) {
		t.Error("subject of another issuer's ban: want not banned")
	}
}

// TestIsBannedExemptsTheNodeAndTheUser: a stored ban on this node or on the
// user changes nothing, so an expelled node never refuses itself between
// storing its ban and leaving the swarm.
func TestIsBannedExemptsTheNodeAndTheUser(t *testing.T) {
	issuer := astral.GenerateIdentity()
	mod := bannedModule(t, issuer)
	seedBans(t, mod, sampleSigned(issuer, mod.node.Identity()), sampleSigned(issuer, issuer))

	if mod.isBanned(mod.node.Identity()) {
		t.Error("this node: want not banned despite its stored ban")
	}
	if mod.isBanned(issuer) {
		t.Error("the user: want not banned despite its stored ban")
	}
}

// TestIsBannedIsFalseWithoutAnActiveContract: with no user nobody is banned,
// whatever SwarmState holds and whatever was loaded before.
func TestIsBannedIsFalseWithoutAnActiveContract(t *testing.T) {
	issuer := astral.GenerateIdentity()
	banned := astral.GenerateIdentity()
	mod := bannedModule(t, issuer)
	seedBans(t, mod, sampleSigned(issuer, banned))
	if !mod.isBanned(banned) {
		t.Fatal("banned subject: want banned while the contract is active")
	}

	if err := mod.config.ActiveContract.Clear(nil); err != nil {
		t.Fatalf("clear active contract: %v", err)
	}
	if mod.isBanned(banned) {
		t.Error("no active contract: want not banned even before the set is refreshed")
	}
	mod.refreshBans()
	if mod.isBanned(banned) {
		t.Error("no active contract: want not banned after the refresh")
	}
}

// TestIsBannedAnswersFromMemory: once the ban set is built, isBanned answers
// from it alone; the module has no SwarmState left, so any read of the store
// panics.
func TestIsBannedAnswersFromMemory(t *testing.T) {
	issuer := astral.GenerateIdentity()
	banned, allowed := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := bannedModule(t, issuer)
	seedBans(t, mod, sampleSigned(issuer, banned))
	mod.swarmState = nil

	if !mod.isBanned(banned) {
		t.Error("banned subject: want banned")
	}
	if mod.isBanned(allowed) {
		t.Error("unbanned identity: want not banned")
	}
	if !mod.isExpelled(issuer, banned) || mod.banOn(banned) == nil {
		t.Error("isExpelled and banOn disagree with isBanned")
	}
}

// TestIsBannedFailsClosedUntilTheBansAreBuilt: before Run builds the ban set,
// every identity but this node and the user is banned; once the set is built
// from a SwarmState without bans, an identity is not.
func TestIsBannedFailsClosedUntilTheBansAreBuilt(t *testing.T) {
	issuer := astral.GenerateIdentity()
	other := astral.GenerateIdentity()
	mod := bannedModule(t, issuer)
	mod.bans.Store(nil)

	if !mod.isBanned(other) {
		t.Error("an identity before the bans are built: want banned")
	}
	if mod.isBanned(mod.node.Identity()) || mod.isBanned(issuer) {
		t.Error("this node and the user before the bans are built: want not banned")
	}

	mod.refreshBans()
	if mod.isBanned(other) {
		t.Error("an unbanned identity after the bans are built: want not banned")
	}
}

// TestCheckNotExpelledWaitsForTheBans: before Run builds the ban set, the ban
// check of an op waits for ready, then answers from the built set; a context
// that ends first ends the wait with an error.
func TestCheckNotExpelledWaitsForTheBans(t *testing.T) {
	issuer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := bannedModule(t, issuer)
	mod.bans.Store(nil)
	mod.ready = make(chan struct{})

	ctx, cancel := astral.NewContext(nil).WithCancel()
	cancel()
	if err := mod.checkNotExpelled(ctx, issuer, subject); err == nil {
		t.Fatal("an ended context: want an error")
	}

	done := make(chan error, 1)
	go func() { done <- mod.checkNotExpelled(astral.NewContext(nil), issuer, subject) }()
	select {
	case err := <-done:
		t.Fatalf("answered %v before ready; want a wait", err)
	case <-time.After(50 * time.Millisecond):
	}

	mod.refreshBans()
	close(mod.ready)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("an unbanned subject after ready: %v; want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("the check did not return after ready")
	}
}
