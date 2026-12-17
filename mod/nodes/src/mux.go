package nodes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync/atomic"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/nodes"
	"github.com/astralp2p/astrald/mod/nodes/frames"
)

// Mux multiplexes many query sessions over one link channel, dispatching inbound frames and tracking per-session state.
type Mux struct {
	mod *Module
	ch  *channel.Channel

	linkID         astral.Nonce
	currentLink    func() *Link
	onBytes        func(int)
	onPong         func(astral.Nonce) (time.Duration, error)
	localIdentity  *astral.Identity
	remoteIdentity *astral.Identity

	// onSilentTimeout, when set, runs when a query's deadline passes with no Response; it must not block.
	onSilentTimeout func()

	sessions sig.Map[astral.Nonce, *session]

	// done closes when the link of this mux dies; nil, which never closes, for a mux with no link.
	done <-chan struct{}
	// relayResets holds, per nonce, the cancel that the caller's Reset runs
	// while the relayed query waits in admitRelay (watchRelayReset).
	relayResets sig.Map[astral.Nonce, context.CancelFunc]

	router     astral.Router
	routerSet  chan struct{}
	routerOnce atomic.Bool
}

func newMux(
	mod *Module,
	ch *channel.Channel,
	localIdentity *astral.Identity,
	remoteIdentity *astral.Identity,
	onBytes func(int),
	onPong func(astral.Nonce) (time.Duration, error),
) *Mux {
	m := &Mux{
		mod:            mod,
		ch:             ch,
		onBytes:        onBytes,
		onPong:         onPong,
		localIdentity:  localIdentity,
		remoteIdentity: remoteIdentity,
		routerSet:      make(chan struct{}),
	}
	return m
}

func (m *Mux) LocalIdentity() *astral.Identity {
	return m.localIdentity
}

func (m *Mux) RemoteIdentity() *astral.Identity {
	return m.remoteIdentity
}

func (m *Mux) SendMigrateFrame(nonce astral.Nonce) error {
	return m.ch.Send(&frames.Migrate{Nonce: nonce})
}

// SetRouter installs the router once; subsequent calls are ignored. Unblocks waitRouter.
func (m *Mux) SetRouter(r astral.Router) {
	if !m.routerOnce.CompareAndSwap(false, true) {
		return
	}
	m.router = r
	close(m.routerSet)
}

// RouteQuery opens a session and sends a query (or relay query) frame, then blocks for the peer's routing result or ctx cancellation; on accept it pumps the session into w.
func (m *Mux) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (_ io.WriteCloser, err error) {
	// why target too: a bare Query frame names no target, so the peer delivers
	// it to itself; a query for anyone other than the linked node must carry
	// its target in a RelayQuery, even when this node is the caller.
	relayed := !q.Caller.IsEqual(ctx.Identity()) || !q.Target.IsEqual(m.RemoteIdentity())

	// why: handleResponse accepts a Response for a session whose remote is not
	// the linked node only when the session names the link's remote as source.
	var sourceID *astral.Identity
	if relayed {
		sourceID = m.RemoteIdentity()
	}

	// why: the Query frame prefixes the query string with a 16-bit length;
	// a longer string would wrap and route a different query on the peer.
	if len(q.QueryString) > math.MaxUint16 {
		return query.RejectWithCode(astral.CodeInvalidQuery)
	}

	conn, ok := m.createSession(q.Nonce, q.Target, sourceID, q.QueryString.String(), true, 0)
	if !ok {
		return query.RouteNotFound()
	}

	queryFrame := frames.Query{
		Nonce:  q.Nonce,
		Query:  astral.String16(q.QueryString),
		Buffer: astral.Uint32(defaultBufferSize),
	}

	var frame frames.Frame = &queryFrame
	if relayed {
		frame = &frames.RelayQuery{
			CallerID: q.Caller,
			TargetID: q.Target,
			Query:    queryFrame,
		}
	}

	if err := m.ch.Send(frame); err != nil {
		conn.Close()
		return nil, unavailable()
	}

	select {
	case errCode := <-conn.routingResult:
		if errCode != frames.CodeAccepted {
			// the peer did not accept; it may never send a Reset (relay
			// refusal), so drop the session here without emitting one ourselves.
			if writer, ok := conn.getWriter().(*muxSessionWriter); ok {
				writer.PeerClose()
			}
			conn.Close()
			return nil, routingError(errCode)
		}

		go func() {
			io.Copy(w, conn)
			w.Close()
		}()

		return conn, nil

	case <-ctx.Done():
		conn.Close()
		// why only the deadline: a caller that cancels says nothing about the
		// link, while a deadline with no Response is the earliest sign of a
		// dead one.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && m.onSilentTimeout != nil {
			m.onSilentTimeout()
		}
		return nil, ctx.Err()
	}
}

