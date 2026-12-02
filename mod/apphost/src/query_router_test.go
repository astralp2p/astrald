package apphost

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/apps"
)

// queryRouterResult is what Module.RouteQuery returned.
type queryRouterResult struct {
	conn io.WriteCloser
	err  error
}

// queryRouterRoute runs mod.RouteQuery for q in the background and returns its result channel.
func queryRouterRoute(mod *Module, q *astral.InFlightQuery) <-chan queryRouterResult {
	done := make(chan queryRouterResult, 1)
	go func() {
		ctx, cancel := astral.NewContext(nil).WithTimeout(5 * time.Second)
		defer cancel()

		conn, err := mod.RouteQuery(ctx, q, &nopWriteCloser{})
		done <- queryRouterResult{conn: conn, err: err}
	}()
	return done
}

// queryRouterWait returns the result of a routing started by queryRouterRoute.
func queryRouterWait(t *testing.T, done <-chan queryRouterResult) queryRouterResult {
	t.Helper()

	select {
	case r := <-done:
		if r.conn != nil {
			t.Cleanup(func() { r.conn.Close() })
		}
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("routing did not end")
		return queryRouterResult{}
	}
}

// queryRouterIPCApp registers an IPC app with a module and answers its first query with answer.
func queryRouterIPCApp(t *testing.T, answer func(*apps.PendingQuery)) (*Module, *IPCHandler) {
	t.Helper()

	mod := &Module{log: log.New(nil)}
	handler, queries := ipcTestApp(t)
	if err := mod.ipcHandlers.Add(handler); err != nil {
		t.Fatalf("add handler: %v", err)
	}

	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		select {
		case p := <-queries:
			answer(p)
		case <-stop:
		}
	}()

	return mod, handler
}

// queryRouterServiceApp registers the service handler of an inbound test rig for a fresh identity.
func queryRouterServiceApp(t *testing.T) *inboundTestRig {
	t.Helper()

	rig := newInboundTestRig(t)
	t.Cleanup(func() { rig.clientCxn.Close() })
	rig.handler.Identity = astral.GenerateIdentity()
	if err := rig.mod.serviceHandlers.Add(rig.handler); err != nil {
		t.Fatalf("add handler: %v", err)
	}

	return rig
}

// queryRouterIncoming reads the IncomingQueryMsg the rig's app receives and returns the query waiting for its answer.
func queryRouterIncoming(t *testing.T, rig *inboundTestRig) *pendingInboundQuery {
	t.Helper()

	if err := rig.clientCxn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}
	obj, err := rig.clientCh.Receive()
	if err != nil {
		t.Fatalf("the app read no notification: %v", err)
	}
	msg, ok := obj.(*apphost.IncomingQueryMsg)
	if !ok {
		t.Fatalf("the app read %T, want IncomingQueryMsg", obj)
	}
	pending, ok := rig.mod.pendingInboundQueries.Get(msg.QueryID)
	if !ok {
		t.Fatal("the notified query is not pending")
	}

	return pending
}

// TestModuleRouteQueryIPCAccepted: a query the IPC app acks is routed to the app.
func TestModuleRouteQueryIPCAccepted(t *testing.T) {
	accepted := make(chan io.Closer, 1)
	mod, handler := queryRouterIPCApp(t, func(p *apps.PendingQuery) { accepted <- p.Accept() })

	r := queryRouterWait(t, queryRouterRoute(mod, ipcTestQuery(handler.Identity)))
	if r.err != nil || r.conn == nil {
		t.Fatalf("route: %v, %v; want a conn", r.conn, r.err)
	}

	select {
	case app := <-accepted:
		app.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("the app accepted no query")
	}
}

// TestModuleRouteQueryIPCRejected: an IPC app's reject code reaches the caller and the handler stays registered.
func TestModuleRouteQueryIPCRejected(t *testing.T) {
	mod, handler := queryRouterIPCApp(t, func(p *apps.PendingQuery) { p.RejectWithCode(5) })

	r := queryRouterWait(t, queryRouterRoute(mod, ipcTestQuery(handler.Identity)))

	var rejected *astral.ErrRejected
	if !errors.As(r.err, &rejected) || rejected.Code != 5 {
		t.Fatalf("route: %v; want rejected with code 5", r.err)
	}
	if !mod.ipcHandlers.Contains(handler) {
		t.Fatal("a rejecting handler was removed")
	}
}

