package main

import (
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

// helloConn is the client end of an in-memory connection to a fake node.
type helloConn struct {
	r      *io.PipeReader
	w      *io.PipeWriter
	local  *astral.Identity
	remote *astral.Identity
}

func (c *helloConn) Read(b []byte) (int, error)  { return c.r.Read(b) }
func (c *helloConn) Write(b []byte) (int, error) { return c.w.Write(b) }
func (c *helloConn) LocalIdentity() *astral.Identity {
	return c.local
}
func (c *helloConn) RemoteIdentity() *astral.Identity {
	return c.remote
}
func (c *helloConn) Close() error {
	c.r.Close()
	return c.w.Close()
}

// helloRouter stands in for the node: every routed query is served over io.Pipe
// by the handler the test installed.
type helloRouter struct {
	guest, host *astral.Identity

	mu      sync.Mutex
	handler func(*channel.Channel)
	err     error
	queries []string
}

func (r *helloRouter) GuestID() *astral.Identity { return r.guest }
func (r *helloRouter) HostID() *astral.Identity  { return r.host }

func (r *helloRouter) RouteQuery(_ *astral.Context, q *astral.InFlightQuery) (astral.Conn, error) {
	r.mu.Lock()
	handler, err := r.handler, r.err
	r.queries = append(r.queries, q.QueryString.String())
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}

	toServerR, toServerW := io.Pipe()
	toClientR, toClientW := io.Pipe()

	server := &helloConn{r: toServerR, w: toClientW, local: r.host, remote: r.guest}
	go func() {
		defer server.Close()
		handler(channel.New(server))
	}()

	return &helloConn{r: toClientR, w: toServerW, local: r.guest, remote: r.host}, nil
}

var (
	helloRouterOnce sync.Once
	helloFake       = &helloRouter{guest: astral.GenerateIdentity(), host: astral.GenerateIdentity()}
)

// installHelloRouter routes the default astrald client to the fake node, which
// serves handler, and returns the fake.
//
// why: the objects client caches the default astrald client on first use, so
// the default is set once per process and each test swaps only the handler.
func installHelloRouter(t *testing.T, handler func(*channel.Channel), routeErr error) *helloRouter {
	t.Helper()

	helloRouterOnce.Do(func() { astrald.SetDefault(astrald.New(helloFake)) })

	helloFake.mu.Lock()
	helloFake.handler, helloFake.err, helloFake.queries = handler, routeErr, nil
	helloFake.mu.Unlock()
	t.Cleanup(func() {
		helloFake.mu.Lock()
		helloFake.handler, helloFake.err = nil, nil
		helloFake.mu.Unlock()
	})

	return helloFake
}

// helloEcho echoes the first object back unchanged.
func helloEcho(ch *channel.Channel) {
	obj, err := ch.Receive()
	if err != nil {
		return
	}
	ch.Send(obj)
}

// helloHold reads the greeting and keeps the connection open until the client
// closes it.
func helloHold(ch *channel.Channel) {
	if _, err := ch.Receive(); err != nil {
		return
	}
	ch.Receive()
}

func cancelledContext() *astral.Context {
	ctx, cancel := astral.NewContext(nil).WithCancel()
	cancel()
	return ctx
}

// helloReply answers the first object with reply.
func helloReply(reply astral.Object) func(*channel.Channel) {
	return func(ch *channel.Channel) {
		if _, err := ch.Receive(); err != nil {
			return
		}
		ch.Send(reply)
	}
}

func TestHelloSendsGreetingForName(t *testing.T) {
	op, err := routing.NewOp((&App{}).Hello)
	if err != nil {
		t.Fatal(err)
	}

	q := astral.Launch(query.New(astral.GenerateIdentity(), astral.GenerateIdentity(), "hello", map[string]string{"name": "bob"}))
	conn, err := query.RouteInFlight(astral.NewContext(nil), op, q)
	if err != nil {
		t.Fatalf("hello = %v, want accepted", err)
	}
	defer conn.Close()

	obj, err := channel.New(conn).Receive()
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	g, ok := obj.(*Greeting)
	if !ok {
		t.Fatalf("received %T, want *Greeting", obj)
	}
	if g.Recipient != "bob" || g.Message != "hello, bob!" {
		t.Fatalf("greeting = %+v, want Recipient bob and Message \"hello, bob!\"", g)
	}
}

func TestVerifyGreetingSucceedsWhenTheNodeEchoesTheGreeting(t *testing.T) {
	fake := installHelloRouter(t, helloEcho, nil)

	if err := verifyGreeting(astral.NewContext(nil)); err != nil {
		t.Fatalf("verifyGreeting = %v, want nil", err)
	}

	if len(fake.queries) != 1 || !strings.HasPrefix(fake.queries[0], "objects.echo") || !strings.Contains(fake.queries[0], "strict") {
		t.Fatalf("routed queries = %q, want one strict objects.echo", fake.queries)
	}
}

func TestVerifyGreetingFailures(t *testing.T) {
	tests := []struct {
		name     string
		handler  func(*channel.Channel)
		routeErr error
		ctx      *astral.Context
		want     string
	}{
		{
			name:     "echo cannot be opened",
			routeErr: errors.New("no route"),
			want:     "verify: open echo: no route",
		},
		{
			name:    "echo rejects the greeting",
			handler: helloReply(astral.NewError("bad")),
			want:    "verify: echo rejected: bad",
		},
		{
			name:    "context ends before the node answers",
			handler: helloHold,
			ctx:     cancelledContext(),
			want:    "verify: receive: ",
		},
		{
			name:    "node never reads the greeting",
			handler: func(*channel.Channel) {},
			want:    "verify: send: ",
		},
		{
			name:    "echo returns another type",
			handler: helloReply(astral.NewString8("hello astral!")),
			want:    "verify: got *astral.String8, want *Greeting",
		},
		{
			name: "echo returns other fields",
			handler: helloReply(&Greeting{
				Recipient: astral.String8("astrald"),
				Message:   astral.String16("hello world!"),
			}),
			want: "verify: data mismatch: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installHelloRouter(t, tt.handler, tt.routeErr)

			ctx := tt.ctx
			if ctx == nil {
				ctx = astral.NewContext(nil)
			}

			err := verifyGreeting(ctx)
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Fatalf("verifyGreeting = %v, want error starting %q", err, tt.want)
			}
		})
	}
}
