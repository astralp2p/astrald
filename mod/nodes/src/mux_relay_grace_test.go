package nodes

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/nodes/frames"
)

// contractAuth permits the relay once the test indexes its contract, and
// signals each Authorize call on checks.
type contractAuth struct {
	authmod.Module
	indexed atomic.Bool
	calls   atomic.Int32
	checks  chan struct{}
}

func newContractAuth() *contractAuth {
	return &contractAuth{checks: make(chan struct{}, 16)}
}

func (a *contractAuth) Authorize(*astral.Context, authapi.ActionObject) bool {
	a.calls.Add(1)
	ok := a.indexed.Load()
	select {
	case a.checks <- struct{}{}:
	default:
	}
	return ok
}

// awaitCheck waits for the next Authorize call.
func (a *contractAuth) awaitCheck(t *testing.T) {
	t.Helper()
	select {
	case <-a.checks:
	case <-time.After(effectTimeout):
		t.Fatal("the relay was never checked against the contracts")
	}
}

// relayAnswer is the Response code to one relayed query and the time it took.
type relayAnswer struct {
	code    astral.Uint8
	elapsed time.Duration
}

// graceRelay runs a mux of mod for the relaying node remoteID and returns the
// relaying end and the router that receives the admitted queries.
func graceRelay(t *testing.T, mod *Module, remoteID *astral.Identity) (*channel.Channel, *answeringRouter) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })

	m := &Mux{
		mod:            mod,
		ch:             channel.New(a, channel.WithLockedWrites()),
		localIdentity:  mod.node.Identity(),
		remoteIdentity: remoteID,
		routerSet:      make(chan struct{}),
	}
	router := &answeringRouter{reply: "answer", routed: make(chan *astral.InFlightQuery, 1)}
	m.SetRouter(router)
	go func() {
		for {
			obj, err := m.ch.Receive()
			if err != nil || m.Handle(obj) != nil {
				return
			}
		}
	}()
	return channel.New(b, channel.WithLockedWrites()), router
}

// sendRelay sends one RelayQuery frame for caller over peer and returns the
// channel that receives its Response.
func sendRelay(t *testing.T, peer *channel.Channel, caller, target *astral.Identity) <-chan relayAnswer {
	t.Helper()
	nonce := astral.NewNonce()
	sent := time.Now()
	err := peer.Send(&frames.RelayQuery{
		CallerID: caller,
		TargetID: target,
		Query:    frames.Query{Nonce: nonce, Query: "ping"},
	})
	if err != nil {
		t.Fatalf("send relay query: %v", err)
	}

	got := make(chan relayAnswer, 1)
	go func() {
		for {
			obj, err := peer.Receive()
			if err != nil {
				return
			}
			if r, ok := obj.(*frames.Response); ok && r.Nonce == nonce {
				got <- relayAnswer{code: astral.Uint8(r.ErrCode), elapsed: time.Since(sent)}
				return
			}
		}
	}()
	return got
}

// graceModule is a claimed node self whose swarm holds relayer, with auth and
// a relay-contract grace of grace.
func graceModule(self, relayer *astral.Identity, auth authmod.Module, grace time.Duration) *Module {
	return &Module{
		Deps:               Deps{Auth: auth, User: claimedBy(astral.GenerateIdentity(), self, relayer)},
		node:               &identityNode{id: self},
		log:                log.New(self),
		relayContractGrace: grace,
	}
}

