package apphost

import (
	"context"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
)

// TestHTTPQueryObeysTheStateGate: an HTTP query holds a token, and a query to
// the node outside the state list is refused with 403 before routing.
func TestHTTPQueryObeysTheStateGate(t *testing.T) {
	cases := []struct {
		state string
		path  string
		code  int
	}{
		{user.StateFresh, "/apphost.list_tokens", http.StatusForbidden},
		{user.StateUnclaimed, "/apphost.list_tokens", http.StatusForbidden},
		{user.StateFresh, "/user.info", http.StatusNotFound},
		{user.StateClaimed, "/apphost.list_tokens", http.StatusNotFound},
	}

	for _, c := range cases {
		mod, node := gateModule(t, c.state)
		rec := httptest.NewRecorder()
		NewHTTPQueryHandler(mod, astral.GenerateIdentity()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))

		if rec.Code != c.code {
			t.Errorf("%v %v: status %v; want %v", c.state, c.path, rec.Code, c.code)
		}
		op := c.path[1:]
		if reached := node.reached(op); reached != (c.code != http.StatusForbidden) {
			t.Errorf("%v %v: reached routing %v", c.state, c.path, reached)
		}
	}
}

// opNode is a node whose router is one op.
type opNode struct {
	astral.Node
	id *astral.Identity
	op *routing.Op
}

func (n opNode) Identity() *astral.Identity { return n.id }

func (n opNode) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	return n.op.RouteQuery(ctx, q, w)
}

// overTCP marks request as accepted by a TCP listener at 10.0.0.2:8624 and sent
// from remoteAddr, the way net/http marks a request it read from a TCP
// connection.
func overTCP(request *http.Request, remoteAddr string) *http.Request {
	request.RemoteAddr = remoteAddr
	local := &net.TCPAddr{IP: net.ParseIP("10.0.0.2"), Port: 8624}
	return request.WithContext(context.WithValue(request.Context(), http.LocalAddrContextKey, net.Addr(local)))
}

// TestHTTPQueryFromAnotherHostIsNetwork: a query from a non-loopback address
// carries network origin, so an op that refuses network origin refuses it
// before it asks the authority. The same query from 127.0.0.1 is admitted.
func TestHTTPQueryFromAnotherHostIsNetwork(t *testing.T) {
	refusal := astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error()

	cases := []struct {
		remote  string
		refused bool
		asked   int
	}{
		{"10.0.0.1:50000", true, 0},
		{"127.0.0.1:50000", false, 1},
	}

	for _, c := range cases {
		mod := testTokenModule(t)
		authority := &recordingAuth{verdict: true}
		mod.Auth = authority
		mod.config.Gate = openGate
		mod.log = log.New(nil)
		mod.Sys = &stubSys{state: user.StateClaimed}

		op, err := routing.NewOp(mod.OpListTokens)
		if err != nil {
			t.Fatal(err)
		}
		mod.node = opNode{id: astral.GenerateIdentity(), op: op}

		owner := astral.GenerateIdentity()
		if _, err := mod.CreateAccessToken(owner, astral.Duration(time.Hour)); err != nil {
			t.Fatalf("create token: %v", err)
		}

		request := httptest.NewRequest(http.MethodGet, "/apphost.list_tokens", nil)
		request.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		NewHTTPQueryHandler(mod, astral.GenerateIdentity()).ServeHTTP(rec, overTCP(request, c.remote))

		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Errorf("%v: status %v; want %v", c.remote, rec.Code, http.StatusOK)
		}
		if got := strings.Contains(body, refusal); got != c.refused {
			t.Errorf("%v: answered %q; refused %v, want %v", c.remote, body, got, c.refused)
		}
		if !c.refused && (!strings.Contains(body, owner.String()) || !strings.Contains(body, "eos")) {
			t.Errorf("%v: answered %q; want the token of %v and eos", c.remote, body, owner)
		}
		if got := len(authority.recorded()); got != c.asked {
			t.Errorf("%v: asked the authority %v times; want %v", c.remote, got, c.asked)
		}
	}
}