// unavailable is the error for a next hop that could not be reached.
func unavailable() error {
	return astral.NewErrRejected(astral.CodeUnavailable)
}

// routingError is the error a Response code other than CodeAccepted stands
// for on the caller's side.
func routingError(code uint8) error {
	if code == frames.CodeNoRoute {
		return astral.NewErrRouteNotFound()
	}
	return astral.NewErrRejected(code)
}

// linkCode is the Response code that answers a router error over the link.
func linkCode(err error) uint8 {
	var reject *astral.ErrRejected
	switch {
	case errors.As(err, &reject):
		// why: a provider's own 255 would read as "no route here".
		if reject.Code == frames.CodeNoRoute {
			return frames.CodeRejected
		}
		return reject.Code
	case errors.Is(err, &astral.ErrRouteNotFound{}):
		return frames.CodeNoRoute
	case errors.Is(err, context.DeadlineExceeded):
		return astral.CodeTimeout
	default:
		return astral.CodeUnavailable
	}
}

// Handle dispatches one inbound frame; query frames are handled in their own goroutine, the rest inline on the read loop.
// note: a frame the read loop answers goes out through sendAside, so the read loop never waits on a write.
func (m *Mux) Handle(obj astral.Object) error {
	frame, ok := obj.(frames.Frame)
	if !ok {
		return fmt.Errorf("unknown object type: %v", obj.ObjectType())
	}
	switch f := frame.(type) {
	case *frames.Query:
		go m.handleQuery(f)
	case *frames.RelayQuery:
		// why the watch on the read loop: a Reset that follows the frame must find the wait.
		reset, unwatch := m.watchRelayReset(f.Query.Nonce)
		go m.handleRelayQuery(f, reset, unwatch)
	case *frames.Response:
		m.handleResponse(f)
	case *frames.Ping:
		m.handlePing(f)
	case *frames.Data:
		m.handleData(f)
	case *frames.Reset:
		m.handleReset(f)
	case *frames.Read:
		m.handleRead(f)
	case *frames.Migrate:
		m.handleMigrate(f)
	case *frames.Close:
		// why an error: the read loop closes the link on it and keeps it as the link's cause of death.
		return &nodes.ErrPeerClosed{Reason: f.Reason.Known()}
	default:
		return fmt.Errorf("unhandled frame type: %T", frame)
	}
	return nil
}

func (m *Mux) handleQuery(f *frames.Query) {
	m.handleInboundQuery(f.Nonce, m.RemoteIdentity(), m.LocalIdentity(), nil, f.Query.String(), int(f.Buffer))
}

// handleRelayQuery admits a relayed query and delivers it; reset closes at the
// caller's Reset during the admission, and unwatch ends that watch.
func (m *Mux) handleRelayQuery(relayQuery *frames.RelayQuery, reset <-chan struct{}, unwatch func()) error {
	admitted := relayQuery.CallerID.IsEqual(m.RemoteIdentity()) || m.admitRelay(relayQuery.CallerID, reset)
	unwatch()
	if !admitted {
		_ = m.ch.Send(&frames.Response{Nonce: relayQuery.Query.Nonce, ErrCode: frames.CodeRejected})
		return nil
	}

	// why: an admitted relay delivers the query as its relayed caller; the relay
	// issued that caller its hosted_app contract (admitRelay).
	// note: no node relays as the user, whatever its powers, so a
	// relayed query whose caller is the user is answered CodeRejected above.
	m.handleInboundQuery(
		relayQuery.Query.Nonce,
		relayQuery.CallerID,
		relayQuery.TargetID,
		m.RemoteIdentity(),
		relayQuery.Query.Query.String(),
		int(relayQuery.Query.Buffer),
	)

	return nil
}

