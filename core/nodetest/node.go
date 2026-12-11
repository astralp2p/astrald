// Package nodetest runs whole nodes in one test process, wired by the module manager as astrald
// wires them, with tcp listening on free loopback ports.
//
// note: nodetest imports mod/all, which imports every module. A module test that uses it lives in
// the module's external test package (package <pkg>_test); a white-box module test that imports
// it is an import cycle.
package nodetest

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	apphostclient "github.com/astralp2p/astral-go/lib/apphost"
	"github.com/astralp2p/astrald/core"
	_ "github.com/astralp2p/astrald/mod/all"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/resources"
)

// modules is the module set of a test node: tcp, no kcp.
const modules = "apphost, auth, bip137sig, crypto, dir, ether, events, exonet, fs, ip, nearby, nodes, " +
	"objects, scheduler, secp256k1, services, shell, sys, tcp, tree, user, vfs"

// Timeout bounds each wait of a test node; a link over loopback forms in well under a second.
const Timeout = 20 * time.Second

// listeners numbers the in-memory apphost listeners, which share one namespace in a process.
var listeners atomic.Uint64

var loopback = ip.IP(net.IPv4(127, 0, 0, 1).To4())

// Config maps a module name to the yaml lines of its config file, <module>.yaml.
//
// note: the user and apphost entries are required, even when empty: nodetest has no default for
// either, so a test states the config it relies on.
// note: nodetest writes its own lines ahead of the given ones: the module list in node.yaml,
// listen and bind_http in apphost.yaml, listen in ether.yaml and listen_port in tcp.yaml.
type Config map[string]string

// Node is a running node of a test. It stops when the test ends.
type Node struct {
	*core.Node

	t      testing.TB
	config Config
	root   string // note: the config files; the data is in root/data
	key    *crypto.PrivateKey
	port   int
	stop   func() // note: ends the node and waits for it; safe to call twice
}

// Run runs a fresh node with config and tcp on a free port. A Config without a required
// module entry is a test error.
func Run(t testing.TB, config Config) *Node {
	t.Helper()

	for _, module := range []string{"user", "apphost"} {
		if _, ok := config[module]; !ok {
			t.Fatalf("nodetest: no %v config", module)
		}
	}

	n := &Node{t: t, config: config, root: t.TempDir(), key: secp256k1.New()}
	var buf bytes.Buffer
	if _, err := astral.Encode(&buf, n.key, astral.Canonical()); err != nil {
		t.Fatalf("encode node key: %v", err)
	}
	if err := nodeResources(t, n.root).WriteData("node_key", buf.Bytes()); err != nil {
		t.Fatalf("write node key: %v", err)
	}

	n.start(freePort(t))
	return n
}

// Stop ends the node of n and waits for it. Restart runs it again.
func (n *Node) Stop() {
	n.stop()
}

// Restart stops n, unless Stop has, and runs its node again, with the same key, config and
// data, on a free tcp port other than its old one.
func (n *Node) Restart() {
	n.t.Helper()

	n.stop()
	port := freePort(n.t)
	for port == n.port {
		port = freePort(n.t)
	}
	n.start(port)
}

// Port returns the tcp port n listens on.
func (n *Node) Port() int { return n.port }

