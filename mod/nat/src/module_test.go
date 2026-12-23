package nat

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"

	ipapi "github.com/astralp2p/astral-go/api/ip"
	natapi "github.com/astralp2p/astral-go/api/nat"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	natmod "github.com/astralp2p/astrald/mod/nat"
)

func TestSetEnabledNotifiesOnlyOnChange(t *testing.T) {
	reg := &registrationCounter{}
	mod := &Module{services: reg}

	mod.SetEnabled(true)
	mod.SetEnabled(true)

	if !mod.enabled.Load() {
		t.Fatal("module is not enabled after SetEnabled(true)")
	}
	if reg.changed != 1 {
		t.Fatalf("Changed called %d times for two identical SetEnabled(true); want 1", reg.changed)
	}
}

func TestSetEnabledFalseWithdrawsTheService(t *testing.T) {
	reg := &registrationCounter{}
	mod := &Module{services: reg}
	mod.enabled.Store(true)

	mod.SetEnabled(false)

	if reg.changed != 1 {
		t.Fatalf("Changed called %d times after disabling; want 1", reg.changed)
	}
	if u := mod.Evaluate(nil, natmod.ModuleName); bool(u.Available) {
		t.Fatal("Evaluate offers nat after SetEnabled(false)")
	}
}

func TestSetEnabledWithoutRegistrationOnlyStoresTheFlag(t *testing.T) {
	mod := &Module{}

	mod.SetEnabled(true)

	if !mod.enabled.Load() {
		t.Fatal("module is not enabled after SetEnabled(true)")
	}
}

func TestNewPuncherRejectsShortSession(t *testing.T) {
	mod := &Module{log: log.New(nil)}

	p, err := mod.newPuncher(make([]byte, 5))

	if err == nil || !strings.Contains(err.Error(), "session must be 16 bytes") {
		t.Fatalf("newPuncher(5 bytes) error = %v; want \"session must be 16 bytes\"", err)
	}
	if p != nil {
		t.Fatalf("newPuncher(5 bytes) = %v; want nil puncher", p)
	}
}

func TestNewPuncherAdoptsTheGivenSession(t *testing.T) {
	mod := &Module{log: log.New(nil)}
	session := bytes.Repeat([]byte{0x5a}, 16)

	p, err := mod.newPuncher(session)
	if err != nil {
		t.Fatalf("newPuncher(16 bytes) error = %v; want nil", err)
	}
	if !bytes.Equal(p.Session(), session) {
		t.Fatalf("Session() = % x; want % x", p.Session(), session)
	}
}

func TestNewPuncherWiresProgressCallbacks(t *testing.T) {
	mod := &Module{log: log.New(nil)}

	p, err := mod.newPuncher(nil)
	if err != nil {
		t.Fatalf("newPuncher(nil) error = %v; want nil", err)
	}
	if p.callbacks == nil || p.callbacks.OnAttempt == nil || p.callbacks.OnProbeReceived == nil {
		t.Fatalf("callbacks = %+v; want both progress callbacks set", p.callbacks)
	}

	peer := &net.UDPAddr{IP: net.IPv4(203, 0, 113, 9), Port: 6000}
	p.callbacks.OnAttempt(ipapi.IP(peer.IP), peer.Port, []*net.UDPAddr{peer})
	p.callbacks.OnProbeReceived(peer)
}

// holeModule returns a module whose addHole can run: it has a context carrying the
// local identity, a logger and a pool. Cancelling the context ends the hole keep-alives.
func holeModule(t *testing.T) (*Module, *astral.Identity) {
	t.Helper()
	local := astral.GenerateIdentity()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	mod := &Module{
		ctx: astral.NewContext(ctx).WithIdentity(local),
		log: log.New(nil),
	}
	mod.pool = NewHolePool(mod)
	return mod, local
}

func localHole(nonce astral.Nonce, local *astral.Identity, bindPort uint16) natapi.Hole {
	return natapi.Hole{
		Nonce:           nonce,
		ActiveIdentity:  local,
		ActiveBindPort:  astral.Uint16(bindPort),
		PassiveIdentity: astral.GenerateIdentity(),
	}
}

func TestAddHolePutsHoleInPool(t *testing.T) {
	mod, local := holeModule(t)
	nonce := astral.NewNonce()

	mod.addHole(localHole(nonce, local, 0), true)

	h, ok := mod.pool.Get(nonce)
	if !ok {
		t.Fatal("pool does not hold the added hole")
	}
	if h.Nonce != nonce {
		t.Errorf("pooled hole has nonce %v; want %v", h.Nonce, nonce)
	}
}

func TestAddHoleKeepsFirstHoleForDuplicateNonce(t *testing.T) {
	mod, local := holeModule(t)
	nonce := astral.NewNonce()

	mod.addHole(localHole(nonce, local, 0), false)
	first, ok := mod.pool.Get(nonce)
	if !ok {
		t.Fatal("pool does not hold the first hole")
	}

	mod.addHole(localHole(nonce, local, 0), false)

	if n := len(mod.pool.GetAll()); n != 1 {
		t.Fatalf("pool holds %d holes after a duplicate nonce; want 1", n)
	}
	if h, _ := mod.pool.Get(nonce); h != first {
		t.Error("the duplicate replaced the first hole")
	}
}

func TestAddHoleExpiryRemovesHoleFromPool(t *testing.T) {
	mod, local := holeModule(t)
	nonce := astral.NewNonce()
	mod.addHole(localHole(nonce, local, 0), false)

	h, ok := mod.pool.Get(nonce)
	if !ok {
		t.Fatal("pool does not hold the added hole")
	}
	h.Expire()

	if _, ok := mod.pool.Get(nonce); ok {
		t.Fatal("pool still holds the hole after it expired")
	}
}

func TestAddHoleWithBusyBindPortLeavesPoolEmpty(t *testing.T) {
	mod, local := holeModule(t)

	busy, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = busy.Close() })
	port := busy.LocalAddr().(*net.UDPAddr).Port

	mod.addHole(localHole(astral.NewNonce(), local, uint16(port)), false)

	if n := len(mod.pool.GetAll()); n != 0 {
		t.Fatalf("pool holds %d holes after a bind failure; want 0", n)
	}
}