// TestLaunchHTTPQueryMarksARemoteClient: a query from another host carries the
// mark that tells it from a link peer's, and a loopback client's carries none.
func TestLaunchHTTPQueryMarksARemoteClient(t *testing.T) {
	for remote, want := range map[string]bool{"10.0.0.1:50000": true, "127.0.0.1:50000": false} {
		request := overTCP(httptest.NewRequest(http.MethodGet, "/", nil), remote)
		q := launchHTTPQuery(request, query.New(astral.GenerateIdentity(), astral.GenerateIdentity(), "x", nil))

		v, ok := q.Extra.Get(apphostmod.ExtraHTTPRemote)
		if marked := ok && v == true; marked != want {
			t.Errorf("%v: marked %v; want %v", remote, marked, want)
		}
		if got := q.IsNetwork(); got != want {
			t.Errorf("%v: network origin %v; want %v", remote, got, want)
		}
	}
}

// TestIsRemote: only a request that came over TCP from a non-loopback address
// is remote.
func TestIsRemote(t *testing.T) {
	cases := []struct {
		name   string
		local  net.Addr
		remote string
		want   bool
	}{
		{"tcp other host", &net.TCPAddr{}, "10.0.0.1:50000", true},
		{"tcp other host v6", &net.TCPAddr{}, "[2001:db8::1]:50000", true},
		{"tcp unparsable", &net.TCPAddr{}, "", true},
		{"tcp loopback", &net.TCPAddr{}, "127.0.0.1:50000", false},
		{"tcp loopback v6", &net.TCPAddr{}, "[::1]:50000", false},
		{"unix socket", &net.UnixAddr{Name: "apphost.sock", Net: "unix"}, "", false},
		{"no local address", nil, "10.0.0.1:50000", false},
	}

	for _, c := range cases {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = c.remote
		if c.local != nil {
			request = request.WithContext(context.WithValue(request.Context(), http.LocalAddrContextKey, c.local))
		}

		if got := isRemote(request); got != c.want {
			t.Errorf("%v: isRemote = %v; want %v", c.name, got, c.want)
		}
	}
}

// TestRoutingStatus pins the HTTP status of each routing outcome: a dead next
// hop is not "not found", and a policy block is not a server error.
func TestRoutingStatus(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{astral.NewErrRouteNotFound(), http.StatusNotFound},
		{astral.NewErrRejected(astral.CodeUnavailable), http.StatusBadGateway},
		{astral.NewErrRejected(astral.CodeTimeout), http.StatusGatewayTimeout},
		{context.DeadlineExceeded, http.StatusGatewayTimeout},
		{astral.NewErrRejected(1), http.StatusMethodNotAllowed},
		{astral.NewErrRejected(9), http.StatusMethodNotAllowed},
		{astral.ErrTargetNotAllowed, http.StatusForbidden},
		{context.Canceled, http.StatusInternalServerError},
	} {
		if got := routingStatus(tc.err); got != tc.want {
			t.Errorf("routingStatus(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

// httpQueryHandlerNode is a node that records every query that reaches routing,
// and routes none.
// why: routeRecorder keeps only the query string, and these tests check the
// target and the caller of the routed query.
type httpQueryHandlerNode struct {
	astral.Node
	id     *astral.Identity
	mu     sync.Mutex
	routed []*astral.Query
}

func (n *httpQueryHandlerNode) Identity() *astral.Identity { return n.id }

func (n *httpQueryHandlerNode) RouteQuery(_ *astral.Context, q *astral.InFlightQuery, _ io.WriteCloser) (io.WriteCloser, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.routed = append(n.routed, q.Query)
	return query.RouteNotFound()
}

func (n *httpQueryHandlerNode) queries() []*astral.Query {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]*astral.Query(nil), n.routed...)
}

// httpQueryHandlerModule returns a claimed node's Module whose directory resolves
// aliases and whose gate admits every op, and the node it routes on.
func httpQueryHandlerModule(aliases map[string]*astral.Identity) (*Module, *httpQueryHandlerNode) {
	node := &httpQueryHandlerNode{id: astral.GenerateIdentity()}
	mod := &Module{Deps: Deps{Dir: &namingDir{aliases: aliases}}, node: node, config: Config{Gate: openGate}}
	mod.Sys = &stubSys{state: user.StateClaimed}
	return mod, node
}

// TestHTTPQueryHandlerServeHTTPRefusesAnInvalidTargetHeader: a target header that
// names no identity is answered 400 before routing.
func TestHTTPQueryHandlerServeHTTPRefusesAnInvalidTargetHeader(t *testing.T) {
	mod, node := httpQueryHandlerModule(nil)
	request := httptest.NewRequest(http.MethodGet, "/user.info", nil)
	request.Header.Set(HTTPTargetHeader, "not-an-identity")

	rec := httptest.NewRecorder()
	NewHTTPQueryHandler(mod, astral.GenerateIdentity()).ServeHTTP(rec, request)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %v; want %v", rec.Code, http.StatusBadRequest)
	}
	if routed := node.queries(); len(routed) != 0 {
		t.Fatalf("routed %v queries; want none", len(routed))
	}
}

