package nodes

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	apinodes "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/mod/nodes"
)

// routingFixture is a nodes module on nodeID that routes queries: a link pool
// with no link strategies, so a link to an app is never produced, and an
// endpoint DB without endpoints.
type routingFixture struct {
	mod    *Module
	nodeID *astral.Identity
}

func newRoutingFixture(t *testing.T) *routingFixture {
	t.Helper()
	nodeID := astral.GenerateIdentity()
	f := &routingFixture{
		nodeID: nodeID,
		mod: &Module{
			node: &identityNode{id: nodeID},
			log:  log.New(nodeID),
			ctx:  astral.NewContext(nil),
			db:   testEndpointDB(t),
		},
	}
	// note: the pool is never closed; its links are bare muxes whose pipes the test closes.
	f.mod.linkPool = NewLinkPool(f.mod)
	return f
}

// routedQuery is one query a host's router received over a link.
type routedQuery struct {
	caller, target *astral.Identity
}

// hostRouter is the router of a host node: it records each query it receives
// for an app it hosts and answers it with reply.
type hostRouter struct {
	reply  string
	mu     sync.Mutex
	routed []routedQuery
}

func (r *hostRouter) RouteQuery(_ *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	r.record(q)
	go func() {
		w.Write([]byte(r.reply))
		w.Close()
	}()
	return nopWriteCloser{}, nil
}

func (r *hostRouter) record(q *astral.InFlightQuery) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.routed = append(r.routed, routedQuery{caller: q.Caller, target: q.Target})
}

func (r *hostRouter) received() []routedQuery {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]routedQuery(nil), r.routed...)
}

// link adds a live link from the fixture's node to host, whose end of the
// link hands every query to router. It returns that end.
func (f *routingFixture) link(t *testing.T, host *astral.Identity, router astral.Router) *Mux {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() {
		a.Close()
		b.Close()
	})
	local := testMux(t, a, f.nodeID, host)
	remote := testMux(t, b, host, f.nodeID)
	remote.SetRouter(router)
	link := &Link{id: astral.NewNonce(), conn: &identityConn{remote: host}, mux: local}
	if err := f.mod.linkPool.links.Add(link); err != nil {
		t.Fatalf("add link: %v", err)
	}
	return remote
}

// routeResult is what the caller of one routed query got.
type routeResult struct {
	answer string        // what the caller read
	err    error         // the routing error, or the answer's timeout
	took   time.Duration // how long RouteQuery took
}

func networkCtx() *astral.Context {
	return astral.NewContext(nil).IncludeZone(astral.ZoneNetwork)
}

func relayContractOf(issuer, subject *astral.Identity) *auth.SignedContract {
	return &auth.SignedContract{Contract: &auth.Contract{
		Issuer:  issuer,
		Subject: subject,
		Permits: []*auth.Permit{{Action: astral.String8(apinodes.RelayForAction{}.ObjectType())}},
	}}
}

// retrievalProbe replaces the module's link retrieval (Module.retrieve): it
// records the target and the context deadline of each retrieval and answers it
// with err after hold, or when the retrieval's context ends.
type retrievalProbe struct {
	hold time.Duration
	err  error

	mu        sync.Mutex
	targets   []*astral.Identity
	deadlines []time.Time
}

func (p *retrievalProbe) retrieve(ctx *astral.Context, target *astral.Identity) <-chan LinkResult {
	deadline, _ := ctx.Deadline()
	p.mu.Lock()
	p.targets = append(p.targets, target)
	p.deadlines = append(p.deadlines, deadline)
	p.mu.Unlock()
	err := p.err
	if err == nil {
		err = errors.New("no endpoint answered")
	}
	result := make(chan LinkResult, 1)
	go func() {
		select {
		case <-time.After(p.hold):
			result <- LinkResult{Err: err}
		case <-ctx.Done():
			result <- LinkResult{Err: ctx.Err()}
		}
	}()
	return result
}

