// Command driver holds the apps and swarm follows that expel-cross-traffic
// watches across the ban, and probes app routing from node2 once the ban
// reached node2.
//
//	driver <session.json>
//
// It prints one JSON line {"ready": ...} once every app serves and node1's
// follow holds node3's offering, then one JSON line {"probe": ...} for each
// "probe" line on stdin. It ends its apps and follows and exits when stdin
// closes.
//
// why the follow that holds an offering is on node1: no contract grants an
// app DiscoverServiceAction, and a member answers a carried discovery only for
// a carrier that may discover the service there: the User or a swarm manager
// (mod/services/src/op_discover.go authorizeDiscovery). node1 holds the
// manager role, and an app it hosts sees open offerings as a swarm caller, so
// node1's carry to node3 is answered.
//
// why follows on node2 and node3 as well: each Member still carries its
// follow to the other members, which refuse it; every attempt is a
// services.discover with the member, and a refused carry retries on the
// follow's backoff, so the ban must stop them as it stops an answered one.
//
// why Go: astral-py speaks the pre-v1 Services wire (services-swarm-membership).
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"time"

	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarm"
)

// service is the name node3's provider offers and every follow asks for.
const service = "expel-cross-traffic"

// The bounds of one probe query: a member host answers within reachWithin
// (acceptance criterion 7), and a query with no member host ends within
// refuseWithin.
const (
	reachWithin  = 5 * time.Second
	refuseWithin = 20 * time.Second
	readyWithin  = 60 * time.Second
)

// ready is what the driver set up, by identity.
type ready struct {
	AppNode1     string   `json:"app_node1"`
	AppNode3     string   `json:"app_node3"`
	Provider     string   `json:"provider"`
	FollowNode1  string   `json:"follow_node1"`
	FollowNode2  string   `json:"follow_node2"`
	FollowNode3  string   `json:"follow_node3"`
	HostsBefore3 []string `json:"hosts_before_node3_app"`
}

// probe is one probe from node2 after the ban.
type probe struct {
	HostsApp1   []string `json:"hosts_app_node1"`
	HostsApp3   []string `json:"hosts_app_node3"`
	App1Err     string   `json:"app_node1_err"`
	App1Seconds float64  `json:"app_node1_seconds"`
	App3Err     string   `json:"app_node3_err"`
	App3Seconds float64  `json:"app_node3_seconds"`
	App3Served  int64    `json:"app_node3_served_during_probe"`
	App1Served  int64    `json:"app_node1_served_during_probe"`
}

type world struct {
	ctx        *astral.Context
	n1, n2, n3 provider.Node
	admin2     *astrald.Client
	app1, app3 *pinger
	follows    []*servicescli.Watcher
	stops      []func()
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: driver <session.json>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

func run(path string) error {
	w, err := load(path)
	if err != nil {
		return err
	}
	defer w.close()

	r, err := w.setUp()
	if err != nil {
		return err
	}
	emit("ready", r)

	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		if in.Text() == "probe" {
			emit("probe", w.probe())
		}
	}
	return nil
}

func load(path string) (*world, error) {
	s, err := provider.Load(path)
	if err != nil {
		return nil, err
	}
	w := &world{ctx: astral.NewContext(nil)}
	for name, n := range map[string]*provider.Node{"node1": &w.n1, "node2": &w.n2, "node3": &w.n3} {
		if *n, err = s.Node(name); err != nil {
			return nil, err
		}
	}
	w.admin2 = w.n2.Admin()
	return w, nil
}

func (w *world) close() {
	for _, f := range w.follows {
		_ = f.Close()
	}
	for _, stop := range slices.Backward(w.stops) {
		stop()
	}
}

// setUp serves an app on node1 and one on node3, a provider of service on
// node3, and swarm follows of service on node1, node2 and node3, and waits
// until node1's follow holds the provider's offering and node2 knows node3 as
// the host of node3's app.
func (w *world) setUp() (*ready, error) {
	var err error
	if w.app1, err = w.servePinger(w.n1); err != nil {
		return nil, err
	}
	if w.app3, err = w.servePinger(w.n3); err != nil {
		return nil, err
	}
	providerID, err := w.advertise(w.n3)
	if err != nil {
		return nil, err
	}
	r := &ready{AppNode1: w.app1.id.String(), AppNode3: w.app3.id.String(), Provider: providerID.String()}
	id, err := w.follow(w.n1, []provider.Node{w.n2, w.n3})
	if err != nil {
		return nil, err
	}
	r.FollowNode1 = id.String()
	if err = holds(w.follows[0], providerID.String()+"/"+service); err != nil {
		return nil, fmt.Errorf("node1's follow: %w", err)
	}
	for _, n := range []struct {
		node provider.Node
		id   *string
	}{{w.n2, &r.FollowNode2}, {w.n3, &r.FollowNode3}} {
		id, err := w.follow(n.node, nil)
		if err != nil {
			return nil, err
		}
		*n.id = id.String()
	}
	if r.HostsBefore3, err = w.waitHosts(w.app3.id, w.n3.Identity); err != nil {
		return nil, err
	}
	return r, nil
}

