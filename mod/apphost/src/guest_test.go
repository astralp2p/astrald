package apphost

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func TestPrepareQueryString_BinaryMode(t *testing.T) {
	g := &Guest{mode: ModeBinary}
	cases := []string{"", "foo", "foo?bar=1", "foo?out=text&in=json"}
	for _, in := range cases {
		if got := g.prepareQueryString(in); got != in {
			t.Errorf("binary mode must pass through unchanged: %q -> %q", in, got)
		}
	}
}

func TestPrepareQueryString_JSONMode(t *testing.T) {
	g := &Guest{mode: ModeJSON}

	cases := []struct {
		name      string
		in        string
		wantPath  string
		wantOut   string
		wantIn    string
		wantOther map[string]string
	}{
		{
			name:     "no params",
			in:       "user.info",
			wantPath: "user.info",
			wantOut:  "json",
			wantIn:   "json",
		},
		{
			name:     "empty string",
			in:       "",
			wantPath: "",
			wantOut:  "json",
			wantIn:   "json",
		},
		{
			name:     "preserves other params",
			in:       "user.info?name=alice",
			wantPath: "user.info",
			wantOut:  "json",
			wantIn:   "json",
			wantOther: map[string]string{
				"name": "alice",
			},
		},
		{
			name:     "out already set is preserved",
			in:       "user.info?out=text",
			wantPath: "user.info",
			wantOut:  "text",
			wantIn:   "json",
		},
		{
			name:     "in already set is preserved",
			in:       "user.info?in=text",
			wantPath: "user.info",
			wantOut:  "json",
			wantIn:   "text",
		},
		{
			name:     "both already set",
			in:       "user.info?out=text&in=binary",
			wantPath: "user.info",
			wantOut:  "text",
			wantIn:   "binary",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := g.prepareQueryString(c.in)

			path, rawParams, _ := strings.Cut(got, "?")
			if path != c.wantPath {
				t.Errorf("path = %q, want %q", path, c.wantPath)
			}

			params, err := url.ParseQuery(rawParams)
			if err != nil {
				t.Fatalf("parse rebuilt params: %v", err)
			}

			if params.Get("out") != c.wantOut {
				t.Errorf("out = %q, want %q (full: %q)", params.Get("out"), c.wantOut, got)
			}
			if params.Get("in") != c.wantIn {
				t.Errorf("in = %q, want %q (full: %q)", params.Get("in"), c.wantIn, got)
			}
			for k, v := range c.wantOther {
				if params.Get(k) != v {
					t.Errorf("%s = %q, want %q (full: %q)", k, params.Get(k), v, got)
				}
			}
		})
	}
}

// TestNewGuest_locksConcurrentWrites: a guest that registers a service is sent one
// IncomingQueryMsg per inbound query, each from that query's own routing goroutine,
// and a binary frame is two writes. Unlocked, two deliveries at once interleave into
// a stream that never re-syncs — silently, with no error on either side.
func TestNewGuest_locksConcurrentWrites(t *testing.T) {
	srvCxn, cliCxn := net.Pipe()
	defer srvCxn.Close()
	defer cliCxn.Close()

	guest := NewGuest(nil, srvCxn)
	client := channel.New(cliCxn)

	const deliveries = 16

	var wg sync.WaitGroup
	for i := 0; i < deliveries; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = guest.Send(&apphost.IncomingQueryMsg{
				QueryID: astral.NewNonce(),
				Caller:  astral.Anyone,
				Target:  astral.Anyone,
				Query:   astral.String16("service.call"),
			})
		}()
	}

	// a corrupted stream leaves the reader waiting on a length it invented
	if err := cliCxn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}

	for i := range deliveries {
		obj, err := client.Receive()
		if err != nil {
			t.Fatalf("frame %d: %v — the writes interleaved", i, err)
		}
		if _, ok := obj.(*apphost.IncomingQueryMsg); !ok {
			t.Fatalf("frame %d decoded as %T, want *apphost.IncomingQueryMsg — the writes interleaved", i, obj)
		}
	}

	wg.Wait()
}