// TestHTTPQueryHandlerServeHTTPRefusesAnUnusableAlias: an @alias path without an op
// is answered 400, and an alias the directory does not resolve 404, both before
// routing.
func TestHTTPQueryHandlerServeHTTPRefusesAnUnusableAlias(t *testing.T) {
	cases := []struct {
		path string
		code int
	}{
		{"/@alice", http.StatusBadRequest},
		{"/@unknown/op", http.StatusNotFound},
	}

	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			mod, node := httpQueryHandlerModule(map[string]*astral.Identity{"alice": astral.GenerateIdentity()})

			rec := httptest.NewRecorder()
			NewHTTPQueryHandler(mod, astral.GenerateIdentity()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))

			if rec.Code != c.code {
				t.Fatalf("status %v; want %v", rec.Code, c.code)
			}
			if routed := node.queries(); len(routed) != 0 {
				t.Fatalf("routed %v queries; want none", len(routed))
			}
		})
	}
}

// TestHTTPQueryHandlerServeHTTPTargetsTheAlias: an @alias/op path routes op from
// the handler identity to the identity the alias resolves to.
func TestHTTPQueryHandlerServeHTTPTargetsTheAlias(t *testing.T) {
	alice, caller := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod, node := httpQueryHandlerModule(map[string]*astral.Identity{"alice": alice})

	rec := httptest.NewRecorder()
	NewHTTPQueryHandler(mod, caller).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/@alice/op", nil))

	// note: the node routes no query, so routing answers 404.
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %v; want %v", rec.Code, http.StatusNotFound)
	}
	routed := node.queries()
	if len(routed) != 1 {
		t.Fatalf("routed %v queries; want 1", len(routed))
	}
	if !routed[0].Target.IsEqual(alice) {
		t.Errorf("target %v; want alice %v", routed[0].Target, alice)
	}
	if !routed[0].Caller.IsEqual(caller) {
		t.Errorf("caller %v; want the handler identity %v", routed[0].Caller, caller)
	}
	if got := routed[0].QueryString.String(); got != "op" {
		t.Errorf("query string %q; want %q", got, "op")
	}
}

// TestHTTPQueryHandlerServeHTTPAsksForJSON: a JSON Accept header asks for out=json
// and a JSON Content-Type for in=json; a request with neither, or with a non-JSON
// header, asks for no format.
func TestHTTPQueryHandlerServeHTTPAsksForJSON(t *testing.T) {
	cases := []struct {
		name        string
		accept      string
		contentType string
		want        map[string]string
	}{
		{"no format headers", "", "", map[string]string{}},
		{"non-json accept", "text/plain", "", map[string]string{}},
		{"json accept only", "application/json", "", map[string]string{"out": "json"}},
		{"json content type only", "", "application/json", map[string]string{"in": "json"}},
		{"json accept and content type", "text/plain, application/json", "application/json; charset=utf-8", map[string]string{"out": "json", "in": "json"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mod, node := httpQueryHandlerModule(nil)
			request := httptest.NewRequest(http.MethodGet, "/some.op", nil)
			if c.accept != "" {
				request.Header.Set("Accept", c.accept)
			}
			if c.contentType != "" {
				request.Header.Set("Content-Type", c.contentType)
			}

			NewHTTPQueryHandler(mod, astral.GenerateIdentity()).ServeHTTP(httptest.NewRecorder(), request)

			routed := node.queries()
			if len(routed) != 1 {
				t.Fatalf("routed %v queries; want 1", len(routed))
			}
			op, params := query.Parse(routed[0].QueryString.String())
			if op != "some.op" {
				t.Errorf("op %q; want %q", op, "some.op")
			}
			if !maps.Equal(params, c.want) {
				t.Errorf("params %v; want %v", params, c.want)
			}
		})
	}
}
