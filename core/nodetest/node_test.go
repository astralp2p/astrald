package nodetest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/core"
)

// config is the smallest Config a test node runs with: module defaults for user and apphost.
var config = Config{"user": "", "apphost": ""}

// A file written under the data root is there after a restart, and the node keeps its identity
// while its tcp.yaml names the new port.
func TestNodeRestartKeepsDataRoot(t *testing.T) {
	n := Run(t, config)
	id, oldPort := n.Identity(), n.Port()
	path := filepath.Join(n.root, "data", "kept")
	if err := os.WriteFile(path, []byte("kept"), 0600); err != nil {
		t.Fatalf("write %v: %v", path, err)
	}

	n.Restart()

	if b, err := os.ReadFile(path); err != nil || string(b) != "kept" {
		t.Fatalf("after the restart, %v reads %q, %v; want %q", path, b, err, "kept")
	}
	if !n.Identity().IsEqual(id) {
		t.Fatalf("restarted as %v; want %v", n.Identity(), id)
	}
	if want := fmt.Sprintf("listen_port: %d\n", n.Port()); n.Port() == oldPort || !strings.Contains(n.Config("tcp"), want) {
		t.Fatalf("restarted on port %v (was %v) with tcp.yaml %q; want a new port in it", n.Port(), oldPort, n.Config("tcp"))
	}
}

// A Config without a user or an apphost entry is a test error that names the missing module.
func TestNodeConfigIsRequired(t *testing.T) {
	for _, missing := range []string{"user", "apphost"} {
		incomplete := Config{}
		for module, body := range config {
			if module != missing {
				incomplete[module] = body
			}
		}

		ft := &fatalT{TB: t}
		done := make(chan struct{})
		go func() {
			defer close(done)
			Run(ft, incomplete)
		}()
		<-done
		if !strings.Contains(ft.fatal, missing) {
			t.Errorf("Run without %v: test error %q; want one that names %v", missing, ft.fatal, missing)
		}
	}
}

// A query of a to b links them over the endpoint AddEndpoint gave a, and only then.
func TestAddEndpointLetsAQueryLink(t *testing.T) {
	a, b := Run(t, config), Run(t, config)
	info := func() error {
		ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(Timeout)
		defer cancel()
		_, err := userClient.New(b.Identity(), core.NewClientAs(a.Node, a.Identity())).Info(ctx)
		return err
	}

	if err := info(); err == nil || a.IsLinked(b.Identity()) {
		t.Fatalf("user.info on b before AddEndpoint: %v, linked %v; want an error and no link", err, a.IsLinked(b.Identity()))
	}

	a.AddEndpoint(b)
	if err := info(); err != nil {
		t.Fatalf("user.info on b after AddEndpoint: %v", err)
	}
	if !a.IsLinked(b.Identity()) {
		t.Fatal("a answered by b holds no link to b")
	}
}

// A node that starts while another runs in the process leaves the default client as it was, so
// the default never routes through the node that started last.
func TestASecondNodeLeavesTheDefaultClient(t *testing.T) {
	Run(t, config)
	first := astrald.HostID()
	if first.IsZero() {
		t.Fatal("no node set the default client")
	}

	b := Run(t, config)
	if got := astrald.HostID(); !got.IsEqual(first) || got.IsEqual(b.Identity()) {
		t.Fatalf("after %v started, the default client routes through %v; want %v as before", b.Identity(), got, first)
	}
}

// A node that starts after the node that set the default client stopped takes the default, so a
// restarted node, which runs as a new core.Node, never leaves the default on the stopped one.
func TestARestartedNodeTakesTheDefaultClient(t *testing.T) {
	n := Run(t, config)
	n.Restart()

	target := astral.GenerateIdentity()
	blocked := &targetCounter{target: target}
	if err := n.AddQueryPreprocessor(blocked); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(Timeout)
	defer cancel()
	if _, err := userClient.New(target, astrald.Default()).Info(ctx); err == nil {
		t.Fatal("user.info on a blocked target through the default client succeeded")
	}
	if got := blocked.count.Load(); got != 1 {
		t.Fatalf("the restarted node routed %v queries of the default client; want 1", got)
	}
}

// targetCounter counts the queries a node routes to target, and blocks each of them, so no route
// is looked up for it.
type targetCounter struct {
	target *astral.Identity
	count  atomic.Uint64
}

func (c *targetCounter) PreprocessQuery(m *core.QueryModifier) error {
	if !m.Query().Target.IsEqual(c.target) {
		return nil
	}
	c.count.Add(1)
	return errCounted
}

var errCounted = errors.New("counted and blocked")

// fatalT records the fatal error of a test and ends the goroutine that raised it, as testing.T
// does.
type fatalT struct {
	testing.TB
	fatal string
}

func (t *fatalT) Fatalf(format string, args ...any) {
	t.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}
