package mcp

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	messagingmod "github.com/astralp2p/astrald/mod/messaging"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// note: toolWaitProgressMessaging is fakeMessaging whose Wait reports one interval
// of the park through the reporter it is handed, as messaging does while it
// holds a park.
type toolWaitProgressMessaging struct {
	*fakeMessaging

	spent, granted time.Duration

	// note: handed answers whether Wait was handed a reporter.
	handed atomic.Bool
}

func (f *toolWaitProgressMessaging) Wait(ctx context.Context, owner *astral.Identity, req messaging.WaitRequest, progress messagingmod.ProgressFunc) (*messaging.WaitResult, error) {
	f.handed.Store(progress != nil)
	if progress != nil {
		progress(f.spent, f.granted)
	}
	return f.fakeMessaging.Wait(ctx, owner, req, progress)
}

// note: toolWaitProgressSession serves the wait tool of mod, bound to owner, to a
// client over in-memory transports, and sends every progress notification the
// client receives to notes.
func toolWaitProgressSession(t *testing.T, mod *Module, owner *astral.Identity, notes chan<- *mcpsdk.ProgressNotificationParams) *mcpsdk.ClientSession {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "astrald", Version: "0"}, nil)
	mcpsdk.AddTool(server, &mcpsdk.Tool{Name: toolWait}, mod.waitTool(owner))

	serverT, clientT := mcpsdk.NewInMemoryTransports()
	ss, err := server.Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { ss.Close() })

	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test", Version: "0"}, &mcpsdk.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcpsdk.ProgressNotificationClientRequest) {
			// why: the handler runs on the client's read path, and a test that
			// stopped reading must not stall it.
			select {
			case notes <- req.Params:
			default:
			}
		},
	})
	cs, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })

	return cs
}

// note: a held park is reported to the token the caller named, over the session the
// call came in on, as the seconds spent of the seconds granted.
func TestWaitProgressNotifiesTheNamedToken(t *testing.T) {
	mod, msg := testAgentModule(t)
	owner := astral.GenerateIdentity()
	parker := &toolWaitProgressMessaging{fakeMessaging: msg, spent: time.Second, granted: 4 * time.Second}
	mod.Messaging = parker

	notes := make(chan *mcpsdk.ProgressNotificationParams, 8)
	cs := toolWaitProgressSession(t, mod, owner, notes)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	params := &mcpsdk.CallToolParams{Name: toolWait, Arguments: map[string]any{}}
	params.SetProgressToken("tok")
	res, err := cs.CallTool(ctx, params)
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if res.IsError {
		t.Fatalf("the wait answered an error: %+v", res.Content)
	}
	if !parker.handed.Load() {
		t.Fatal("a caller that named a token handed messaging no reporter")
	}

	select {
	case p := <-notes:
		switch {
		case p.ProgressToken != "tok":
			t.Fatalf("progress named token %v, want tok", p.ProgressToken)
		case p.Progress != 1 || p.Total != 4:
			t.Fatalf("progress %v of %v, want 1 of 4", p.Progress, p.Total)
		case p.Message != "waiting for mail":
			t.Fatalf("progress message %q", p.Message)
		}
	case <-ctx.Done():
		t.Fatal("no progress notification reached the client")
	}

	// note: one reported interval yields exactly one notification.
	select {
	case p := <-notes:
		t.Fatalf("a second progress notification reached the client: %+v", p)
	default:
	}

	msg.checkCalledAs(t, owner)
}

// note: a live call that names no progress token hands messaging no reporter.
func TestWaitProgressWithoutATokenHandsNoReporter(t *testing.T) {
	mod, msg := testAgentModule(t)
	owner := astral.GenerateIdentity()
	parker := &toolWaitProgressMessaging{fakeMessaging: msg, spent: time.Second, granted: 4 * time.Second}
	mod.Messaging = parker

	cs := toolWaitProgressSession(t, mod, owner, make(chan *mcpsdk.ProgressNotificationParams, 8))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{Name: toolWait, Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if res.IsError {
		t.Fatalf("the wait answered an error: %+v", res.Content)
	}
	if parker.handed.Load() {
		t.Fatal("a caller that named no token handed messaging a reporter")
	}
	msg.checkCalledAs(t, owner)
}

// note: a since the caller invented is refused before the park: messaging is never
// asked to wait.
func TestWaitToolRefusesAnInventedSince(t *testing.T) {
	mod, msg := testAgentModule(t)
	wait := mod.waitTool(astral.GenerateIdentity())

	_, _, err := wait(context.Background(), nil, waitIn{Since: "abc"})
	const want = `since is a cursor a previous answer gave you, not "abc"`
	if err == nil || err.Error() != want {
		t.Fatalf("wait: %v, want %v", err, want)
	}

	msg.mu.Lock()
	defer msg.mu.Unlock()
	if len(msg.callers) != 0 {
		t.Fatalf("messaging was called %v times for a refused since", len(msg.callers))
	}
}