// TestGuestSudoAsksShellSudoLocally: a session that routes a query as another caller, or registers a handler for
// another identity, is asked shell.SudoAction for that identity, on a context marked local, and is denied when
// refused.
func TestGuestSudoAsksShellSudoLocally(t *testing.T) {
	self, session, as := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	for name, msg := range map[string]astral.Object{
		"route query":      &apphost.RouteQueryMsg{Nonce: astral.NewNonce(), Caller: as, Target: astral.GenerateIdentity(), Query: "test.op"},
		"register service": &apphost.RegisterServiceMsg{Identity: as},
	} {
		t.Run(name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			srvCxn, cliCxn := net.Pipe()
			defer srvCxn.Close()
			defer cliCxn.Close()
			guest := NewGuest(&Module{Deps: Deps{Auth: authority}, node: &hostingNode{id: self}}, srvCxn)
			guest.guestID = session

			ctx := astral.NewContext(nil)
			go func() {
				switch msg := msg.(type) {
				case *apphost.RouteQueryMsg:
					guest.onRouteQueryMsg(ctx, msg)
				case *apphost.RegisterServiceMsg:
					guest.onRegisterServiceMsg(ctx, msg)
				}
			}()

			if err := cliCxn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
				t.Fatalf("set read deadline: %v", err)
			}
			reply, err := channel.New(cliCxn).Receive()
			if err != nil {
				t.Fatalf("receive: %v", err)
			}
			if e, ok := reply.(*apphost.ErrorMsg); !ok || e.Code != apphost.ErrCodeDenied {
				t.Fatalf("answered %v; want %q", reply, apphost.ErrCodeDenied)
			}

			actions := authority.recorded()
			if len(actions) != 1 {
				t.Fatalf("asked %d actions; want 1", len(actions))
			}
			sudo, ok := actions[0].(*shell.SudoAction)
			switch {
			case !ok:
				t.Fatalf("asked %T; want *shell.SudoAction", actions[0])
			case !sudo.Actor().IsEqual(session) || !sudo.AsID.IsEqual(as):
				t.Fatalf("asked sudo for %v as %v; want %v as %v", sudo.Actor(), sudo.AsID, session, as)
			case !authority.localQuery(0):
				t.Fatal("asked sudo on a context not marked local")
			}
		})
	}
}

// TestGuestRoutesAsTheNodeForTheManager: on the real auth module with mod/sys's sudo row, the appointed manager's
// session routes a query with the node as caller; another identity's session is denied.
func TestGuestRoutesAsTheNodeForTheManager(t *testing.T) {
	self, manager := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, _ := hostingAuthority(t, self)
	authority.Add(authority.Authorizers()...)
	authority.Add(authmod.Func[*shell.SudoAction](func(ctx *astral.Context, a *shell.SudoAction) bool {
		return authmod.IsLocalQuery(ctx) && a.Actor().IsEqual(manager) && a.AsID.IsEqual(self)
	}))

	for _, tc := range []struct {
		name    string
		session *astral.Identity
		code    astral.String8
	}{
		{"manager", manager, apphost.ErrCodeRouteNotFound},
		{"another identity", astral.GenerateIdentity(), apphost.ErrCodeDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, cli := net.Pipe()
			defer srv.Close()
			defer cli.Close()

			node := &callerNode{id: self, caller: make(chan *astral.Identity, 1)}
			mod := &Module{Deps: Deps{Auth: authority}, node: node, log: log.New(nil)}
			mod.Sys = &stubSys{state: user.StateFresh}
			mod.config.Gate.States.Fresh = []string{gateAny}
			guest := NewGuest(mod, srv)
			guest.guestID = tc.session

			go guest.onRouteQueryMsg(astral.NewContext(nil), &apphost.RouteQueryMsg{Nonce: astral.NewNonce(), Caller: self, Query: "user.expel"})

			if err := cli.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
				t.Fatalf("set read deadline: %v", err)
			}
			reply, err := channel.New(cli).Receive()
			if err != nil {
				t.Fatalf("receive: %v", err)
			}
			if e, ok := reply.(*apphost.ErrorMsg); !ok || e.Code != tc.code {
				t.Fatalf("answered %v; want %q", reply, tc.code)
			}

			select {
			case got := <-node.caller:
				if tc.code == apphost.ErrCodeDenied || !got.IsEqual(self) {
					t.Fatalf("routed with caller %v", got)
				}
			default:
				if tc.code != apphost.ErrCodeDenied {
					t.Fatal("the query was not routed")
				}
			}
		})
	}
}

// guestSessionSink is the target's end of an accepted query: the bytes the guest
// writes arrive on written, and the target's own bytes go out through the
// writer the router handed to RouteQuery.
type guestSessionSink struct{ written chan []byte }

func (s *guestSessionSink) Write(p []byte) (int, error) {
	s.written <- append([]byte(nil), p...)
	return len(p), nil
}

