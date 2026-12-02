package apphost

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/coder/websocket"
)

func TestHTTPServerPreflightNeedsNoToken(t *testing.T) {
	srv := &HTTPServer{Module: testTokenModule(t)}
	rec := httptest.NewRecorder()

	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, "/user.info", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("OPTIONS status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, "*")
	}
}

func TestHTTPServerRefusesARequestWithoutAValidToken(t *testing.T) {
	mod := testTokenModule(t)
	expired, err := mod.CreateAccessToken(astral.GenerateIdentity(), astral.Duration(-time.Hour))
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	cases := []struct {
		name          string
		authorization string
	}{
		{"no Authorization", ""},
		{"expired token", "Bearer " + string(expired.Token)},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := &HTTPServer{Module: mod}
			req := httptest.NewRequest(http.MethodGet, "/user.info", nil)
			if c.authorization != "" {
				req.Header.Set("Authorization", c.authorization)
			}
			rec := httptest.NewRecorder()

			srv.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("GET status = %d, want %d", rec.Code, http.StatusUnauthorized)
			}
		})
	}
}

func TestGetAuthToken(t *testing.T) {
	cases := []struct {
		authorization string
		want          string
	}{
		{"Bearer abc", "abc"},
		{"", ""},
		{"Basic xyz", ""},
	}

	srv := &HTTPServer{}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if c.authorization != "" {
			req.Header.Set("Authorization", c.authorization)
		}

		if got := srv.getAuthToken(req); got != c.want {
			t.Errorf("getAuthToken(%q) = %q, want %q", c.authorization, got, c.want)
		}
	}
}

// entryChan is a log.EntryLogger that forwards every entry to a channel.
type entryChan chan *log.Entry

func (c entryChan) LogEntry(e *log.Entry) { c <- e }

// TestHTTPRunWarnsOnNonLoopbackBind covers the bind warning: a wildcard bind
// logs a level-0 warning and a loopback bind does not.
func TestHTTPRunWarnsOnNonLoopbackBind(t *testing.T) {
	const warning = "is not loopback"

	cases := []struct {
		bind string
		warn bool
	}{
		{"tcp:0.0.0.0:0", true},
		{"tcp:127.0.0.1:0", false},
	}

	for _, c := range cases {
		t.Run(c.bind, func(t *testing.T) {
			// note: the channel is never closed; the shutdown goroutine logs after Run returns.
			entries := make(entryChan, 8)
			l := &log.Logger{}
			l.AddLogger(entries)

			ctx, cancel := astral.NewContext(nil).WithCancel()
			cancel()

			srv := &HTTPServer{Module: &Module{config: Config{BindHTTP: c.bind}, log: l}}
			if err := srv.Run(ctx); err != nil {
				t.Fatalf("run: %v", err)
			}

			var warned bool
			for n := len(entries); n > 0; n-- {
				e := <-entries
				var line string
				for _, obj := range e.Objects {
					line += astral.Stringify(obj)
				}
				if strings.Contains(line, warning) {
					warned = true
					if e.Level != 0 {
						t.Errorf("warning at level %v; want 0", e.Level)
					}
				}
			}
			if warned != c.warn {
				t.Errorf("warned = %v; want %v", warned, c.warn)
			}
		})
	}
}

// httpServerBearer gives mod an in-memory access token store and returns the
// Authorization header value of a token issued to holder.
func httpServerBearer(t *testing.T, mod *Module, holder *astral.Identity) string {
	t.Helper()
	mod.db = testTokenModule(t).db
	token, err := mod.CreateAccessToken(holder, astral.Duration(time.Hour))
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	return "Bearer " + string(token.Token)
}

// httpServerOnLoopback serves srv on a loopback listener for one request, and
// returns the ws URL of /.ws and a channel closed when that request's ServeHTTP
// returns.
func httpServerOnLoopback(t *testing.T, srv *HTTPServer) (string, <-chan struct{}) {
	t.Helper()
	served := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(served)
		srv.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return strings.Replace(ts.URL, "http://", "ws://", 1) + "/.ws", served
}

// httpServerAwait fails t when done is not closed within 5s.
func httpServerAwait(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%v did not happen within 5s", what)
	}
}

// httpServerDial opens a WebSocket to url offering subprotocols, none when empty.
func httpServerDial(t *testing.T, ctx context.Context, url string, subprotocols ...string) *websocket.Conn {
	t.Helper()
	wc, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{Subprotocols: subprotocols})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { wc.CloseNow() })
	return wc
}