// TestModuleRouteQueryIPCUnavailableIsRemoved: an IPC handler whose endpoint refuses the dial is removed, and the
// query is not routed.
func TestModuleRouteQueryIPCUnavailableIsRemoved(t *testing.T) {
	mod := &Module{log: log.New(nil)}
	app := astral.GenerateIdentity()
	// note: a token-less handler records no owner, so its removal ends no bind session.
	handler := &IPCHandler{Identity: app, IPCToken: astral.NewNonce(), Endpoint: deadEndpoint(t)}
	if err := mod.ipcHandlers.Add(handler); err != nil {
		t.Fatalf("add handler: %v", err)
	}

	r := queryRouterWait(t, queryRouterRoute(mod, ipcTestQuery(app)))

	var notFound *astral.ErrRouteNotFound
	if !errors.As(r.err, &notFound) {
		t.Fatalf("route: %v; want route not found", r.err)
	}
	if mod.ipcHandlers.Contains(handler) {
		t.Fatal("an unavailable handler stays registered")
	}
}

// TestModuleRouteQueryIPCOtherTarget: an IPC handler for another identity is not dialled, and the query is not
// routed.
func TestModuleRouteQueryIPCOtherTarget(t *testing.T) {
	mod := &Module{log: log.New(nil)}
	// note: the endpoint refuses every dial, so a dialled handler would be removed; a kept handler shows none was
	// dialled.
	handler := &IPCHandler{Identity: astral.GenerateIdentity(), IPCToken: astral.NewNonce(), Endpoint: deadEndpoint(t)}
	if err := mod.ipcHandlers.Add(handler); err != nil {
		t.Fatalf("add handler: %v", err)
	}

	r := queryRouterWait(t, queryRouterRoute(mod, ipcTestQuery(astral.GenerateIdentity())))

	var notFound *astral.ErrRouteNotFound
	if !errors.As(r.err, &notFound) {
		t.Fatalf("route: %v; want route not found", r.err)
	}
	if !mod.ipcHandlers.Contains(handler) {
		t.Fatal("a handler for another identity was removed")
	}
}

// TestModuleRouteQueryServiceGoneIsRemoved: a service handler whose registration connection is closed is removed,
// and the query is not routed.
func TestModuleRouteQueryServiceGoneIsRemoved(t *testing.T) {
	rig := queryRouterServiceApp(t)
	rig.clientCxn.Close()

	r := queryRouterWait(t, queryRouterRoute(rig.mod, ipcTestQuery(rig.handler.Identity)))

	var notFound *astral.ErrRouteNotFound
	if !errors.As(r.err, &notFound) {
		t.Fatalf("route: %v; want route not found", r.err)
	}
	if rig.mod.serviceHandlers.Contains(rig.handler) {
		t.Fatal("a closed service handler stays registered")
	}
}

// TestModuleRouteQueryServiceRejected: a service app's reject code reaches the caller and the handler stays
// registered.
func TestModuleRouteQueryServiceRejected(t *testing.T) {
	rig := queryRouterServiceApp(t)

	done := queryRouterRoute(rig.mod, ipcTestQuery(rig.handler.Identity))
	queryRouterIncoming(t, rig).reject <- 2
	r := queryRouterWait(t, done)

	var rejected *astral.ErrRejected
	if !errors.As(r.err, &rejected) || rejected.Code != 2 {
		t.Fatalf("route: %v; want rejected with code 2", r.err)
	}
	if !rig.mod.serviceHandlers.Contains(rig.handler) {
		t.Fatal("a rejecting service handler was removed")
	}
}

// TestModuleRouteQueryServiceAttached: the connection a service app attaches for the query is the routed connection.
func TestModuleRouteQueryServiceAttached(t *testing.T) {
	rig := queryRouterServiceApp(t)

	attached, app := net.Pipe()
	defer app.Close()

	done := queryRouterRoute(rig.mod, ipcTestQuery(rig.handler.Identity))
	queryRouterIncoming(t, rig).attach <- attached
	r := queryRouterWait(t, done)

	if r.err != nil {
		t.Fatalf("route: %v", r.err)
	}
	if r.conn != attached {
		t.Fatalf("route returned %v; want the attached connection", r.conn)
	}
}

// TestModuleRouteQueryServiceOtherTarget: a service handler for another identity is neither notified nor removed,
// and the query is not routed.
func TestModuleRouteQueryServiceOtherTarget(t *testing.T) {
	rig := queryRouterServiceApp(t)

	// note: the registration connection is an unbuffered net.Pipe nobody reads, so a notification would block until
	// the routing context ends and then remove the handler; a kept handler shows none was sent.
	r := queryRouterWait(t, queryRouterRoute(rig.mod, ipcTestQuery(astral.GenerateIdentity())))

	var notFound *astral.ErrRouteNotFound
	if !errors.As(r.err, &notFound) {
		t.Fatalf("route: %v; want route not found", r.err)
	}
	if !rig.mod.serviceHandlers.Contains(rig.handler) {
		t.Fatal("a service handler for another identity was removed")
	}
	if n := rig.mod.pendingInboundQueries.Len(); n != 0 {
		t.Fatalf("%d queries pending at a handler for another identity", n)
	}
}