// advertise registers a provider of service on n that offers it to every caller.
func (w *world) advertise(n provider.Node) (*astral.Identity, error) {
	app, err := provider.Register(w.ctx, n.Admin(), n)
	if err != nil {
		return nil, err
	}
	b, err := servicescli.New(nil, app.Client).AdvertiseOpen(w.ctx, []string{service}, true,
		func(*astral.Context, *astral.Identity, string) (*services.Update, error) {
			return &services.Update{Available: true}, nil
		})
	if err != nil {
		return nil, fmt.Errorf("advertise on %v: %w", n.Identity, err)
	}
	w.stops = append(w.stops, func() { _ = b.Close() })
	return app.ID, nil
}

// follow opens a swarm follow of service as a fresh app on n, which asks for
// no discovery clause, once every node of peers holds the app's hosted
// identity contract.
//
// why the wait: a member answers a discovery carried in an app's name only
// once it holds the app's hosted identity contract, which reaches it by the
// swarm state sync alone.
func (w *world) follow(n provider.Node, peers []provider.Node) (*astral.Identity, error) {
	tok, err := apphostcli.New(nil, n.Admin()).Register(w.ctx)
	if err != nil {
		return nil, fmt.Errorf("apphost.register on %v: %w", n.Identity, err)
	}
	for _, p := range peers {
		if err := swarm.AwaitHost(w.ctx, p.Admin(), tok.Identity, n.Identity); err != nil {
			return nil, fmt.Errorf("the app on %v, seen from %v: %w", n.Identity, p.Identity, err)
		}
	}
	app := provider.Connect(n.Endpoint, string(tok.Token))
	watch, err := servicescli.New(nil, app).WatchIn(w.ctx, services.ReachSwarm, []string{service})
	if err != nil {
		return nil, fmt.Errorf("follow on %v: %w", n.Identity, err)
	}
	w.follows = append(w.follows, watch)
	return tok.Identity, nil
}

// holds waits until the watcher holds want among its offerings.
func holds(watch *servicescli.Watcher, want string) error {
	deadline := time.After(readyWithin)
	for {
		var got []string
		for _, u := range watch.Offerings() {
			got = append(got, u.ProviderID.String()+"/"+string(u.Name))
		}
		if slices.Contains(got, want) {
			return nil
		}
		select {
		case <-watch.Changed():
		case <-watch.Done():
			return fmt.Errorf("follow ended: %v", watch.Err())
		case <-deadline:
			return fmt.Errorf("follow holds %v; want %v", got, want)
		}
	}
}

// waitHosts waits until node2's apphost.hosts names host for app.
func (w *world) waitHosts(app *astral.Identity, host string) ([]string, error) {
	deadline := time.Now().Add(readyWithin)
	for {
		got, err := w.hosts(app)
		if err == nil && slices.Contains(got, host) {
			return got, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("node2 names hosts %v (%v) for %v; want %v among them", got, err, app, host)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// hosts is node2's apphost.hosts answer for app.
func (w *world) hosts(app *astral.Identity) ([]string, error) {
	ids, errp := apphostcli.New(nil, w.admin2).Hosts(w.ctx, app.String())
	out := []string{}
	for id := range ids {
		out = append(out, id.String())
	}
	slices.Sort(out)
	return out, *errp
}

// probe asks node2's hosts of both apps, then pings both apps from node2.
func (w *world) probe() *probe {
	p := &probe{}
	p.HostsApp1, _ = w.hosts(w.app1.id)
	p.HostsApp3, _ = w.hosts(w.app3.id)
	served1, served3 := w.app1.served.Load(), w.app3.served.Load()
	p.App1Seconds, p.App1Err = w.ping(w.app1.id, reachWithin)
	p.App3Seconds, p.App3Err = w.ping(w.app3.id, refuseWithin)
	p.App1Served = w.app1.served.Load() - served1
	p.App3Served = w.app3.served.Load() - served3
	return p
}

// ping queries app's probe.ping from node2 within limit, and answers how long
// it took and the error text, empty on a pong.
func (w *world) ping(app *astral.Identity, limit time.Duration) (float64, string) {
	ctx, cancel := w.ctx.WithTimeout(limit)
	defer cancel()
	start := time.Now()
	err := pingOnce(ctx, w.admin2.WithTarget(app))
	took := time.Since(start).Seconds()
	if err != nil {
		return took, err.Error()
	}
	return took, ""
}

func emit(key string, v any) {
	out, _ := json.Marshal(map[string]any{key: v})
	fmt.Println(string(out))
}