// retrieved returns the identities a link was retrieved to.
func (p *retrievalProbe) retrieved() []*astral.Identity {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]*astral.Identity(nil), p.targets...)
}

// retrievedFor reports whether a link was retrieved to id.
func (p *retrievalProbe) retrievedFor(id *astral.Identity) bool {
	for _, target := range p.retrieved() {
		if target.IsEqual(id) {
			return true
		}
	}
	return false
}

// probe installs a retrievalProbe on the fixture's module.
func (f *routingFixture) probe(hold time.Duration) *retrievalProbe {
	p := &retrievalProbe{hold: hold}
	f.mod.retrieve = p.retrieve
	return p
}

// routeVia routes one query from the fixture's node to target with relays in
// q.Extra, under ctx.
func (f *routingFixture) routeVia(ctx *astral.Context, target *astral.Identity, relays ...*astral.Identity) routeResult {
	return f.routeFrom(ctx, f.nodeID, target, relays...)
}

// routeFrom routes one query of caller to target with relays in q.Extra, under
// ctx.
func (f *routingFixture) routeFrom(ctx *astral.Context, caller, target *astral.Identity, relays ...*astral.Identity) (r routeResult) {
	q := astral.Launch(&astral.Query{
		Nonce:       astral.NewNonce(),
		Caller:      caller,
		Target:      target,
		QueryString: "app.op",
	})
	if len(relays) > 0 {
		q.Extra.Set(nodes.ExtraRelayVia, relays)
	}

	pr, pw := io.Pipe()
	start := time.Now()
	_, r.err = f.mod.RouteQuery(ctx, q, pw)
	r.took = time.Since(start)
	if r.err != nil {
		return r
	}

	answer := make(chan string, 1)
	go func() {
		buf, _ := io.ReadAll(pr)
		answer <- string(buf)
	}()
	select {
	case r.answer = <-answer:
	case <-time.After(effectTimeout):
		r.err = errors.New("the answer never reached the caller")
	}
	return r
}

func (f *routingFixture) callerCtx() (*astral.Context, context.CancelFunc) {
	return networkCtx().WithIdentity(f.nodeID).WithTimeout(effectTimeout)
}

// routeBudget is the longest an immediate answer or a routed query may take;
// a link retrieval takes far longer.
const routeBudget = 200 * time.Millisecond

// An app target holds stale endpoints, so retrieving a link to it blocks for
// 60 s. q.Extra lists a linked relay: the query routes through the relay in
// under 200 ms and no link is retrieved to the app.
// Covers RC-C acceptance criterion 1.
func TestRouteQueryRelaysFirstSkipsStaleRetrieve(t *testing.T) {
	f := newRoutingFixture(t)
	app, relay := astral.GenerateIdentity(), astral.GenerateIdentity()
	if err := f.mod.db.AddEndpoint(app, "tor", "stale.onion:80", nil); err != nil {
		t.Fatalf("add the stale endpoint: %v", err)
	}
	router := &hostRouter{reply: "hello"}
	f.link(t, relay, router)
	retrieval := f.probe(60 * time.Second)

	ctx, cancel := f.callerCtx()
	defer cancel()
	r := f.routeVia(ctx, app, relay)

	if r.err != nil {
		t.Fatalf("the query answered %v; want it routed through the relay", r.err)
	}
	if r.answer != "hello" {
		t.Fatalf("caller read %q; want the app's answer", r.answer)
	}
	if r.took >= routeBudget {
		t.Fatalf("the query took %v; want under %v", r.took, routeBudget)
	}
	if routed := router.received(); len(routed) != 1 || !routed[0].target.IsEqual(app) {
		t.Fatalf("the relay routed %v; want one query to the app", routed)
	}
	if retrieval.retrievedFor(app) {
		t.Fatal("a link was retrieved to the app; want the relay tried first")
	}
}