// TestNewHTTPServer: the server embeds the module, and its file server serves the
// objects of the module's default read repository.
func TestNewHTTPServer(t *testing.T) {
	mod, full, _ := gatewayModule(t, true)

	srv := NewHTTPServer(mod)

	if srv.Module != mod {
		t.Fatalf("Module %p; want %p", srv.Module, mod)
	}
	if srv.fileSystem == nil || srv.fileServer == nil {
		t.Fatalf("fileSystem %v, fileServer %v; want both set", srv.fileSystem, srv.fileServer)
	}

	rec := httptest.NewRecorder()
	srv.fileServer.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+full.String(), nil))
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), gatewayData) {
		t.Fatalf("file server answered %d %q; want %d %q", rec.Code, rec.Body.Bytes(), http.StatusOK, gatewayData)
	}
}

// TestHTTPServerServeHTTPServesAnObjectToATokenHolder: a valid token on
// /.objects/<id> reaches the object handler as the token holder, and the response
// names the guest and the host.
func TestHTTPServerServeHTTPServesAnObjectToATokenHolder(t *testing.T) {
	mod, full, authority := gatewayModule(t, true)
	guest := astral.GenerateIdentity()
	request := httptest.NewRequest(http.MethodGet, "/.objects/"+full.String(), nil)
	request.Header.Set("Authorization", httpServerBearer(t, mod, guest))

	rec := httptest.NewRecorder()
	(&HTTPServer{Module: mod}).ServeHTTP(rec, request)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d; want %d", rec.Code, http.StatusOK)
	}
	if !bytes.Equal(rec.Body.Bytes(), gatewayData) {
		t.Fatalf("body %q; want %q", rec.Body.Bytes(), gatewayData)
	}
	if got := rec.Header().Get("X-Astral-Guest-Identity"); got != guest.String() {
		t.Errorf("X-Astral-Guest-Identity %q; want %q", got, guest.String())
	}
	if got, want := rec.Header().Get("X-Astral-Host-Identity"), mod.node.Identity().String(); got != want {
		t.Errorf("X-Astral-Host-Identity %q; want %q", got, want)
	}

	actions := authority.recorded()
	if len(actions) != 1 || !actions[0].Actor().IsEqual(guest) {
		t.Fatalf("authorized %v; want one action of the token holder %v", actions, guest)
	}
}

// TestHTTPServerServeHTTPForwardsAQueryToATokenHolder: a valid token on any other
// path reaches the query handler, which routes the path as an op of the token
// holder, and the response carries CORS, the guest and the host identity.
func TestHTTPServerServeHTTPForwardsAQueryToATokenHolder(t *testing.T) {
	mod, node := httpQueryHandlerModule(nil)
	guest := astral.GenerateIdentity()
	request := httptest.NewRequest(http.MethodGet, "/some.op", nil)
	request.Header.Set("Authorization", httpServerBearer(t, mod, guest))

	rec := httptest.NewRecorder()
	(&HTTPServer{Module: mod}).ServeHTTP(rec, request)

	// note: the node routes no query, so routing answers 404.
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d; want %d", rec.Code, http.StatusNotFound)
	}
	routed := node.queries()
	if len(routed) != 1 {
		t.Fatalf("routed %v queries; want 1", len(routed))
	}
	if got := routed[0].QueryString.String(); got != "some.op" {
		t.Errorf("query string %q; want %q", got, "some.op")
	}
	if !routed[0].Caller.IsEqual(guest) {
		t.Errorf("caller %v; want the token holder %v", routed[0].Caller, guest)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin %q; want %q", got, "*")
	}
	if got := rec.Header().Get("X-Astral-Guest-Identity"); got != guest.String() {
		t.Errorf("X-Astral-Guest-Identity %q; want %q", got, guest.String())
	}
	if got, want := rec.Header().Get("X-Astral-Host-Identity"), mod.node.Identity().String(); got != want {
		t.Errorf("X-Astral-Host-Identity %q; want %q", got, want)
	}
}

// TestHTTPServerServeHTTPRefusesAWebSocketFromAnotherHost: /.ws from a
// non-loopback peer, with or without a port, is answered 403 without CORS headers.
func TestHTTPServerServeHTTPRefusesAWebSocketFromAnotherHost(t *testing.T) {
	for _, remote := range []string{"10.0.0.1:5000", "10.0.0.1"} {
		t.Run(remote, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/.ws", nil)
			request.RemoteAddr = remote

			rec := httptest.NewRecorder()
			(&HTTPServer{Module: &Module{}}).ServeHTTP(rec, request)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("status %d; want %d", rec.Code, http.StatusForbidden)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Fatalf("Access-Control-Allow-Origin %q; want none", got)
			}
		})
	}
}

