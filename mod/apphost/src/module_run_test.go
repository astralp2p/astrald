package apphost

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/ipc"
	"github.com/astralp2p/astrald/mod/objects/mem"
)

// runGuard bounds a wait on a goroutine that must finish; it is a failure bound, not a synchronization delay.
const runGuard = 10 * time.Second

// runSocketDir returns a directory short enough for a unix socket path (sun_path is 104 bytes on darwin).
func runSocketDir(t *testing.T) string {
	t.Helper()

	dir, err := os.MkdirTemp("", "ah")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// runLogLines is the text of every entry mod's logger received, in order.
func runLogLines(entries entryChan) []string {
	var lines []string
	for n := len(entries); n > 0; n-- {
		e := <-entries
		var line string
		for _, obj := range e.Objects {
			line += astral.Stringify(obj)
		}
		lines = append(lines, line)
	}
	return lines
}

// runLogger returns a logger that forwards every entry to the returned channel.
func runLogger() (*log.Logger, entryChan) {
	entries := make(entryChan, 64)
	l := &log.Logger{}
	l.AddLogger(entries)
	return l, entries
}

// TestRunReturnsOnceTheContextEnds: with no listener and no HTTP bind, Run starts its workers, finds
// every one finished, and returns nil. It leaves a context that includes the network zone.
func TestRunReturnsOnceTheContextEnds(t *testing.T) {
	repo := mem.New("run", 0)
	mod := &Module{
		config: Config{Workers: 2},
		Deps:   Deps{Objects: gatewayObjects{repo: repo}},
		log:    log.New(nil),
	}

	ctx, cancel := astral.NewContext(nil).WithZone(astral.ZoneDevice).WithCancel()
	cancel()

	done := make(chan error, 1)
	go func() { done <- mod.Run(ctx) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(runGuard):
		t.Fatal("Run did not return")
	}

	if !mod.ctx.Zone().Is(astral.ZoneNetwork) {
		t.Errorf("Run context zone = %v; want it to include the network zone", mod.ctx.Zone())
	}
	if mod.ctx.Zone().Is(astral.ZoneVirtual) {
		t.Errorf("Run context zone = %v; want only the zones the caller gave plus the network", mod.ctx.Zone())
	}
}

// TestRunServesTheDefaultNumberOfConnections: with no workers key, Run greets 256 connections that all
// stay open.
func TestRunServesTheDefaultNumberOfConnections(t *testing.T) {
	const want = 256
	if got := defaultConfig().Workers; got != want {
		t.Fatalf("the default of workers is %v; want %v", got, want)
	}

	endpoint := "memu:" + t.Name()
	mod, _ := gateModule(t, user.StateFresh)
	mod.log = log.New(nil)
	mod.Objects = gatewayObjects{repo: mem.New("run", 0)}
	mod.config = Config{Workers: defaultConfig().Workers, Listen: []string{endpoint}}

	ctx, cancel := astral.NewContext(nil).WithCancel()
	done := make(chan error, 1)
	go func() { done <- mod.Run(ctx) }()

	for i := 1; i <= want; i++ {
		conn := dialRun(t, endpoint)
		defer conn.Close()
		if err := conn.SetReadDeadline(time.Now().Add(runGuard)); err != nil {
			t.Fatalf("conn %d: set the deadline: %v", i, err)
		}
		if _, err := channel.New(conn).Receive(); err != nil {
			t.Fatalf("conn %d of %d got no greeting: %v", i, want, err)
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(runGuard):
		t.Fatal("Run did not return")
	}
}

// dialRun dials endpoint until Run listens on it.
func dialRun(t *testing.T, endpoint string) net.Conn {
	t.Helper()

	for deadline := time.Now().Add(runGuard); ; time.Sleep(time.Millisecond) {
		conn, err := ipc.Dial(endpoint)
		if err == nil {
			return conn
		}
		if time.Now().After(deadline) {
			t.Fatalf("dial %v: %v", endpoint, err)
		}
	}
}

func TestRunModuleAccessors(t *testing.T) {
	mod := &Module{}

	if got := mod.Router(); got != &mod.router {
		t.Errorf("Router() = %p; want the module's own router %p", got, &mod.router)
	}
	if got := mod.String(); got != "apphost" {
		t.Errorf("String() = %q; want %q", got, "apphost")
	}
	if got := mod.RoutingPriority(); got != astral.RoutingPriorityHigh {
		t.Errorf("RoutingPriority() = %v; want %v", got, astral.RoutingPriorityHigh)
	}
}

// TestListenBindsWhatItCanAndFansInConns: an endpoint with an unknown protocol is logged and skipped. The
// unix endpoint listens, getListeners names it, and a client that dials it yields a conn on the channel.
func TestListenBindsWhatItCanAndFansInConns(t *testing.T) {
	path := filepath.Join(runSocketDir(t), "a.sock")
	logger, entries := runLogger()
	mod := &Module{config: Config{Listen: []string{"bogus:x", "unix:" + path}}, log: logger}

	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()

	conns := mod.listen(ctx)

	if len(mod.listeners) != 1 {
		t.Fatalf("%d listeners; want 1", len(mod.listeners))
	}
	if got, want := mod.getListeners(), "unix:"+path; got != want {
		t.Errorf("getListeners() = %q; want %q", got, want)
	}

	var skipped bool
	for _, line := range runLogLines(entries) {
		if strings.Contains(line, "listener bogus:x error") {
			skipped = true
		}
	}
	if !skipped {
		t.Errorf("no log line names the skipped endpoint bogus:x")
	}

	client, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	select {
	case conn, ok := <-conns:
		if !ok {
			t.Fatal("the conns channel closed before it yielded the accepted conn")
		}
		conn.Close()
	case <-time.After(runGuard):
		t.Fatal("no conn arrived on the channel")
	}
}

// TestListenClosesEveryListenerWhenTheContextEnds: cancelling the context closes the listeners, so the
// channel closes and a client no longer connects.
func TestListenClosesEveryListenerWhenTheContextEnds(t *testing.T) {
	dir := runSocketDir(t)
	paths := []string{filepath.Join(dir, "a.sock"), filepath.Join(dir, "b.sock")}
	mod := &Module{
		config: Config{Listen: []string{"unix:" + paths[0], "unix:" + paths[1]}},
		log:    log.New(nil),
	}

	ctx, cancel := astral.NewContext(nil).WithCancel()
	conns := mod.listen(ctx)

	if got, want := mod.getListeners(), "unix:"+paths[0]+";unix:"+paths[1]; got != want {
		t.Fatalf("getListeners() = %q; want %q", got, want)
	}

	cancel()

	select {
	case conn, ok := <-conns:
		if ok {
			conn.Close()
			t.Fatal("the channel yielded a conn after the context ended")
		}
	case <-time.After(runGuard):
		t.Fatal("the channel stayed open after the context ended")
	}

	for _, path := range paths {
		if c, err := net.Dial("unix", path); err == nil {
			c.Close()
			t.Errorf("dial %v succeeded after the context ended", path)
		}
	}
}

func TestListenWithoutEndpointsClosesTheChannel(t *testing.T) {
	mod := &Module{log: log.New(nil)}

	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()

	select {
	case conn, ok := <-mod.listen(ctx):
		if ok {
			conn.Close()
			t.Fatal("the channel yielded a conn with no listener")
		}
	case <-time.After(runGuard):
		t.Fatal("the channel stayed open with no listener")
	}

	if got := mod.getListeners(); got != "" {
		t.Errorf("getListeners() = %q; want it empty", got)
	}
}

// workerModule is a module whose guests are served over conns, which the test fills and closes.
func workerModule(t *testing.T, conns <-chan net.Conn) (*Module, entryChan) {
	t.Helper()

	mod, _ := gateModule(t, user.StateFresh)
	logger, entries := runLogger()
	mod.log = logger
	mod.conns = conns
	return mod, entries
}

// serveErrors counts the lines the worker logged for a failed Serve.
func serveErrors(entries entryChan) int {
	var n int
	for _, line := range runLogLines(entries) {
		if strings.Contains(line, "serve error") {
			n++
		}
	}
	return n
}

// requireClosedByWorker fails unless the server end of a pipe was closed locally, which the worker does.
// why: net.Pipe reports io.EOF when only the peer closed and io.ErrClosedPipe once this end is closed,
// so a worker that forgot to close the conn is told apart from one whose client merely left.
func requireClosedByWorker(t *testing.T, name string, srv net.Conn) {
	t.Helper()

	if _, err := srv.Read(make([]byte, 1)); err != io.ErrClosedPipe {
		t.Errorf("%s: read after the worker returned = %v; want io.ErrClosedPipe (conn left open by the worker)", name, err)
	}
}

// TestWorkerServesEveryConnAndReturnsWhenConnsCloses: a guest that reads its welcome and leaves is served and
// its conn closed; the worker returns nil once the channel closes, logging nothing.
func TestWorkerServesEveryConnAndReturnsWhenConnsCloses(t *testing.T) {
	conns := make(chan net.Conn, 2)
	mod, entries := workerModule(t, conns)

	var servers []net.Conn
	for i := 0; i < 2; i++ {
		srv, cli := net.Pipe()
		servers = append(servers, srv)
		conns <- srv

		go func() {
			defer cli.Close()
			if _, err := channel.New(cli).Receive(); err != nil {
				t.Errorf("host info: %v", err)
			}
		}()
	}
	close(conns)

	if err := mod.worker(astral.NewContext(nil)); err != nil {
		t.Fatalf("worker: %v", err)
	}

	for i, srv := range servers {
		requireClosedByWorker(t, fmt.Sprintf("conn %d", i), srv)
	}
	if n := serveErrors(entries); n != 0 {
		t.Errorf("worker logged %d serve errors for guests that left cleanly", n)
	}
}

// TestWorkerClosesAServedConnWhenTheContextEnds: a guest that is silent keeps Serve blocked in Receive;
// cancelling the context closes the conn, Serve returns, and that is not logged as an error.
func TestWorkerClosesAServedConnWhenTheContextEnds(t *testing.T) {
	conns := make(chan net.Conn, 1)
	mod, entries := workerModule(t, conns)

	srv, cli := net.Pipe()
	defer cli.Close()
	conns <- srv

	ctx, cancel := astral.NewContext(nil).WithCancel()
	done := make(chan error, 1)
	go func() { done <- mod.worker(ctx) }()

	// note: the welcome was read, so Serve has passed Send and waits in Receive
	if obj, err := channel.New(cli).Receive(); err != nil {
		t.Fatalf("host info: %v", err)
	} else if _, ok := obj.(*apphost.HostInfoMsg); !ok {
		t.Fatalf("first message %v; want host_info_msg", obj)
	}

	cancel()
	close(conns)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("worker: %v", err)
		}
	case <-time.After(runGuard):
		t.Fatal("worker did not return after the context ended")
	}

	if _, err := cli.Read(make([]byte, 1)); err == nil {
		t.Error("the client still reads from a conn the worker should have closed")
	}
	if n := serveErrors(entries); n != 0 {
		t.Errorf("worker logged %d serve errors for a context that ended", n)
	}
}