func (s *guestSessionSink) Close() error { return nil }

// guestSessionNode is an astral.Node whose router returns a chosen routing
// error, or accepts every query, and keeps what it was asked.
type guestSessionNode struct {
	astral.Node
	id  *astral.Identity
	err error // returned by RouteQuery when set

	sink   *guestSessionSink
	target chan io.WriteCloser // the writer toward the guest, one per accepted query

	mu     sync.Mutex
	routed []*astral.InFlightQuery
	ctxs   []*astral.Context
}

func newGuestSessionNode(err error) *guestSessionNode {
	return &guestSessionNode{
		id:     astral.GenerateIdentity(),
		err:    err,
		sink:   &guestSessionSink{written: make(chan []byte, 8)},
		target: make(chan io.WriteCloser, 1),
	}
}

func (n *guestSessionNode) Identity() *astral.Identity { return n.id }

func (n *guestSessionNode) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	n.mu.Lock()
	n.routed = append(n.routed, q)
	n.ctxs = append(n.ctxs, ctx)
	n.mu.Unlock()

	if n.err != nil {
		return nil, n.err
	}
	n.target <- w
	return n.sink, nil
}

func (n *guestSessionNode) routedCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.routed)
}

// guestSessionModule is an apphost module on a claimed node with a token
// database, the default gate, the recording authority and node.
func guestSessionModule(t *testing.T, node astral.Node, authority *recordingAuth) *Module {
	t.Helper()
	mod := testTokenModule(t)
	mod.Dir = namelessDir{}
	mod.Auth = authority
	mod.node = node
	mod.log = log.New(nil)
	mod.config = defaultConfig()
	mod.Sys = &stubSys{state: user.StateClaimed}
	return mod
}

// guestSessionStart serves guest over a pipe and answers the client end and the
// channel to it, after the host info message has been read.
func guestSessionStart(t *testing.T, guest *Guest, cli net.Conn) (*channel.Channel, <-chan error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- guest.Serve(astral.NewContext(nil)) }()

	if err := cli.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	ch := channel.New(cli)
	if info, err := ch.Receive(); err != nil {
		t.Fatalf("host info: %v", err)
	} else if _, ok := info.(*apphost.HostInfoMsg); !ok {
		t.Fatalf("first message is %T; want *apphost.HostInfoMsg", info)
	}
	return ch, done
}

// guestSessionPipe is a guest over a net.Pipe on mod, and the client end.
func guestSessionPipe(t *testing.T, mod *Module) (*Guest, net.Conn, net.Conn) {
	t.Helper()
	srv, cli := net.Pipe()
	t.Cleanup(func() { srv.Close(); cli.Close() })
	return NewGuest(mod, srv), srv, cli
}

func guestSessionExpect[T astral.Object](t *testing.T, ch *channel.Channel) T {
	t.Helper()
	obj, err := ch.Receive()
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	msg, ok := obj.(T)
	if !ok {
		t.Fatalf("received %T (%v); want %T", obj, obj, msg)
	}
	return msg
}

func guestSessionWait(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return")
		return nil
	}
}

func TestGuestServeAnswersAProtocolErrorToAForeignMessage(t *testing.T) {
	guest, _, cli := guestSessionPipe(t, guestSessionModule(t, newGuestSessionNode(nil), &recordingAuth{}))
	ch, done := guestSessionStart(t, guest, cli)

	if err := ch.Send(&astral.Ack{}); err != nil {
		t.Fatalf("send: %v", err)
	}

	if e := guestSessionExpect[*apphost.ErrorMsg](t, ch); e.Code != apphost.ErrCodeProtocolError {
		t.Fatalf("answered %q; want %q", e.Code, apphost.ErrCodeProtocolError)
	}
	if err := guestSessionWait(t, done); err != nil {
		t.Fatalf("Serve returned %v; want nil", err)
	}
}

func TestGuestServeFailsWhenTheHostInfoCannotBeSent(t *testing.T) {
	guest, _, cli := guestSessionPipe(t, guestSessionModule(t, newGuestSessionNode(nil), &recordingAuth{}))
	cli.Close()

	if err := guest.Serve(astral.NewContext(nil)); err == nil {
		t.Fatal("Serve returned nil on a closed client")
	}
}