// TestHTTPServerServeHTTPRefusesAPlainRequestOnTheWebSocketPath: /.ws from loopback
// without an upgrade is answered 426 by the WebSocket handshake, without CORS headers.
func TestHTTPServerServeHTTPRefusesAPlainRequestOnTheWebSocketPath(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/.ws", nil)
	request.RemoteAddr = "127.0.0.1:5000"

	rec := httptest.NewRecorder()
	(&HTTPServer{Module: &Module{}}).ServeHTTP(rec, request)

	if rec.Code != http.StatusUpgradeRequired {
		t.Fatalf("status %d; want %d", rec.Code, http.StatusUpgradeRequired)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("Access-Control-Allow-Origin %q; want none", got)
	}
}

// TestHTTPServerServeHTTPServesAWebSocketGuest: /.ws from loopback upgrades to a
// guest session in the negotiated subprotocol's format; the session opens with
// HostInfoMsg and ends when the client closes.
func TestHTTPServerServeHTTPServesAWebSocketGuest(t *testing.T) {
	cases := []struct {
		subprotocol string
		msgType     websocket.MessageType
		format      string
	}{
		{SubprotocolBinary, websocket.MessageBinary, channel.Binary},
		{SubprotocolJSON, websocket.MessageText, channel.JSON},
	}

	for _, c := range cases {
		t.Run(c.subprotocol, func(t *testing.T) {
			mod, _ := gateModule(t, user.StateClaimed)
			// note: ctx is nil, so the session runs on a fresh context.
			url, served := httpServerOnLoopback(t, &HTTPServer{Module: mod})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			wc := httpServerDial(t, ctx, url, c.subprotocol)
			if got := wc.Subprotocol(); got != c.subprotocol {
				t.Fatalf("subprotocol %q; want %q", got, c.subprotocol)
			}

			ch := channel.New(websocket.NetConn(ctx, wc, c.msgType), channel.WithFormats(c.format, c.format))
			msg, err := ch.Receive()
			if err != nil {
				t.Fatalf("receive: %v", err)
			}
			if _, ok := msg.(*apphost.HostInfoMsg); !ok {
				t.Fatalf("first message %T; want *apphost.HostInfoMsg", msg)
			}

			wc.Close(websocket.StatusNormalClosure, "")
			httpServerAwait(t, served, "the end of the session")
		})
	}
}

// TestHTTPServerServeHTTPClosesAWebSocketWithoutASubprotocol: a WebSocket that
// offers no known subprotocol is closed with StatusPolicyViolation.
func TestHTTPServerServeHTTPClosesAWebSocketWithoutASubprotocol(t *testing.T) {
	url, served := httpServerOnLoopback(t, &HTTPServer{Module: &Module{}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wc := httpServerDial(t, ctx, url)

	_, _, err := wc.Read(ctx)
	if status := websocket.CloseStatus(err); status != websocket.StatusPolicyViolation {
		t.Fatalf("read error %v, close status %v; want %v", err, status, websocket.StatusPolicyViolation)
	}
	httpServerAwait(t, served, "the end of the request")
}

// TestHTTPServerServeHTTPEndsAWebSocketWithTheModuleContext: the end of the
// server's context ends an open guest session.
// note: the test checks only that the session ends; either the watcher in
// handleWS or the end of guest.Serve on the same context may close the conn.
func TestHTTPServerServeHTTPEndsAWebSocketWithTheModuleContext(t *testing.T) {
	mod, _ := gateModule(t, user.StateClaimed)
	modCtx, cancelMod := astral.NewContext(nil).WithCancel()
	defer cancelMod()
	url, served := httpServerOnLoopback(t, &HTTPServer{Module: mod, ctx: modCtx})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wc := httpServerDial(t, ctx, url, SubprotocolBinary)
	if _, err := channel.New(websocket.NetConn(ctx, wc, websocket.MessageBinary)).Receive(); err != nil {
		t.Fatalf("receive host info: %v", err)
	}

	cancelMod()

	httpServerAwait(t, served, "the end of the session")
	if _, _, err := wc.Read(ctx); err == nil {
		t.Fatal("read succeeded after the session ended")
	}
}