// admitRelay reports whether this node delivers a query the remote node relays
// for caller, and logs a refusal.
// why the wait: an app that registers on a sibling and calls at once reaches
// this node before its hosted_app contract, which arrives by swarm-state sync, so a
// member's relay waits up to relayGrace for a newly indexed contract before
// the refusal (D205, e2e app-contract-late-sibling).
// note: a relayer that is not a swarm member is refused at once and never waits.
// note: the wait ends early when the link closes or reset closes.
// note: the wait runs in the query's own goroutine (Handle), never on the read loop.
func (m *Mux) admitRelay(caller *astral.Identity, reset <-chan struct{}) bool {
	relayer := m.RemoteIdentity()
	// why: a former member's hosted_app contract stays indexed, so a claimed node checks membership first.
	if m.mod.User != nil && m.mod.User.Identity() != nil && !m.mod.User.IsSwarmMember(relayer) {
		m.mod.log.Logv(1, "refused relay from %v for %v: not a swarm member", relayer, caller)
		return false
	}

	ctx := astral.NewContext(nil).WithIdentity(m.mod.node.Identity())
	grace := func() time.Duration { return m.mod.relayGrace(relayer, caller) }
	waited, err := m.mod.authorizeWithin(grace, m.done, reset, func() bool {
		contracts, err := m.mod.Auth.SignedContracts().
			WithIssuer(relayer).
			WithSubject(caller).
			WithAction(&apphost.HostedAppAction{}).
			Find(ctx)
		return err == nil && len(contracts) > 0
	})
	if err != nil {
		m.mod.log.Logv(1, "refused relay from %v for %v: %v", relayer, caller, err)
		return false
	}
	if waited > 0 {
		m.mod.log.Logv(2, "admitted relay from %v for %v after %v waiting for its hosted_app contract", relayer, caller, waited)
	}
	return true
}

func (m *Mux) handleInboundQuery(linkNonce astral.Nonce, caller, target, relayID *astral.Identity, queryStr string, initBuffer int) {
	conn, ok := m.createSession(linkNonce, caller, relayID, queryStr, false, initBuffer)
	if !ok {
		return
	}

	ctx := astral.NewContext(nil).WithIdentity(m.mod.node.Identity())

	router, err := m.waitRouter(ctx)
	if err != nil {
		// why the response precedes the close: closing emits a Reset, and the
		// peer handles frames in arrival order — a Reset first deletes the
		// session the Response needs, and the verdict is dropped.
		// why unavailable: the node exists but cannot route yet.
		m.ch.Send(&frames.Response{Nonce: linkNonce, ErrCode: astral.CodeUnavailable})
		conn.Close()
		return
	}

	q := astral.Launch(&astral.Query{
		Nonce:       linkNonce,
		Caller:      caller,
		Target:      target,
		QueryString: astral.String32(queryStr),
	})

	q.Extra.Set("origin", astral.OriginNetwork)
	w, err := router.RouteQuery(ctx, q, conn)
	if err != nil {
		// why the response precedes the close: see waitRouter above. This is
		// the path every origin refusal on a linked node takes, and with the
		// order reversed the caller waits out its own deadline and reads the
		// refusal as a timeout.
		m.ch.Send(&frames.Response{Nonce: linkNonce, ErrCode: astral.Uint8(linkCode(err))})
		conn.Close()
		return
	}

	conn.setState(stateOpen)
	m.ch.Send(&frames.Response{Nonce: linkNonce, ErrCode: frames.CodeAccepted, Buffer: astral.Uint32(defaultBufferSize)})
	conn.Open()

	go func() {
		io.Copy(w, conn)
		w.Close()
	}()
}

func (m *Mux) handleResponse(f *frames.Response) {
	conn, ok := m.sessions.Get(f.Nonce)
	if !ok {
		return
	}

	if conn.SourceIdentity != nil && !conn.SourceIdentity.IsEqual(m.RemoteIdentity()) {
		return
	}

	if conn.SourceIdentity == nil && !conn.RemoteIdentity.IsEqual(m.RemoteIdentity()) {
		return
	}

	if f.ErrCode != 0 {
		if !conn.swapState(stateRouting, stateClosed) {
			return
		}
		conn.routingResult <- uint8(f.ErrCode)
		return
	}

	if !conn.swapState(stateRouting, stateOpen) {
		return
	}

	if writer, ok := conn.getWriter().(*muxSessionWriter); ok {
		writer.Grow(int(f.Buffer))
	}
	conn.Open()

	conn.routingResult <- 0
}