// TestWorkerLogsAServeErrorAndTakesTheNextConn: a guest whose stream does not decode ends its own Serve with
// an error that the worker logs; the worker still serves the conn after it.
func TestWorkerLogsAServeErrorAndTakesTheNextConn(t *testing.T) {
	conns := make(chan net.Conn, 2)
	mod, entries := workerModule(t, conns)

	bad, badCli := net.Pipe()
	good, goodCli := net.Pipe()
	conns <- bad
	conns <- good
	close(conns)

	go func() {
		defer badCli.Close()
		if _, err := channel.New(badCli).Receive(); err != nil {
			t.Errorf("host info: %v", err)
			return
		}
		// note: a frame that announces more bytes than follow, then a close
		badCli.Write([]byte{0xff, 0xff, 0xff, 0xff, 0x01})
	}()

	welcomed := make(chan struct{})
	go func() {
		defer goodCli.Close()
		if _, err := channel.New(goodCli).Receive(); err != nil {
			t.Errorf("host info: %v", err)
		}
		close(welcomed)
	}()

	if err := mod.worker(astral.NewContext(nil)); err != nil {
		t.Fatalf("worker: %v", err)
	}

	select {
	case <-welcomed:
	case <-time.After(runGuard):
		t.Fatal("the conn after the failed one was never served")
	}
	requireClosedByWorker(t, "failed conn", bad)
	requireClosedByWorker(t, "next conn", good)
	if n := serveErrors(entries); n != 1 {
		t.Errorf("worker logged %d serve errors; want 1", n)
	}
}