func TestGuestServeFailsOnAnUndecodableMessage(t *testing.T) {
	guest, _, cli := guestSessionPipe(t, guestSessionModule(t, newGuestSessionNode(nil), &recordingAuth{}))
	_, done := guestSessionStart(t, guest, cli)

	// a well-framed object of a type no blueprint names
	if _, err := astral.ObjectType("guest.session.unregistered").WriteTo(cli); err != nil {
		t.Fatalf("write type: %v", err)
	}
	if _, err := astral.Bytes32("payload").WriteTo(cli); err != nil {
		t.Fatalf("write payload: %v", err)
	}

	err := guestSessionWait(t, done)
	if err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("Serve returned %v; want a decode error", err)
	}
}

func TestGuestServeRefusesAnUnknownToken(t *testing.T) {
	guest, _, cli := guestSessionPipe(t, guestSessionModule(t, newGuestSessionNode(nil), &recordingAuth{}))
	ch, done := guestSessionStart(t, guest, cli)

	if err := ch.Send(&apphost.AuthTokenMsg{Token: "nope"}); err != nil {
		t.Fatalf("send: %v", err)
	}

	if e := guestSessionExpect[*apphost.ErrorMsg](t, ch); e.Code != apphost.ErrCodeAuthFailed {
		t.Fatalf("answered %q; want %q", e.Code, apphost.ErrCodeAuthFailed)
	}
	cli.Close()
	if err := guestSessionWait(t, done); err != nil {
		t.Fatalf("Serve returned %v; want nil", err)
	}
	if !guest.guestID.IsZero() {
		t.Fatalf("guest is %v after a refused token; want none", guest.guestID)
	}
}

func TestGuestServeAuthenticatesAnIssuedToken(t *testing.T) {
	mod := guestSessionModule(t, newGuestSessionNode(nil), &recordingAuth{})
	identity := astral.GenerateIdentity()
	token, err := mod.CreateAccessToken(identity, astral.Duration(time.Hour))
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	guest, _, cli := guestSessionPipe(t, mod)
	ch, done := guestSessionStart(t, guest, cli)

	if err := ch.Send(&apphost.AuthTokenMsg{Token: token.Token}); err != nil {
		t.Fatalf("send: %v", err)
	}

	if ok := guestSessionExpect[*apphost.AuthSuccessMsg](t, ch); !ok.GuestID.IsEqual(identity) {
		t.Fatalf("authenticated as %v; want %v", ok.GuestID, identity)
	}
	cli.Close()
	if err := guestSessionWait(t, done); err != nil {
		t.Fatalf("Serve returned %v; want nil", err)
	}
	if !guest.guestID.IsEqual(identity) {
		t.Fatalf("guest is %v; want %v", guest.guestID, identity)
	}
}

// TestGuestServeDeniesASudoQueryBeforeTheNode: an authenticated session that
// routes as another caller is denied by the authority, and the router is never
// reached.
func TestGuestServeDeniesASudoQueryBeforeTheNode(t *testing.T) {
	node := newGuestSessionNode(nil)
	authority := &recordingAuth{verdict: false}
	mod := guestSessionModule(t, node, authority)
	session, as := astral.GenerateIdentity(), astral.GenerateIdentity()
	token, err := mod.CreateAccessToken(session, astral.Duration(time.Hour))
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	guest, _, cli := guestSessionPipe(t, mod)
	ch, _ := guestSessionStart(t, guest, cli)

	if err := ch.Send(&apphost.AuthTokenMsg{Token: token.Token}); err != nil {
		t.Fatalf("send token: %v", err)
	}
	guestSessionExpect[*apphost.AuthSuccessMsg](t, ch)

	err = ch.Send(&apphost.RouteQueryMsg{Nonce: astral.NewNonce(), Caller: as, Target: astral.GenerateIdentity(), Query: "app.op"})
	if err != nil {
		t.Fatalf("send query: %v", err)
	}

	if e := guestSessionExpect[*apphost.ErrorMsg](t, ch); e.Code != apphost.ErrCodeDenied {
		t.Fatalf("answered %q; want %q", e.Code, apphost.ErrCodeDenied)
	}
	actions := authority.recorded()
	if len(actions) != 1 {
		t.Fatalf("asked %d actions; want 1", len(actions))
	}
	if sudo, ok := actions[0].(*shell.SudoAction); !ok || !sudo.AsID.IsEqual(as) || !sudo.Actor().IsEqual(session) {
		t.Fatalf("asked %v; want sudo as %v by %v", actions[0], as, session)
	}
	if n := node.routedCount(); n != 0 {
		t.Fatalf("the node was asked %d times; want 0", n)
	}
}