// TestRelayAdmittedWhenTheContractArrivesDuringTheGrace: a member relays for
// an app whose relay contract this node has not indexed yet; the contract is
// indexed during the grace, and the query is routed as the app before the
// grace ends (D205, e2e app-contract-late-sibling).
func TestRelayAdmittedWhenTheContractArrivesDuringTheGrace(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	mod := graceModule(self, relayer, auth, time.Minute)
	peer, router := graceRelay(t, mod, relayer)

	answer := sendRelay(t, peer, app, self)
	auth.awaitCheck(t)
	auth.indexed.Store(true)
	mod.onContractIndexed(&authapi.SignedContract{})

	select {
	case a := <-answer:
		if a.code != 0 {
			t.Fatalf("response code %v; want 0, the query routed", a.code)
		}
	case <-time.After(effectTimeout):
		t.Fatal("no response to the relay query after its contract was indexed")
	}
	select {
	case q := <-router.routed:
		if !q.Caller.IsEqual(app) {
			t.Fatalf("routed as %v; want the app %v", q.Caller, app)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the admitted relay query was never routed")
	}
}

// TestRelayRefusedWhenTheGraceEndsWithoutAContract: a member's relay for a
// caller no contract permits is checked again after each index and refused
// with CodeRejected once the grace ends.
func TestRelayRefusedWhenTheGraceEndsWithoutAContract(t *testing.T) {
	const grace = 300 * time.Millisecond
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	mod := graceModule(self, relayer, auth, grace)
	peer, _ := graceRelay(t, mod, relayer)

	answer := sendRelay(t, peer, app, self)
	auth.awaitCheck(t)
	// note: an index of some other contract wakes the wait and changes no verdict.
	mod.onContractIndexed(&authapi.SignedContract{})
	auth.awaitCheck(t)

	select {
	case a := <-answer:
		if a.code != astral.Uint8(frames.CodeRejected) {
			t.Fatalf("response code %v; want CodeRejected %v", a.code, frames.CodeRejected)
		}
		if a.elapsed < grace {
			t.Fatalf("refused after %v; want the grace of %v waited out", a.elapsed, grace)
		}
	case <-time.After(effectTimeout):
		t.Fatal("no response to the relay query after the grace")
	}
	if n := auth.calls.Load(); n != 2 {
		t.Fatalf("Authorize called %d times; want 2, once at arrival and once after the index", n)
	}
}

// TestRelayFromANonMemberIsRefusedWithoutTheGrace: a relayer that is not a
// swarm member is refused at once, with no contract check and no wait.
func TestRelayFromANonMemberIsRefusedWithoutTheGrace(t *testing.T) {
	self, stranger, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	mod := graceModule(self, astral.GenerateIdentity(), auth, time.Minute)
	peer, _ := graceRelay(t, mod, stranger)

	select {
	case a := <-sendRelay(t, peer, app, self):
		if a.code != astral.Uint8(frames.CodeRejected) {
			t.Fatalf("response code %v; want CodeRejected %v", a.code, frames.CodeRejected)
		}
	case <-time.After(effectTimeout):
		t.Fatal("a non-member's relay waited; want an immediate refusal")
	}
	if n := auth.calls.Load(); n != 0 {
		t.Fatalf("Authorize called %d times for a non-member relayer; want 0", n)
	}
}

// TestAuthorizeWithinSeesAnIndexDuringTheCheck: a contract indexed while a
// check runs, after the check read the index, wakes the wait for one more
// check, so the wait never sleeps past it.
func TestAuthorizeWithinSeesAnIndexDuringTheCheck(t *testing.T) {
	mod := &Module{}
	var calls int
	done := make(chan bool, 1)
	go func() {
		ok, _ := mod.authorizeWithin(time.Minute, func() bool {
			calls++
			if calls == 1 {
				mod.onContractIndexed(&authapi.SignedContract{})
				return false
			}
			return true
		})
		done <- ok
	}()

	select {
	case ok := <-done:
		if !ok {
			t.Fatal("authorizeWithin refused; want the check after the index to pass")
		}
	case <-time.After(effectTimeout):
		t.Fatal("the wait missed an index that landed during the check")
	}
}

// TestAuthorizeWithinReportsTheWait: a check that passes at once reports no
// wait, and one that passes after an index reports the time it waited.
func TestAuthorizeWithinReportsTheWait(t *testing.T) {
	mod := &Module{}
	if ok, waited := mod.authorizeWithin(time.Minute, func() bool { return true }); !ok || waited != 0 {
		t.Fatalf("authorizeWithin = %v, %v; want true, 0", ok, waited)
	}

	var passed atomic.Bool
	go func() {
		time.Sleep(20 * time.Millisecond)
		passed.Store(true)
		mod.onContractIndexed(&authapi.SignedContract{})
	}()
	ok, waited := mod.authorizeWithin(effectTimeout, passed.Load)
	if !ok || waited <= 0 {
		t.Fatalf("authorizeWithin = %v, %v; want true after a wait", ok, waited)
	}
}
