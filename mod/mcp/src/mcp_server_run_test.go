package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/ipc"
	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// note: mcpServerRunLine joins the objects of a log entry into the line it prints.
func mcpServerRunLine(e *log.Entry) string {
	var line string
	for _, obj := range e.Objects {
		line += astral.Stringify(obj)
	}
	return line
}

// note: an empty bind disables MCP: Run answers nil at once on a context that is
// still live, so nothing was bound and nothing waits on the context.
func TestMCPServerRunWithoutBindReturnsNil(t *testing.T) {
	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()

	mod := &Module{config: Config{BindMCP: ""}, log: testLogger()}

	done := make(chan error, 1)
	go func() { done <- NewMCPServer(mod).Run(ctx) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run with no bind held a live context")
	}
}

// note: a bind address the listener cannot take fails Run with the listener's error
// and logs the bind at level 0.
func TestMCPServerRunBindFailureReturnsTheError(t *testing.T) {
	entries := make(entryChan, 8)
	l := &log.Logger{}
	l.AddLogger(entries)

	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()

	mod := &Module{config: Config{BindMCP: "nope:addr"}, log: l}

	done := make(chan error, 1)
	go func() { done <- NewMCPServer(mod).Run(ctx) }()

	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("run with an unusable bind held a live context")
	}
	if !errors.Is(err, ipc.ErrUnsupportedProtocol) {
		t.Fatalf("run: %v, want %v", err, ipc.ErrUnsupportedProtocol)
	}

	var logged bool
	for n := len(entries); n > 0; n-- {
		e := <-entries
		line := mcpServerRunLine(e)
		if strings.Contains(line, "bind") &&
			strings.Contains(line, "nope:addr") &&
			strings.Contains(line, ipc.ErrUnsupportedProtocol.Error()) {
			logged = true
			if e.Level != 0 {
				t.Errorf("the bind failure logged at level %v, want 0", e.Level)
			}
		}
	}
	if !logged {
		t.Fatal("the bind failure was not logged")
	}
}

// note: a request that reached getServer without passing the bearer check carries
// no token info, and is served no MCP server.
func TestGetServerWithoutTokenInfoAnswersNil(t *testing.T) {
	srv := NewMCPServer(&Module{})

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	if s := srv.getServer(req); s != nil {
		t.Fatal("a request with no token info was served an MCP server")
	}
}

// note: token info whose identity is not an *astral.Identity names no agent to bind
// the tools to, and is served no MCP server.
func TestGetServerWithAnUnparsedIdentityAnswersNil(t *testing.T) {
	srv := NewMCPServer(&Module{})

	verifier := func(context.Context, string, *http.Request) (*sdkauth.TokenInfo, error) {
		return &sdkauth.TokenInfo{
			Extra:      map[string]any{"identity": "not-an-identity"},
			Expiration: time.Now().Add(time.Minute),
		}, nil
	}

	var reached bool
	var got *mcpsdk.Server
	h := sdkauth.RequireBearerToken(verifier, nil)(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		reached = true
		got = srv.getServer(req)
	}))

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Authorization", "Bearer any-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if !reached {
		t.Fatalf("the bearer check refused the request with %v", rec.Code)
	}
	if got != nil {
		t.Fatal("token info naming no identity was served an MCP server")
	}
}