// TestGuestServeProxiesAnAcceptedQuery: a query the node accepts is answered with
// QueryAcceptedMsg, and the guest's pipe then carries the target's bytes to the
// guest and the guest's bytes to the target.
func TestGuestServeProxiesAnAcceptedQuery(t *testing.T) {
	node := newGuestSessionNode(nil)
	guest, _, cli := guestSessionPipe(t, guestSessionModule(t, node, &recordingAuth{}))
	guest.guestID = astral.GenerateIdentity()
	ch, _ := guestSessionStart(t, guest, cli)

	err := ch.Send(&apphost.RouteQueryMsg{Nonce: astral.NewNonce(), Target: astral.GenerateIdentity(), Query: "app.op"})
	if err != nil {
		t.Fatalf("send query: %v", err)
	}
	guestSessionExpect[*apphost.QueryAcceptedMsg](t, ch)

	toGuest := <-node.target
	go toGuest.Write([]byte("from target"))
	got := make([]byte, len("from target"))
	if _, err := io.ReadFull(cli, got); err != nil {
		t.Fatalf("read from the guest end: %v", err)
	}
	if string(got) != "from target" {
		t.Fatalf("guest end read %q; want %q", got, "from target")
	}

	go cli.Write([]byte("from guest"))
	if sent := <-node.sink.written; string(sent) != "from guest" {
		t.Fatalf("target received %q; want %q", sent, "from guest")
	}
}

// TestGuestRouteQueryMapsRoutingErrors: every routing error without an
// ErrRejected or route-not-found shape is answered with its own code.
func TestGuestRouteQueryMapsRoutingErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code astral.String8
	}{
		{"canceled", context.Canceled, apphost.ErrCodeCanceled},
		{"deadline", context.DeadlineExceeded, apphost.ErrCodeTimeout},
		{"target not allowed", astral.ErrTargetNotAllowed, apphost.ErrCodeTargetNotAllowed},
		{"wrapped", errors.Join(errors.New("boom"), context.Canceled), apphost.ErrCodeCanceled},
		{"anything else", errors.New("boom"), apphost.ErrCodeInternalError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := newGuestSessionNode(tc.err)
			guest, _, cli := guestSessionPipe(t, guestSessionModule(t, node, &recordingAuth{}))
			guest.guestID = astral.GenerateIdentity()
			if err := cli.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
				t.Fatalf("set read deadline: %v", err)
			}

			go guest.onRouteQueryMsg(astral.NewContext(nil), &apphost.RouteQueryMsg{
				Nonce: astral.NewNonce(), Target: astral.GenerateIdentity(), Query: "app.op",
			})

			if e := guestSessionExpect[*apphost.ErrorMsg](t, channel.New(cli)); e.Code != tc.code {
				t.Fatalf("answered %q; want %q", e.Code, tc.code)
			}
		})
	}
}

// TestGuestRouteQueryCarriesTheSessionToTheRouter: a token-less WebSocket session
// reaches the router flagged anonymous with its origin, the zone and filters it
// asked for, and no network zone.
func TestGuestRouteQueryCarriesTheSessionToTheRouter(t *testing.T) {
	node := newGuestSessionNode(context.Canceled)
	guest, _, cli := guestSessionPipe(t, guestSessionModule(t, node, &recordingAuth{}))
	guest.webOrigin = "https://web.example"
	if err := cli.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}

	go guest.onRouteQueryMsg(astral.NewContext(nil), &apphost.RouteQueryMsg{
		Nonce:   astral.NewNonce(),
		Query:   "user.info",
		Zone:    astral.ZoneDevice | astral.ZoneNetwork,
		Filters: []astral.String8{"a", "b"},
	})
	guestSessionExpect[*apphost.ErrorMsg](t, channel.New(cli))

	node.mu.Lock()
	defer node.mu.Unlock()
	if len(node.routed) != 1 {
		t.Fatalf("routed %d queries; want 1", len(node.routed))
	}
	q, ctx := node.routed[0], node.ctxs[0]
	if v, _ := q.Extra.Get(apphostmod.ExtraAnonymous); v != true {
		t.Errorf("anonymous extra = %v; want true", v)
	}
	if v, _ := q.Extra.Get(apphostmod.ExtraOriginWeb); v != "https://web.example" {
		t.Errorf("web origin extra = %v; want https://web.example", v)
	}
	if ctx.Zone() != astral.ZoneDevice {
		t.Errorf("zone = %v; want the device zone alone", ctx.Zone())
	}
	if f := ctx.Filters(); len(f) != 2 || f[0] != "a" || f[1] != "b" {
		t.Errorf("filters = %v; want [a b]", f)
	}
}