// Config returns the text of the config file of module that n runs with, or "" when n has none.
func (n *Node) Config(module string) string {
	n.t.Helper()

	b, err := os.ReadFile(filepath.Join(n.root, module+".yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		n.t.Fatalf("read the %v config: %v", module, err)
	}
	return string(b)
}

// User returns a user client of n that calls as caller.
func (n *Node) User(caller *astral.Identity) *userClient.Client {
	return userClient.New(n.Identity(), core.NewClientAs(n.Node, caller))
}

// Bootstrap claims n with user.bootstrap as the node itself: generated words when words is
// empty, else the given words.
func (n *Node) Bootstrap(words string) *user.BootstrapResult {
	n.t.Helper()

	ctx, cancel := astral.NewContext(nil).WithTimeout(Timeout)
	defer cancel()
	res, err := n.User(n.Identity()).Bootstrap(ctx, words, "")
	if err != nil {
		n.t.Fatalf("user.bootstrap on %v: %v", n.Identity(), err)
	}
	return res
}

// AddEndpoint gives n the tcp endpoint of peer, so that a link task or a query of n dials peer
// there.
func (n *Node) AddEndpoint(peer *Node) {
	n.t.Helper()

	e := &tcp.Endpoint{IP: loopback, Port: astral.Uint16(peer.port)}
	err := n.Modules().Find("nodes").(nodesmod.Module).AddEndpoint(peer.Identity(), nodes.NewEndpointWithTTL(e))
	if err != nil {
		n.t.Fatalf("add the endpoint of %v: %v", peer.Identity(), err)
	}
}

// IsLinked reports whether n holds a link to peer.
func (n *Node) IsLinked(peer *astral.Identity) bool {
	return n.Modules().Find("nodes").(nodesmod.Module).IsLinked(peer)
}

// InSwarm reports whether n counts peer as a member of its local swarm, which is when its
// link task for peer runs.
func (n *Node) InSwarm(peer *astral.Identity) bool {
	swarm := n.Modules().Find("user").(usermod.Module).LocalSwarm()
	return slices.ContainsFunc(swarm, peer.IsEqual)
}

// StopLinkRetryTicks makes every link task of n wait its backoff forever, so only a wake relinks.
func (n *Node) StopLinkRetryTicks() {
	n.Modules().Find("nodes").(interface {
		SetLinkRetryClock(func(time.Duration) <-chan time.Time)
	}).SetLinkRetryClock(func(time.Duration) <-chan time.Time { return nil })
}

// WaitFor polls cond until it holds or Timeout passes, and returns how long it took.
func WaitFor(t testing.TB, what string, cond func() bool) time.Duration {
	t.Helper()

	start := time.Now()
	for time.Since(start) < Timeout {
		if cond() {
			return time.Since(start)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%v: not within %v", what, Timeout)
	return 0
}

// start writes the config files of n with tcp on port and runs the node of n.key until the
// test ends.
func (n *Node) start(port int) {
	n.t.Helper()

	endpoint := fmt.Sprintf("memu:nodetest-%d", listeners.Add(1))
	for module, body := range n.files(port, endpoint) {
		if err := os.WriteFile(filepath.Join(n.root, module+".yaml"), []byte(body), 0600); err != nil {
			n.t.Fatalf("write the %v config: %v", module, err)
		}
	}

	node, err := core.NewNode(secp256k1.Identity(secp256k1.PublicKey(n.key)), nodeResources(n.t, n.root))
	if err != nil {
		n.t.Fatalf("new node: %v", err)
	}

	// fixme: the nodes of one process share astrald.Default(), which core.Node.Run sets, so a
	// module call through it leaves through the last-started node, not its own.
	run := func(ctx *astral.Context) error { return node.Run(ctx) }
	stop := launch(n.t, run, func(ctx *astral.Context) bool { return acceptsSession(ctx, endpoint) })
	n.Node, n.port, n.stop = node, port, stop
}

// files returns the config files of n by module, with tcp on port and apphost on endpoint.
func (n *Node) files(port int, endpoint string) map[string]string {
	files := map[string]string{
		"node":    "modules: [" + modules + "]\n",
		"apphost": fmt.Sprintf("listen: [%q]\nbind_http: \"\"\n", endpoint),
		"ether":   "listen: false\n",
		"tcp":     fmt.Sprintf("listen_port: %d\n", port),
	}
	for module, body := range n.config {
		files[module] += body
	}
	return files
}

// freePort returns a tcp port no listener holds now, never a default port.
func freePort(t testing.TB) int {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// launch runs run until the test ends and returns once ready reports true. It fails t when run
// returns first, with the error run returned, and when ready does not report true within Timeout.
// It returns the stop func, which it also registers as a cleanup of t: stop cancels run and waits
// for it to return, and is safe to call twice.
//
// why done is closed, not sent on: a wait that saw run return must not take the one value the
// cleanup's stop waits for, or the cleanup blocks until the go test timeout.
func launch(t testing.TB, run func(*astral.Context) error, ready func(*astral.Context) bool) (stop func()) {
	t.Helper()

	ctx, cancel := astral.NewContext(nil).WithCancel()
	done := make(chan struct{})
	var runErr error
	go func() {
		runErr = run(ctx)
		close(done)
	}()
	stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)

	deadline := time.Now().Add(Timeout)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			t.Fatalf("the node ended: %v", runErr)
		default:
		}
		if ready(ctx) {
			return stop
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the node did not run")
	return stop
}

// acceptsSession reports whether apphost on endpoint accepts a session.
// why apphost: modules run only after every module loaded its dependencies.
func acceptsSession(ctx *astral.Context, endpoint string) bool {
	host, err := apphostclient.Connect(ctx, endpoint)
	if err != nil {
		return false
	}
	host.Close()
	return true
}

// nodeResources returns the resources of a node: the config in root, the data in root/data.
func nodeResources(t testing.TB, root string) *resources.FileResources {
	t.Helper()

	res, err := resources.NewFileResources(root, false)
	if err != nil {
		t.Fatalf("resources: %v", err)
	}
	dataRoot := filepath.Join(root, "data")
	if err := os.MkdirAll(dataRoot, 0700); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	if err := res.SetDataRoot(dataRoot); err != nil {
		t.Fatalf("data root: %v", err)
	}
	return res
}