// An app target holds no endpoints, so retrieving a link to it fails at once.
// q.Extra lists a linked relay: the query reaches the relay in under 200 ms and
// no link is retrieved to the app.
// Covers RC-C acceptance criterion 2.
func TestRouteQueryRelaysFirstNoEndpoints(t *testing.T) {
	f := newRoutingFixture(t)
	app, relay := astral.GenerateIdentity(), astral.GenerateIdentity()
	router := &hostRouter{reply: "hello"}
	f.link(t, relay, router)
	retrieval := f.probe(0)

	ctx, cancel := f.callerCtx()
	defer cancel()
	r := f.routeVia(ctx, app, relay)

	if r.err != nil || r.answer != "hello" {
		t.Fatalf("the query answered %q, %v; want the app's answer through the relay", r.answer, r.err)
	}
	if r.took >= routeBudget {
		t.Fatalf("the query took %v; want under %v", r.took, routeBudget)
	}
	if len(router.received()) != 1 {
		t.Fatalf("the relay routed %d queries; want 1", len(router.received()))
	}
	if retrieval.retrievedFor(app) {
		t.Fatal("a link was retrieved to the app; want the relay tried first")
	}
}

// A link to the target exists and q.Extra lists a relay: the link routes the
// query; the relay and the retrieval are untouched.
// Covers RC-C acceptance criterion 4.
func TestRouteQueryExistingLinkBeatsRelays(t *testing.T) {
	f := newRoutingFixture(t)
	app, relay := astral.GenerateIdentity(), astral.GenerateIdentity()
	direct, viaRelay := &hostRouter{reply: "direct"}, &hostRouter{reply: "relayed"}
	f.link(t, app, direct)
	f.link(t, relay, viaRelay)
	retrieval := f.probe(0)

	ctx, cancel := f.callerCtx()
	defer cancel()
	r := f.routeVia(ctx, app, relay)

	if r.err != nil || r.answer != "direct" {
		t.Fatalf("the query answered %q, %v; want the answer over the existing link", r.answer, r.err)
	}
	if n := len(viaRelay.received()); n != 0 {
		t.Fatalf("the relay routed %d queries; want 0", n)
	}
	if got := retrieval.retrieved(); len(got) != 0 {
		t.Fatalf("links were retrieved to %v; want none", got)
	}
}

// Every relay in q.Extra fails: the answer is the first refusal, else
// unavailable, else route not found, and no link is retrieved to the target
// afterwards.
// Covers RC-C acceptance criterion 5.
func TestRouteQueryAllRelaysFailAnswers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(t *testing.T, f *routingFixture, relays []*astral.Identity)
		assert func(t *testing.T, err error)
	}{
		{
			name: "a refusal outranks an unreachable relay",
			setup: func(t *testing.T, f *routingFixture, relays []*astral.Identity) {
				// relays[0] is not linked, and retrieval to it fails.
				f.link(t, relays[1], &failingRouter{err: rejectedWith(5)})
				f.link(t, relays[2], &failingRouter{err: rejectedWith(6)})
			},
			assert: func(t *testing.T, err error) { assertRejectedWith(t, err, 5) },
		},
		{
			name: "unreachable relays answer unavailable",
			setup: func(t *testing.T, f *routingFixture, relays []*astral.Identity) {
				f.link(t, relays[1], &failingRouter{err: routeNotFound()})
			},
			assert: func(t *testing.T, err error) { assertRejectedWith(t, err, astral.CodeUnavailable) },
		},
		{
			name: "relays with no route answer route not found",
			setup: func(t *testing.T, f *routingFixture, relays []*astral.Identity) {
				for _, relay := range relays {
					f.link(t, relay, &failingRouter{err: routeNotFound()})
				}
			},
			assert: func(t *testing.T, err error) { assertRouteNotFound(t, err) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRoutingFixture(t)
			app := astral.GenerateIdentity()
			relays := newRelays(3)
			tc.setup(t, f, relays)
			retrieval := f.probe(0)

			ctx, cancel := f.callerCtx()
			defer cancel()
			r := f.routeVia(ctx, app, relays...)

			tc.assert(t, r.err)
			if retrieval.retrievedFor(app) {
				t.Fatal("a link was retrieved to the app after the relays failed; want no fallback")
			}
		})
	}
}