// TestGuestServeAttachesAPendingQuery: AttachQueryMsg for a pending inbound query
// is acknowledged, hands the guest's conn to the waiting router, and ends Serve
// without reading the conn again.
func TestGuestServeAttachesAPendingQuery(t *testing.T) {
	mod := guestSessionModule(t, newGuestSessionNode(nil), &recordingAuth{})
	queryID := astral.NewNonce()
	pending := &pendingInboundQuery{attach: make(chan io.ReadWriteCloser, 1)}
	mod.pendingInboundQueries.Set(queryID, pending)

	guest, srv, cli := guestSessionPipe(t, mod)
	ch, done := guestSessionStart(t, guest, cli)

	if err := ch.Send(&apphost.AttachQueryMsg{QueryID: queryID}); err != nil {
		t.Fatalf("send: %v", err)
	}

	guestSessionExpect[*astral.Ack](t, ch)
	if err := guestSessionWait(t, done); err != nil {
		t.Fatalf("Serve returned %v; want nil", err)
	}
	if !guest.donated.Load() {
		t.Error("the conn was not marked donated")
	}
	select {
	case conn := <-pending.attach:
		if conn != io.ReadWriteCloser(srv) {
			t.Errorf("attached %v; want the guest's conn", conn)
		}
	default:
		t.Error("no conn reached the pending query")
	}
}

// TestGuestServeDeliversARejectOnlyFromTheNotifiedConnection: RejectIncomingMsg
// reaches the pending query when it comes from the registration connection that
// was told about it, and is dropped from any other connection or for an unknown
// QueryID.
func TestGuestServeDeliversARejectOnlyFromTheNotifiedConnection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		notified  func(*Guest) *channel.Channel
		unknownID bool
		delivered bool
	}{
		{"notified connection", func(g *Guest) *channel.Channel { return g.Channel }, false, true},
		{"another connection", func(*Guest) *channel.Channel { return &channel.Channel{} }, false, false},
		{"unknown query", func(g *Guest) *channel.Channel { return g.Channel }, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := guestSessionModule(t, newGuestSessionNode(nil), &recordingAuth{})
			guest, _, cli := guestSessionPipe(t, mod)
			queryID := astral.NewNonce()
			pending := &pendingInboundQuery{notified: tc.notified(guest), reject: make(chan uint8, 1)}
			if tc.unknownID {
				mod.pendingInboundQueries.Set(astral.NewNonce(), pending)
			} else {
				mod.pendingInboundQueries.Set(queryID, pending)
			}
			ch, _ := guestSessionStart(t, guest, cli)

			if err := ch.Send(&apphost.RejectIncomingMsg{QueryID: queryID, Code: 7}); err != nil {
				t.Fatalf("send reject: %v", err)
			}
			// the protocol error answers a message handled after the reject
			if err := ch.Send(&astral.Ack{}); err != nil {
				t.Fatalf("send ack: %v", err)
			}
			guestSessionExpect[*apphost.ErrorMsg](t, ch)

			select {
			case code := <-pending.reject:
				if !tc.delivered || code != 7 {
					t.Fatalf("pending query was rejected with %d; delivered = %v", code, tc.delivered)
				}
			default:
				if tc.delivered {
					t.Fatal("the reject did not reach the pending query")
				}
			}
		})
	}
}

// TestGuestServeRefusesAnAttachToAnUnknownQuery: AttachQueryMsg for a QueryID
// nobody is waiting on is answered route-not-found, and the session goes on.
func TestGuestServeRefusesAnAttachToAnUnknownQuery(t *testing.T) {
	guest, _, cli := guestSessionPipe(t, guestSessionModule(t, newGuestSessionNode(nil), &recordingAuth{}))
	ch, _ := guestSessionStart(t, guest, cli)

	if err := ch.Send(&apphost.AttachQueryMsg{QueryID: astral.NewNonce()}); err != nil {
		t.Fatalf("send: %v", err)
	}

	if e := guestSessionExpect[*apphost.ErrorMsg](t, ch); e.Code != apphost.ErrCodeRouteNotFound {
		t.Fatalf("answered %q; want %q", e.Code, apphost.ErrCodeRouteNotFound)
	}
	if guest.donated.Load() {
		t.Fatal("the conn was donated to no query")
	}
}
