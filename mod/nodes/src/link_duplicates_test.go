package nodes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/events"
	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	nodesapi "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/tor"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
)

// settleTimeout bounds how long a test waits for both ends to agree on their links.
const settleTimeout = 3 * time.Second

// idOrderRounds caps the rounds a test runs until it has seen both orders of
// two random link ids.
// note: both orders fail to come up in 16 rounds about once in 30000 runs.
const idOrderRounds = 16

// hookEvents records events and runs onCreated, when set, for each LinkCreatedEvent.
type hookEvents struct {
	recordingEvents
	onCreated func()
}

func (e *hookEvents) Emit(data astral.Object) *events.Event {
	if _, ok := data.(*nodesapi.LinkCreatedEvent); ok && e.onCreated != nil {
		e.onCreated()
	}
	return e.recordingEvents.Emit(data)
}

// linkEnd is one node of a simulated pair: a module with its own key, pool and events.
type linkEnd struct {
	mod    *Module
	id     *astral.Identity
	events *hookEvents
}

func newLinkEnd(t *testing.T) *linkEnd {
	t.Helper()
	key := newNegotiationKey(t)
	id := astral.IdentityFromPubKey(key.PubKey())
	ev := &hookEvents{}
	mod := &Module{
		Deps:       Deps{Events: ev},
		privateKey: &crypto.PrivateKey{Key: key.Serialize()},
		node:       &identityNode{id: id},
		log:        log.New(id),
		ctx:        astral.NewContext(context.Background()),
	}
	mod.linkPool = NewLinkPool(mod)
	t.Cleanup(mod.linkPool.Close)
	return &linkEnd{mod: mod, id: id, events: ev}
}

// newLinkPair returns two ends ordered by identity: lower first.
func newLinkPair(t *testing.T) (lower, higher *linkEnd) {
	t.Helper()
	a, b := newLinkEnd(t), newLinkEnd(t)
	if bytes.Compare(identityKey(a.id), identityKey(b.id)) > 0 {
		a, b = b, a
	}
	return a, b
}

// tcpPair returns both ends of a loopback TCP connection.
// why not net.Pipe: an unbuffered pipe deadlocks when both ends ping at once,
// since each read loop blocks writing its pong; a socket buffers them.
func tcpPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer l.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := l.Accept()
		accepted <- c
	}()
	a, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	b := <-accepted
	if b == nil {
		t.Fatal("accept failed")
	}
	t.Cleanup(func() {
		_ = a.Close()
		_ = b.Close()
	})
	return a, b
}

// pipeTo returns the dialer's end of a connection whose other end to accepts as an inbound link.
func (to *linkEnd) pipeTo(t *testing.T) exonetmod.Conn {
	t.Helper()
	a, b := tcpPair(t)
	go func() { _ = to.mod.EstablishInboundLink(context.Background(), &negotiationPipeConn{Conn: b}) }()
	return &negotiationPipeConn{Conn: a, outbound: true}
}

// dial links from to `to` and returns the dialer's link, already added to both pools.
// why the created event: the inbound end emits it after it offers the link to
// its waiting callers, so a caller that subscribes after dial never gets the link.
func (from *linkEnd) dial(t *testing.T, to *linkEnd) *Link {
	t.Helper()
	raw, err := from.mod.EstablishOutboundLink(context.Background(), to.id, to.pipeTo(t))
	if err != nil {
		t.Fatalf("EstablishOutboundLink: %v", err)
	}
	link := raw.(*Link)
	waitFor(t, "the inbound end to add the link", func() bool { return to.created(link.id) })
	return link
}

// created reports whether e emitted a LinkCreatedEvent for the link with id.
func (e *linkEnd) created(id astral.Nonce) bool {
	for _, ev := range e.events.recorded() {
		if c, ok := ev.(*nodesapi.LinkCreatedEvent); ok && c.LinkID == id {
			return true
		}
	}
	return false
}

// strategyLink dials to the way a strategy does and offers the link to the dialer's pool.
func (from *linkEnd) strategyLink(t *testing.T, to *linkEnd) *Link {
	t.Helper()
	link := from.dial(t, to)
	from.mod.linkPool.offerStrategyLink(link, nodesmod.StrategyBasic)
	return link
}