// The caller's context ends while the query waits for a relay link: routing
// answers the context's error and tries no later relay.
// Covers RC-C acceptance criterion 5.
func TestRouteQueryRelaysFirstCancelledCallerReturnsTheContextError(t *testing.T) {
	f := newRoutingFixture(t)
	app := astral.GenerateIdentity()
	relays := newRelays(2)
	f.link(t, relays[1], &hostRouter{reply: "late"})
	retrieval := f.probe(time.Hour)

	ctx, cancelCaller := networkCtx().WithIdentity(f.nodeID).WithCancel()
	defer cancelCaller()
	go func() {
		for len(retrieval.retrieved()) == 0 {
			time.Sleep(time.Millisecond)
		}
		cancelCaller()
	}()

	r := f.routeVia(ctx, app, relays...)

	if !errors.Is(r.err, context.Canceled) {
		t.Fatalf("routing answered %v; want the context's error", r.err)
	}
	if got := retrieval.retrieved(); len(got) != 1 || !got[0].IsEqual(relays[0]) {
		t.Fatalf("links were retrieved to %v; want the first relay only", got)
	}
}

// On the relays-first path, linking to a relay runs under a reach context of
// its own: it ends at the caller's deadline when that is sooner than the reach
// budget, else the reach budget after it starts.
// Covers RC-C acceptance criterion 6.
func TestRouteQueryRelayReachCtxDeadline(t *testing.T) {
	t.Run("derived from the caller's deadline", func(t *testing.T) {
		f := newRoutingFixture(t)
		app, relay := astral.GenerateIdentity(), astral.GenerateIdentity()
		retrieval := f.probe(0)

		ctx, cancel := networkCtx().WithIdentity(f.nodeID).WithTimeout(7 * time.Second)
		defer cancel()
		callerDeadline, _ := ctx.Deadline()
		f.routeVia(ctx, app, relay)

		retrieval.mu.Lock()
		defer retrieval.mu.Unlock()
		if len(retrieval.deadlines) != 1 || !retrieval.targets[0].IsEqual(relay) {
			t.Fatalf("links were retrieved to %v; want the relay once", retrieval.targets)
		}
		if got := retrieval.deadlines[0]; got.IsZero() || !got.Equal(callerDeadline) {
			t.Fatalf("the reach context ends at %v; want the caller's deadline %v", got, callerDeadline)
		}
	})

	t.Run("the reach budget without a caller deadline", func(t *testing.T) {
		f := newRoutingFixture(t)
		app, relay := astral.GenerateIdentity(), astral.GenerateIdentity()
		retrieval := f.probe(0)

		ctx, cancel := networkCtx().WithIdentity(f.nodeID).WithCancel()
		defer cancel()
		start := time.Now()
		f.routeVia(ctx, app, relay)

		retrieval.mu.Lock()
		defer retrieval.mu.Unlock()
		if len(retrieval.deadlines) != 1 {
			t.Fatalf("%d links were retrieved; want 1", len(retrieval.deadlines))
		}
		got := retrieval.deadlines[0]
		if got.Before(start.Add(relayReachTimeout)) || got.After(time.Now().Add(relayReachTimeout)) {
			t.Fatalf("the reach context ends at %v; want %v after the query started", got, relayReachTimeout)
		}
	})

	t.Run("the target is never its own relay", func(t *testing.T) {
		f := newRoutingFixture(t)
		app := astral.GenerateIdentity()
		retrieval := f.probe(0)

		ctx, cancel := f.callerCtx()
		defer cancel()
		r := f.routeVia(ctx, app, app)

		assertRouteNotFound(t, r.err)
		if got := retrieval.retrieved(); len(got) != 0 {
			t.Fatalf("links were retrieved to %v; want none", got)
		}
	})
}
