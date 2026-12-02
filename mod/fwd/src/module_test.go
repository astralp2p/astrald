package fwd

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// note: moduleTestDeadline bounds every blocking wait in this file.
const moduleTestDeadline = 5 * time.Second

// note: moduleTestNew returns a module with a node identity, a Dir resolving only "alice", a context, a server set and a logger.
func moduleTestNew(alice *astral.Identity) *Module {
	nodeID := astral.GenerateIdentity()
	return &Module{
		Deps:    Deps{Dir: stubDir{names: map[string]*astral.Identity{"alice": alice}}},
		node:    stubNode{id: nodeID},
		ctx:     astral.NewContext(context.Background()),
		servers: make(map[*ServerRunner]struct{}),
		log:     log.New(nodeID),
	}
}

func TestCreateServerRejectsURIWithoutProtocol(t *testing.T) {
	mod := moduleTestNew(astral.GenerateIdentity())

	runner, err := mod.createServer("127.0.0.1:80", newRecordingRouter(nil, errors.New("unused")))
	if err == nil || err.Error() != "missing protocol" {
		t.Errorf("err = %v, want %q", err, "missing protocol")
	}
	if runner != nil {
		t.Errorf("runner = %v, want nil", runner)
	}
}

func TestCreateServerRejectsUnsupportedProtocol(t *testing.T) {
	mod := moduleTestNew(astral.GenerateIdentity())

	runner, err := mod.createServer("udp://x", newRecordingRouter(nil, errors.New("unused")))
	if err == nil || err.Error() != "unsupported protocol" {
		t.Errorf("err = %v, want %q", err, "unsupported protocol")
	}
	if runner != nil {
		t.Errorf("runner = %v, want nil", runner)
	}
}

func TestCreateServerAstralResolvesIdentity(t *testing.T) {
	alice := astral.GenerateIdentity()
	mod := moduleTestNew(alice)
	router := newRecordingRouter(nil, errors.New("unused"))

	runner, err := mod.createServer("astral://alice@svc", router)
	if err != nil {
		t.Fatalf("createServer: %v", err)
	}
	srv, ok := runner.Server.(*AstralServer)
	if !ok {
		t.Fatalf("server = %T, want *AstralServer", runner.Server)
	}
	if !srv.identity.IsEqual(alice) {
		t.Errorf("identity = %v, want alice %v", srv.identity, alice)
	}
	if got := runner.String(); got != "astral://svc" {
		t.Errorf("String = %q, want %q", got, "astral://svc")
	}
	if srv.Target() != router {
		t.Error("server target is not the given router")
	}
}

func TestCreateServerAstralUnknownIdentityFails(t *testing.T) {
	mod := moduleTestNew(astral.GenerateIdentity())

	runner, err := mod.createServer("astral://ghost@svc", newRecordingRouter(nil, errors.New("unused")))
	if err == nil {
		t.Fatal("createServer(astral://ghost@svc) returned nil error")
	}
	if runner != nil {
		t.Errorf("runner = %v, want nil", runner)
	}
}

func TestCreateServerTCPBindsAndRejectsHeldAddress(t *testing.T) {
	mod := moduleTestNew(astral.GenerateIdentity())
	router := newRecordingRouter(nil, errors.New("unused"))

	runner, err := mod.createServer("tcp://127.0.0.1:0", router)
	if err != nil {
		t.Fatalf("createServer: %v", err)
	}
	srv, ok := runner.Server.(*TCPServer)
	if !ok {
		t.Fatalf("server = %T, want *TCPServer", runner.Server)
	}
	t.Cleanup(func() { srv.listener.Close() })

	bound := srv.listener.Addr().String()
	second, err := mod.createServer("tcp://"+bound, router)
	if err == nil {
		second.Server.(*TCPServer).listener.Close()
		t.Fatalf("createServer(tcp://%v) on a held address returned nil error", bound)
	}
	if second != nil {
		t.Errorf("runner = %v, want nil", second)
	}
}

func TestCreateForwardReportsTargetParseErrors(t *testing.T) {
	tests := []struct {
		target string
		want   string
	}{
		{"ftp://x", "cannot parse target: unsupported protocol"},
		{"tor://x", "cannot parse target: tor driver not found"},
	}

	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			mod := moduleTestNew(astral.GenerateIdentity())

			err := mod.CreateForward("astral://svc", tt.target)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if errors.Unwrap(err) == nil {
				t.Error("error does not wrap the parse error")
			}
			if n := len(mod.Servers()); n != 0 {
				t.Errorf("servers = %d, want 0", n)
			}
		})
	}
}

func TestCreateForwardReportsServerError(t *testing.T) {
	mod := moduleTestNew(astral.GenerateIdentity())

	err := mod.CreateForward("bad", "astral://svc")
	if err == nil || err.Error() != "cannot create server: missing protocol" {
		t.Fatalf("err = %v, want %q", err, "cannot create server: missing protocol")
	}
	if errors.Unwrap(err) == nil {
		t.Error("error does not wrap the server error")
	}
	if n := len(mod.Servers()); n != 0 {
		t.Errorf("servers = %d, want 0", n)
	}
}

func TestCreateForwardAstralRunnerEndsAndIsRemoved(t *testing.T) {
	mod := moduleTestNew(astral.GenerateIdentity())

	if err := mod.CreateForward("astral://svc", "astral://svc"); err != nil {
		t.Fatalf("CreateForward: %v", err)
	}

	// why: AstralServer.Run returns "obsolete" at once, so the runner's Done closes without a cancel.
	waited := make(chan struct{})
	go func() {
		defer close(waited)
		mod.waitForServers()
	}()
	select {
	case <-waited:
	case <-time.After(moduleTestDeadline):
		t.Fatal("waitForServers did not return")
	}

	// why: runServer deletes the runner after Done closes and after logging, so only polling observes it.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(moduleTestDeadline)
	for len(mod.Servers()) != 0 {
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatalf("servers = %d after the runner ended, want 0", len(mod.Servers()))
		}
	}
}

func TestModuleRunLogsForwardErrorAndReturnsNil(t *testing.T) {
	mod := moduleTestNew(astral.GenerateIdentity())
	mod.config = Config{Forwards: map[string]string{"udp://x": "astral://svc"}}
	ctx, cancel := astral.NewContext(context.Background()).WithCancel()
	cancel()

	errc := make(chan error, 1)
	go func() {
		errc <- mod.Run(ctx)
	}()

	select {
	case err := <-errc:
		if err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
	case <-time.After(moduleTestDeadline):
		t.Fatal("Run did not return after cancel")
	}
	if n := len(mod.Servers()); n != 0 {
		t.Errorf("servers = %d, want 0", n)
	}
}
