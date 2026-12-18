package apphost

import (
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