// requireExcess fails unless one end closed the link with ErrExcessLink; copies are the link's objects at both ends.
func requireExcess(t *testing.T, copies ...*Link) {
	t.Helper()
	for _, l := range copies {
		if errors.Is(l.Err(), nodesmod.ErrExcessLink) {
			return
		}
	}
	errs := make([]error, len(copies))
	for i, l := range copies {
		errs[i] = l.Err()
	}
	t.Fatalf("losing link closed with %v; want %v at one end", errs, nodesmod.ErrExcessLink)
}

// find returns the pooled link with id, or nil.
func (e *linkEnd) find(id astral.Nonce) *Link {
	for _, l := range e.mod.linkPool.links.Clone() {
		if l.id == id {
			return l
		}
	}
	return nil
}

// liveIDs returns the ids of the live pooled links to peer.
func (e *linkEnd) liveIDs(peer *linkEnd) []astral.Nonce {
	var ids []astral.Nonce
	for _, l := range e.mod.linkPool.links.Clone() {
		if l.Err() == nil && l.RemoteIdentity().IsEqual(peer.id) {
			ids = append(ids, l.id)
		}
	}
	return ids
}

// closedEvents counts the LinkClosedEvents this end emitted so far.
func (e *linkEnd) closedEvents() int {
	n := 0
	for _, ev := range e.events.recorded() {
		if _, ok := ev.(*nodesapi.LinkClosedEvent); ok {
			n++
		}
	}
	return n
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(settleTimeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %v", settleTimeout, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// requireOneSharedLink fails unless both ends settle on exactly one live link to each other, the same link, and keep it.
func requireOneSharedLink(t *testing.T, a, b *linkEnd) astral.Nonce {
	t.Helper()
	agree := func() bool {
		ia, ib := a.liveIDs(b), b.liveIDs(a)
		return len(ia) == 1 && len(ib) == 1 && ia[0] == ib[0]
	}
	deadline := time.Now().Add(settleTimeout)
	for !agree() {
		if time.Now().After(deadline) {
			t.Fatalf("ends hold live links %v and %v; want one shared link", a.liveIDs(b), b.liveIDs(a))
		}
		time.Sleep(10 * time.Millisecond)
	}
	// why: a late close would leave no link; the agreement must hold.
	time.Sleep(200 * time.Millisecond)
	if !agree() {
		t.Fatalf("after settling, ends hold live links %v and %v; want one shared link", a.liveIDs(b), b.liveIDs(a))
	}
	return a.liveIDs(b)[0]
}

// stubDialTo makes e's exonet dial peer over a pipe for every endpoint, and resolve one tcp and one tor row for every identity.
func (e *linkEnd) stubDialTo(t *testing.T, peer *linkEnd) {
	t.Helper()
	e.mod.Exonet = &stubExonet{dial: func(*astral.Context, exonetapi.Endpoint) (exonetmod.Conn, error) {
		return peer.pipeTo(t), nil
	}}
	e.mod.resolvers.Add(&stubResolver{rows: []*nodesapi.EndpointWithTTL{
		nodesapi.NewEndpointWithTTL(mustTCP(t, "127.0.0.1:1791")),
		nodesapi.NewEndpointWithTTL(&tor.Endpoint{}),
	}})
}

// TestStrategyLinkWithoutWatcherStays: AC1. A basic round that nobody waits
// for, to a peer with no other link, leaves its link in both pools, open.
func TestStrategyLinkWithoutWatcherStays(t *testing.T) {
	for _, byLower := range []bool{true, false} {
		t.Run(map[bool]string{true: "lower dials", false: "higher dials"}[byLower], func(t *testing.T) {
			from, to := newLinkPair(t)
			if !byLower {
				from, to = to, from
			}
			from.stubDialTo(t, to)
			s := (&BasicLinkStrategyFactory{mod: from.mod, networks: basicNetworks}).Build(to.id)
			done, release := s.Join(astral.NewContext(context.Background()))
			defer release()
			select {
			case <-done:
			case <-time.After(settleTimeout):
				t.Fatal("basic round did not finish")
			}

			requireOneSharedLink(t, from, to)
			if n := from.closedEvents(); n != 0 {
				t.Fatalf("dialer closed %v links; want none for the only link to its peer", n)
			}
		})
	}
}

// TestDuplicateStrategyLinkPrunedBySameRuleOnBothEnds: AC2. With a live link
// between the pair, a second strategy link leaves exactly one link, the same
// on both ends: the link the lower identity dialed, else the link with the lower id.
func TestDuplicateStrategyLinkPrunedBySameRuleOnBothEnds(t *testing.T) {
	const byID = 0
	for _, tc := range []struct {
		name          string
		first, second bool // true: the lower identity dials
		keep          int  // 1: the first link, 2: the second, byID: the link with the lower id
	}{
		{"lower then lower", true, true, byID},
		{"lower then higher", true, false, 1},
		{"higher then lower", false, true, 2},
		{"higher then higher", false, false, byID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// why rounds: link ids are random, so a round checks one id order,
			// and a byID case runs until it has checked both.
			seen := map[bool]bool{}
			for round := 0; round < idOrderRounds && len(seen) < 2; round++ {
				secondLower := requireDuplicatePruned(t, tc.first, tc.second, tc.keep)
				if tc.keep != byID {
					return
				}
				seen[secondLower] = true
			}
			if len(seen) < 2 {
				t.Fatalf("%v rounds dialed the second link with the lower id: %v only; want both orders", idOrderRounds, seen)
			}
		})
	}
}

// requireDuplicatePruned dials two strategy links between a new pair, the
// first and then the second by the lower identity when firstByLower and
// secondByLower, and fails unless both ends keep the link keep names: 1 the
// first, 2 the second, 0 the link with the lower id. It reports whether the
// second link has the lower id.
func requireDuplicatePruned(t *testing.T, firstByLower, secondByLower bool, keep int) bool {
	t.Helper()
	lower, higher := newLinkPair(t)
	// dial returns the new link at the dialer and at the other end.
	dial := func(byLower bool) [2]*Link {
		from, to := higher, lower
		if byLower {
			from, to = lower, higher
		}
		link := from.dial(t, to)
		remote := to.find(link.id)
		from.mod.linkPool.offerStrategyLink(link, nodesmod.StrategyBasic)
		return [2]*Link{link, remote}
	}
	first := dial(firstByLower)
	second := dial(secondByLower)

	secondLower := second[0].id < first[0].id
	kept, loser := first, second
	if keep == 2 || keep == 0 && secondLower {
		kept, loser = second, first
	}
	if got := requireOneSharedLink(t, lower, higher); got != kept[0].id {
		t.Fatalf("both ends kept link %v; want %v", got, kept[0].id)
	}
	requireExcess(t, loser[:]...)
	return secondLower
}

// TestForcedRequestKeepsOutrankedLink: a link a caller asked for as new is
// not pruned, even when an existing link outranks it.
func TestForcedRequestKeepsOutrankedLink(t *testing.T) {
	lower, higher := newLinkPair(t)
	lower.strategyLink(t, higher)

	w := higher.mod.linkPool.subscribe(func(*Link, *string) bool { return true }, true)
	defer higher.mod.linkPool.unsubscribe(w)
	forced := higher.strategyLink(t, lower)

	select {
	case got := <-w.ch:
		if got != forced {
			t.Fatalf("forced watcher got link %v; want the new link %v", got.id, forced.id)
		}
	default:
		t.Fatal("forced watcher got no link")
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(higher.liveIDs(lower)); n != 2 || forced.Err() != nil {
		t.Fatalf("higher holds %v live links, forced link error %v; want 2 and none", n, forced.Err())
	}
}

// TestForcedLinkSurvivesLaterLinkWithLowerID: one end dials two links; a
// watcher that asked for a new link takes the one with the higher id, then the
// other settles. The forced link stays at both ends, and the later link closes
// as excess, though its id is lower.
func TestForcedLinkSurvivesLaterLinkWithLowerID(t *testing.T) {
	for _, byLower := range []bool{true, false} {
		for round := 0; round < 4; round++ {
			name := fmt.Sprintf("%v dials, round %v", map[bool]string{true: "lower", false: "higher"}[byLower], round)
			t.Run(name, func(t *testing.T) {
				from, to := newLinkPair(t)
				if !byLower {
					from, to = to, from
				}
				forced, later := from.dial(t, to), from.dial(t, to)
				if later.id > forced.id {
					forced, later = later, forced
				}

				w := from.mod.linkPool.subscribe(func(*Link, *string) bool { return true }, true)
				from.mod.linkPool.offerStrategyLink(forced, nodesmod.StrategyBasic)
				from.mod.linkPool.unsubscribe(w)
				if got := awaitWatcher(t, w); got != forced {
					t.Fatalf("forced watcher got link %v; want %v", got.id, forced.id)
				}
				from.mod.linkPool.offerStrategyLink(later, nodesmod.StrategyBasic)

				if kept := requireOneSharedLink(t, from, to); kept != forced.id {
					t.Fatalf("both ends kept link %v; want the forced link %v", kept, forced.id)
				}
				requireExcess(t, later, to.find(later.id))
			})
		}
	}
}

// TestTorDeliversBeforeDone: AC3. A RetrieveLink waiting on the tor strategy
// gets the link: the strategy is not Done while its link is undelivered.
func TestTorDeliversBeforeDone(t *testing.T) {
	a, b := newLinkPair(t)
	a.stubDialTo(t, b)
	a.mod.strategyFactories.Set(nodesmod.StrategyTor, &TorLinkStrategyFactory{
		mod:     a.mod,
		network: "tor",
		config: TorLinkStrategyConfig{
			QuickRetries:      1,
			Retries:           1,
			SignalTimeout:     settleTimeout,
			BackgroundTimeout: time.Second,
		},
	})

	// note: holding the pool lock once the link is registered stalls its delivery.
	var once sync.Once
	stalled := make(chan struct{})
	a.events.onCreated = func() {
		once.Do(func() {
			a.mod.linkPool.mu.Lock()
			close(stalled)
		})
	}

	ctx := astral.NewContext(context.Background())
	result := a.mod.linkPool.RetrieveLink(ctx, b.id, WithStrategies(nodesmod.StrategyTor))

	select {
	case <-stalled:
	case <-time.After(settleTimeout):
		t.Fatal("tor strategy produced no link")
	}
	select {
	case r := <-result:
		a.mod.linkPool.mu.Unlock()
		t.Fatalf("RetrieveLink answered (link %v, err %v) before the tor link was delivered", r.Link != nil, r.Err)
	case <-time.After(300 * time.Millisecond):
	}
	a.mod.linkPool.mu.Unlock()

	select {
	case r := <-result:
		if r.Err != nil || r.Link == nil {
			t.Fatalf("RetrieveLink answered err %v; want the tor link", r.Err)
		}
	case <-time.After(settleTimeout):
		t.Fatal("RetrieveLink did not answer")
	}
}

// TestSimultaneousDialsKeepOneLink: AC4. Both ends dial each other at once;
// both end with exactly one live link, the one the lower identity dialed.
func TestSimultaneousDialsKeepOneLink(t *testing.T) {
	t.Run("lower link completes first", func(t *testing.T) {
		lower, higher := newLinkPair(t)
		kept := lower.dial(t, higher)
		pruned := higher.dial(t, lower)
		lower.mod.linkPool.offerStrategyLink(kept, nodesmod.StrategyBasic)
		higher.mod.linkPool.offerStrategyLink(pruned, nodesmod.StrategyBasic)
		if got := requireOneSharedLink(t, lower, higher); got != kept.id {
			t.Fatalf("both ends kept %v; want the lower identity's link %v", got, kept.id)
		}
	})
	t.Run("higher link settles first", func(t *testing.T) {
		lower, higher := newLinkPair(t)
		pruned := higher.strategyLink(t, lower)
		prunedAtLower := lower.find(pruned.id)
		kept := lower.strategyLink(t, higher)
		if got := requireOneSharedLink(t, lower, higher); got != kept.id {
			t.Fatalf("both ends kept %v; want the lower identity's link %v", got, kept.id)
		}
		requireExcess(t, pruned, prunedAtLower)
	})
	t.Run("concurrent basic rounds", func(t *testing.T) {
		for i := 0; i < 10; i++ {
			lower, higher := newLinkPair(t)
			lower.stubDialTo(t, higher)
			higher.stubDialTo(t, lower)
			for _, e := range []*linkEnd{lower, higher} {
				e.mod.strategyFactories.Set(nodesmod.StrategyBasic, &BasicLinkStrategyFactory{mod: e.mod, networks: basicNetworks})
			}

			ctx := astral.NewContext(context.Background())
			rl := lower.mod.linkPool.RetrieveLink(ctx, higher.id, WithStrategies(nodesmod.StrategyBasic))
			rh := higher.mod.linkPool.RetrieveLink(ctx, lower.id, WithStrategies(nodesmod.StrategyBasic))
			atLower, atHigher := <-rl, <-rh
			survivor := requireOneSharedLink(t, lower, higher)
			for _, r := range []LinkResult{atLower, atHigher} {
				if r.Err != nil {
					t.Fatalf("round %v: RetrieveLink: %v", i, r.Err)
				}
			}
			if atLower.Link.id != survivor || atLower.Link.Err() != nil {
				t.Fatalf("round %v: the lower identity's caller got link %v (error %v); want the survivor %v", i, atLower.Link.id, atLower.Link.Err(), survivor)
			}
			// note: the higher identity sees the lower identity's crossing dial
			// only once it arrives; it waits about one round trip for it, so
			// under load its caller may get its own link, which the peer then
			// prunes. That link must not stay open beside the survivor.
			if atHigher.Link.id != survivor && atHigher.Link.Err() == nil {
				t.Fatalf("round %v: the higher identity's caller holds open link %v beside the survivor %v", i, atHigher.Link.id, survivor)
			}
		}
	})
}

// slowConn delays every write by delay nanoseconds, so a negotiation or ping over it stays in progress.
type slowConn struct {
	net.Conn
	delay atomic.Int64
}

func newSlowConn(c net.Conn, d time.Duration) *slowConn {
	s := &slowConn{Conn: c}
	s.delay.Store(int64(d))
	return s
}

func (c *slowConn) Write(p []byte) (int, error) {
	time.Sleep(time.Duration(c.delay.Load()))
	return c.Conn.Write(p)
}

// TestConfirmLiveJoinsKeepalivePing: the keepalive's ping, issued while a
// liveness check's ping waits for its pong, joins that ping instead of
// failing, so the keepalive never closes the healthy link for it.
func TestConfirmLiveJoinsKeepalivePing(t *testing.T) {
	lower, higher := newLinkPair(t)
	a, b := tcpPair(t)
	slow := newSlowConn(a, 0)
	go func() { _ = higher.mod.EstablishInboundLink(context.Background(), &negotiationPipeConn{Conn: b}) }()
	raw, err := lower.mod.EstablishOutboundLink(context.Background(), higher.id, &negotiationPipeConn{Conn: slow, outbound: true})
	if err != nil {
		t.Fatalf("EstablishOutboundLink: %v", err)
	}
	link := raw.(*Link)
	slow.delay.Store(int64(200 * time.Millisecond))

	live := make(chan bool, 1)
	go func() { live <- confirmLive(link) }()
	waitFor(t, "the liveness ping to be in flight", func() bool {
		link.pingMu.Lock()
		defer link.pingMu.Unlock()
		return link.ping != nil
	})

	// note: this is the keepalive's call; pingLoop closes the link on its error.
	if _, err := link.Ping(); err != nil {
		t.Fatalf("a ping issued while another was in flight failed: %v", err)
	}
	if !<-live {
		t.Fatal("confirmLive reported a healthy link dead")
	}
	if err := link.Err(); err != nil {
		t.Fatalf("healthy link closed: %v", err)
	}
}

// slowDialTo makes e's exonet dial peer over a connection whose writes from e take delay each.
func (e *linkEnd) slowDialTo(t *testing.T, peer *linkEnd, delay time.Duration) {
	t.Helper()
	e.mod.Exonet = &stubExonet{dial: func(*astral.Context, exonetapi.Endpoint) (exonetmod.Conn, error) {
		a, b := tcpPair(t)
		go func() { _ = peer.mod.EstablishInboundLink(context.Background(), &negotiationPipeConn{Conn: b}) }()
		return &negotiationPipeConn{Conn: newSlowConn(a, delay), outbound: true}, nil
	}}
	e.mod.resolvers.Add(&stubResolver{rows: []*nodesapi.EndpointWithTTL{nodesapi.NewEndpointWithTTL(mustTCP(t, "127.0.0.1:1791"))}})
}

// awaitWatcher returns the link w receives, failing the test after settleTimeout.
func awaitWatcher(t *testing.T, w *linkWatcher) *Link {
	t.Helper()
	select {
	case l := <-w.ch:
		return l
	case <-time.After(settleTimeout):
		t.Fatal("the waiting caller got no link")
		return nil
	}
}

// requireCallerGotSurvivor fails unless got is the one live link both ends keep.
func requireCallerGotSurvivor(t *testing.T, got *Link, a, b *linkEnd) {
	t.Helper()
	survivor := requireOneSharedLink(t, a, b)
	if got.id != survivor || got.Err() != nil {
		t.Fatalf("the waiting caller got link %v (error %v); want the survivor %v", got.id, got.Err(), survivor)
	}
}

// TestCallerReceivesSurvivorInCrossDial: while the lower identity dials, the
// higher identity's link arrives first; the lower identity's waiting caller
// gets the lower identity's link, the one both ends keep.
func TestCallerReceivesSurvivorInCrossDial(t *testing.T) {
	lower, higher := newLinkPair(t)
	lower.slowDialTo(t, higher, 50*time.Millisecond)
	w := lower.mod.linkPool.subscribe(func(l *Link, _ *string) bool { return l.RemoteIdentity().IsEqual(higher.id) }, false)
	defer lower.mod.linkPool.unsubscribe(w)

	s := (&BasicLinkStrategyFactory{mod: lower.mod, networks: basicNetworks}).Build(higher.id)
	_, release := s.Join(astral.NewContext(context.Background()))
	defer release()
	waitFor(t, "the lower identity's dial to start", func() bool {
		select {
		case <-lower.mod.dials.idle(higher.id):
			return false
		default:
			return true
		}
	})
	rival := higher.dial(t, lower)

	got := awaitWatcher(t, w)
	requireCallerGotSurvivor(t, got, lower, higher)
	if got.id == rival.id {
		t.Fatalf("the waiting caller got the higher identity's link %v; want the lower identity's", rival.id)
	}
}

// TestHigherCallerWaitsForPeerNegotiation: the higher identity settles its own
// link while the lower identity's link is still negotiating with it; its
// waiting caller gets the lower identity's link, the one both ends keep.
func TestHigherCallerWaitsForPeerNegotiation(t *testing.T) {
	lower, higher := newLinkPair(t)
	lower.slowDialTo(t, higher, 50*time.Millisecond)
	w := higher.mod.linkPool.subscribe(func(l *Link, _ *string) bool { return l.RemoteIdentity().IsEqual(lower.id) }, false)
	defer higher.mod.linkPool.unsubscribe(w)

	s := (&BasicLinkStrategyFactory{mod: lower.mod, networks: basicNetworks}).Build(higher.id)
	_, release := s.Join(astral.NewContext(context.Background()))
	defer release()
	waitFor(t, "the lower identity's link to negotiate at the higher identity", func() bool {
		select {
		case <-higher.mod.inboundNegotiations.idle(lower.id):
			return false
		default:
			return true
		}
	})
	own := higher.dial(t, lower)
	higher.mod.linkPool.offerStrategyLink(own, nodesmod.StrategyBasic)

	requireCallerGotSurvivor(t, awaitWatcher(t, w), lower, higher)
}

// TestForcedLinkFromLowerKeepsHigherLink: a link the lower identity forced
// arrives at the higher identity, whose existing strategy link stays open.
func TestForcedLinkFromLowerKeepsHigherLink(t *testing.T) {
	lower, higher := newLinkPair(t)
	old := higher.strategyLink(t, lower)
	oldAtLower := lower.find(old.id)

	w := lower.mod.linkPool.subscribe(func(*Link, *string) bool { return true }, true)
	defer lower.mod.linkPool.unsubscribe(w)
	forced := lower.strategyLink(t, higher)

	time.Sleep(500 * time.Millisecond)
	if old.Err() != nil || oldAtLower.Err() != nil || forced.Err() != nil {
		t.Fatalf("existing link errors %v/%v, forced link error %v; want all open", old.Err(), oldAtLower.Err(), forced.Err())
	}
	if nh, nl := len(higher.liveIDs(lower)), len(lower.liveIDs(higher)); nh != 2 || nl != 2 {
		t.Fatalf("higher holds %v live links, lower %v; want 2 each", nh, nl)
	}
}

// TestCrossDialSettlesWhileAbandonedNegotiationLingers: each end holds an inbound
// negotiation its dialer abandoned, as a kcp row a tcp row beat; a cross-dial still
// settles on the lower identity's link as soon as both links land, not at the ping timeout.
func TestCrossDialSettlesWhileAbandonedNegotiationLingers(t *testing.T) {
	lower, higher := newLinkPair(t)
	defer higher.mod.inboundNegotiations.begin(lower.id)()
	defer lower.mod.inboundNegotiations.begin(higher.id)()

	own := higher.dial(t, lower)
	// why both copies: either end may close the losing link first, and the
	// other end then reads the peer's close.
	ownAtLower := lower.find(own.id)
	go higher.mod.linkPool.offerStrategyLink(own, nodesmod.StrategyBasic)
	rival := lower.dial(t, higher)
	go lower.mod.linkPool.offerStrategyLink(rival, nodesmod.StrategyBasic)

	if survivor := requireOneSharedLink(t, lower, higher); survivor != rival.id {
		t.Fatalf("both ends kept %v; want the lower identity's link %v", survivor, rival.id)
	}
	requireExcess(t, own, ownAtLower)
}

// retrieve returns the link a caller at e gets to peer without asking for a new one.
func (e *linkEnd) retrieve(t *testing.T, peer *linkEnd) *Link {
	t.Helper()
	r := awaitResult(t, "RetrieveLink", e.mod.linkPool.RetrieveLink(astral.NewContext(context.Background()), peer.id))
	if r.Err != nil {
		t.Fatalf("RetrieveLink: %v", r.Err)
	}
	return r.Link
}

// TestDuplicateLinksSameDialerBothEndsAgree: one end dials three links, which
// reach both pools before the dialer settles them, in the order they arrived
// in or in another. The link a caller at either end gets meanwhile is the one
// link both ends keep.
func TestDuplicateLinksSameDialerBothEndsAgree(t *testing.T) {
	for _, byLower := range []bool{true, false} {
		for _, order := range [][3]int{{0, 1, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
			name := fmt.Sprintf("%v dials, settles %v", map[bool]string{true: "lower", false: "higher"}[byLower], order)
			t.Run(name, func(t *testing.T) {
				from, to := newLinkPair(t)
				if !byLower {
					from, to = to, from
				}
				var links [3]*Link
				for i := range links {
					links[i] = from.dial(t, to)
				}
				atFrom, atTo := from.retrieve(t, to), to.retrieve(t, from)

				for _, i := range order {
					from.mod.linkPool.offerStrategyLink(links[i], nodesmod.StrategyBasic)
				}
				kept := requireOneSharedLink(t, from, to)
				if atFrom.id != kept || atTo.id != kept {
					t.Fatalf("callers got link %v at the dialer and %v at its peer; want the survivor %v at both", atFrom.id, atTo.id, kept)
				}
			})
		}
	}
}

// TestDuplicateLinksCrossDialWithThirdLinkAgree: the lower identity dials two
// links and the higher identity one; the higher identity settles its link, then
// the lower identity settles its first. The link each end hands its waiting
// callers is the one link both ends keep.
// note: the order of the swarm-apps-talk run in which node2 named a link node1
// closed at the same instant.
func TestDuplicateLinksCrossDialWithThirdLinkAgree(t *testing.T) {
	for i := 0; i < 4; i++ {
		lower, higher := newLinkPair(t)
		settled := lower.dial(t, higher)
		lower.dial(t, higher)
		// note: a caller waiting at the lower identity as the higher identity's
		// link arrives gets the survivor from deliverAtRisk.
		wl := lower.mod.linkPool.subscribe(func(l *Link, _ *string) bool { return l.RemoteIdentity().IsEqual(higher.id) }, false)
		own := higher.dial(t, lower)
		wh := higher.mod.linkPool.subscribe(func(l *Link, _ *string) bool { return l.RemoteIdentity().IsEqual(lower.id) }, false)

		higher.mod.linkPool.offerStrategyLink(own, nodesmod.StrategyBasic)
		lower.mod.linkPool.offerStrategyLink(settled, nodesmod.StrategyBasic)

		atLower, atHigher := awaitWatcher(t, wl), awaitWatcher(t, wh)
		kept := requireOneSharedLink(t, lower, higher)
		if atLower.id != kept || atHigher.id != kept {
			t.Fatalf("round %v: callers got link %v at the lower identity and %v at the higher; want the survivor %v at both", i, atLower.id, atHigher.id, kept)
		}
		lower.mod.linkPool.unsubscribe(wl)
		higher.mod.linkPool.unsubscribe(wh)
	}
}

// heldRouter records each query it routes and answers it with reply once
// release closes, so the query's session stays open until then.
type heldRouter struct {
	reply   string
	routed  chan *astral.InFlightQuery
	release chan struct{}
}

func (r *heldRouter) RouteQuery(_ *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	r.routed <- q
	go func() {
		<-r.release
		w.Write([]byte(r.reply))
		w.Close()
	}()
	return nopWriteCloser{}, nil
}

// migrateBetween is a migrate seam for from that migrates each session of the
// old link that accept takes to target, from as the initiator and to as the
// responder, over an in-memory signalling channel in place of
// nodes.migrate_session.
func migrateBetween(t *testing.T, from, to *linkEnd) func(astral.Nonce, *Link, func(*session) bool) {
	return func(old astral.Nonce, target *Link, accept func(*session) bool) {
		oldLink := from.mod.getLinkByID(old)
		if oldLink == nil {
			return
		}
		for _, s := range oldLink.GetMux().sessions.Select(func(_ astral.Nonce, s *session) bool { return accept(s) }) {
			peer, ok := to.mod.getSession(s.Nonce)
			peerTarget := to.find(target.id)
			if !ok || peerTarget == nil {
				t.Errorf("the peer holds no session %v or no link %v", s.Nonce, target.id)
				continue
			}
			toPeerR, toPeerW := io.Pipe()
			toLocalR, toLocalW := io.Pipe()
			ctx, cancel := astral.NewContext(nil).WithTimeout(effectTimeout)
			accepted := make(chan error, 1)
			go func() {
				accepted <- to.mod.acceptMigration(ctx, channel.New(channel.Join(toPeerR, toLocalW)), peer, peerTarget)
			}()
			if err := from.mod.initiateMigration(ctx, channel.New(channel.Join(toLocalR, toPeerW)), s, target); err != nil {
				t.Errorf("initiate the migration of %v: %v", s.Nonce, err)
			}
			if err := <-accepted; err != nil {
				t.Errorf("accept the migration of %v: %v", s.Nonce, err)
			}
			cancel()
		}
	}
}

// TestExcessCloseMovesYoungSessions: one end dials two links; a query opens
// on the first once it settled, and its session is young. The second link
// settles with the lower id, so the first is excess. The young session moves
// to the survivor, and the query completes there with no reset.
func TestExcessCloseMovesYoungSessions(t *testing.T) {
	const rounds = 16
	for round := 0; round < rounds; round++ {
		lower, higher := newLinkPair(t)
		router := &heldRouter{reply: "answer", routed: make(chan *astral.InFlightQuery, 1), release: make(chan struct{})}
		lower.mod.node = &routingNode{identityNode: identityNode{id: lower.id}, router: router}
		lower.mod.migrate = migrateBetween(t, lower, higher)

		first := lower.strategyLink(t, higher)
		second := lower.dial(t, higher)
		if second.id > first.id {
			continue
		}

		// note: over the first link alone, as the caller that was handed it.
		ctx, cancel := astral.NewContext(nil).WithIdentity(higher.id).IncludeZone(astral.ZoneNetwork).WithTimeout(effectTimeout)
		defer cancel()
		q := astral.Launch(&astral.Query{Nonce: astral.NewNonce(), Caller: higher.id, Target: lower.id, QueryString: "app.op"})
		pr, pw := io.Pipe()
		if _, err := higher.find(first.id).GetMux().RouteQuery(ctx, q, pw); err != nil {
			t.Fatalf("RouteQuery over the first link: %v", err)
		}
		select {
		case <-router.routed:
		case <-time.After(effectTimeout):
			t.Fatal("the query never reached the settling end")
		}

		lower.mod.linkPool.offerStrategyLink(second, nodesmod.StrategyBasic)
		if kept := requireOneSharedLink(t, lower, higher); kept != second.id {
			t.Fatalf("both ends kept link %v; want the second link %v", kept, second.id)
		}
		requireExcess(t, first, higher.find(first.id))

		close(router.release)
		answer := make(chan error, 1)
		var got []byte
		go func() {
			var err error
			got, err = io.ReadAll(pr)
			answer <- err
		}()
		select {
		case err := <-answer:
			if err != nil || string(got) != "answer" {
				t.Fatalf("caller read %q, %v; want %q and no reset", got, err, "answer")
			}
		case <-time.After(effectTimeout):
			t.Fatal("the answer never reached the caller")
		}
		return
	}
	t.Fatalf("no round of %v dialed a second link with the lower id", rounds)
}