func (m *Mux) handleData(f *frames.Data) {
	session, ok := m.sessions.Get(f.Nonce)
	if !ok {
		m.sendAside(&frames.Reset{Nonce: f.Nonce})
		return
	}

	switch session.getState() {
	case stateOpen, stateMigrating:
	default:
		m.mod.log.Errorv(1, "received data frame from %v in state %v", m.RemoteIdentity(), session.getState())
		m.sendAside(&frames.Reset{Nonce: f.Nonce})
		return
	}

	if m.onBytes != nil {
		m.onBytes(len(f.Payload))
	}

	reader, ok := session.getReader().(*muxSessionReader)
	if !ok {
		m.mod.log.Errorv(1, "received data frame from %v on non-mux session", m.RemoteIdentity())
		return
	}

	if err := reader.Push(f.Payload); err != nil {
		m.mod.log.Errorv(1, "failed to push read frame: %v", err)
		// why inline: a chunk that follows the dropped one must not land; the goroutine only sends the Reset.
		reader.Close()
		// why a goroutine: the close sends the session's Reset, and the read loop never waits on a write (sendAside).
		go session.Close()
		return
	}
}

func (m *Mux) handleRead(f *frames.Read) {
	session, ok := m.sessions.Get(f.Nonce)
	if !ok {
		m.sendAside(&frames.Reset{Nonce: f.Nonce})
		return
	}
	// why: a migrating writer already holds the new link's buffer, whose credit is
	// the peer's advertised buffer (SessionMigrator.Resume); credit the peer returns
	// for the old link's buffer would let the writer overflow the peer's new input buffer.
	if session.getState() == stateMigrating {
		return
	}

	writer, ok := session.getWriter().(*muxSessionWriter)
	if ok {
		writer.Grow(int(f.Len))
	}
}

func (m *Mux) handleReset(f *frames.Reset) {
	session, ok := m.sessions.Get(f.Nonce)
	if !ok {
		// note: a relayed query that waits in admitRelay has no session yet.
		if cancel, ok := m.relayResets.Get(f.Nonce); ok {
			cancel()
		}
		return
	}

	if w, ok := session.getWriter().(*muxSessionWriter); ok {
		w.PeerClose()
	}

	session.Close()
}

func (m *Mux) handlePing(f *frames.Ping) {
	if f.Pong {
		rtt, err := m.onPong(f.Nonce)
		if err != nil {
			m.mod.log.Errorv(1, "invalid pong nonce from %v", m.RemoteIdentity())
		} else if m.mod.config.LogPings {
			m.mod.log.Logv(1, "ping with %v: %v", m.RemoteIdentity(), rtt)
		}
		return
	}

	m.sendAside(&frames.Ping{
		Nonce: f.Nonce,
		Pong:  true,
	})
}

// sendAside sends f, an answer of the read loop, from a goroutine of its own.
// why: a transport with a bounded send window, such as kcp, takes no write
// while its peer reads nothing. A read loop that waits for a write stops
// reading for its peer, and two such ends wait on each other until the write
// watchdog closes the link at both (e2e swarm-apps-talk, kcp phase).
func (m *Mux) sendAside(f frames.Frame) {
	go m.ch.Send(f)
}

func (m *Mux) handleMigrate(f *frames.Migrate) {
	sess, ok := m.sessions.Get(f.Nonce)
	if !ok {
		return
	}

	if sess.getState() != stateMigrating {
		return
	}

	reader, ok := sess.getReader().(*muxSessionReader)
	if !ok {
		m.mod.log.Errorv(1, "received migrate frame on non-mux session")
		return
	}

	reader.Advance()
}

// watchRelayReset starts a watch for the caller's Reset of the relayed query
// nonce. The returned channel closes at that Reset, and unwatch ends the watch.
// why only the watcher deletes: handleReset only cancels, so the entry of a
// nonce stays the watch of the frame that set it until its own unwatch.
// note: a nonce already watched gets a nil channel, which never closes; its
// wait still ends at the grace or when the link closes.
func (m *Mux) watchRelayReset(nonce astral.Nonce) (reset <-chan struct{}, unwatch func()) {
	ctx, cancel := context.WithCancel(context.Background())
	if _, ok := m.relayResets.Set(nonce, cancel); !ok {
		cancel()
		return nil, func() {}
	}
	return ctx.Done(), func() {
		m.relayResets.Delete(nonce)
		cancel()
	}
}

// waitRouter blocks until the mux has a router or ctx is cancelled.
func (m *Mux) waitRouter(ctx *astral.Context) (astral.Router, error) {
	select {
	case <-m.routerSet:
		return m.router, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
