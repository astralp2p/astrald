// Command driver follows the native service sys across two linked nodes.
//
//	driver drive  <session.json>   the steps; prints facts as JSON
//	driver verify <session.json>   one independent swarm discovery
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	"github.com/astralp2p/astral-go/api/tree"
	treecli "github.com/astralp2p/astral-go/api/tree/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/apphost"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarm"
)

// stepWait bounds how long the follow takes to reflect one step.
const stepWait = 20 * time.Second

// always are the attachments every offering holds.
var always = []string{
	"mod.sys.device_class", "mod.sys.device_os", "mod.sys.device_arch",
	"mod.sys.hardware", "mod.sys.power_source", "mod.sys.astrald_version",
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: driver drive|verify <session.json>")
		os.Exit(2)
	}
	err := run(os.Args[1], os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

func run(mode, path string) error {
	var session struct {
		Nodes map[string]swarm.Node `json:"nodes"`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &session); err != nil {
		return err
	}
	ctx := astral.NewContext(nil)
	n1, n2 := session.Nodes["node1"], session.Nodes["node2"]

	watch, err := followSys(ctx, n1, n2)
	if err != nil {
		return err
	}
	defer watch.Close()

	switch mode {
	case "drive":
		facts := map[string]bool{}
		err := steps(ctx, watch, n1, n2, facts)
		out, _ := json.Marshal(map[string]any{"sys_device_facts": facts})
		fmt.Println(string(out))
		return err
	case "verify":
		if err := await(watch, func() error { return offered(watch, n1, n2) }); err != nil {
			return err
		}
		fmt.Println("oracle: a fresh app holds the device facts of node1 and node2")
		return nil
	}
	return fmt.Errorf("unknown mode %q", mode)
}

// followSys registers an app on n1 and follows sys across the swarm as the app.
func followSys(ctx *astral.Context, n1, n2 swarm.Node) (*servicescli.Watcher, error) {
	token, err := apphostcli.New(nil, connect(n1.Endpoint, n1.Token)).Register(ctx)
	if err != nil {
		return nil, fmt.Errorf("register an app on node1: %w", err)
	}
	// why: node2 answers the follow node1 carries in the app's name only once it
	// holds the app's hosted identity contract.
	if err := swarm.AwaitHost(ctx, connect(n2.Endpoint, n2.Token), token.Identity, n1.Identity); err != nil {
		return nil, err
	}
	app := servicescli.New(nil, connect(n1.Endpoint, string(token.Token)))
	return app.WatchIn(ctx, services.ReachSwarm, []string{sysapi.Service})
}

func connect(endpoint, token string) *astrald.Client {
	return astrald.New(apphost.NewRouter(endpoint, token))
}

// steps runs the scenario, stops at the first failure and records which steps held.
func steps(ctx *astral.Context, watch *servicescli.Watcher, n1, n2 swarm.Node, facts map[string]bool) (err error) {
	step := func(name string, cond func() error) error {
		err := await(watch, cond)
		facts[name] = err == nil
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Fprintln(os.Stderr, "ok:", name)
		return nil
	}
	if err := step("both_nodes_offered", func() error { return offered(watch, n1, n2) }); err != nil {
		return err
	}

	root := treecli.New(nil, connect(n2.Endpoint, n2.Token)).Root()
	private, err := tree.Query(ctx, root, "/mod/services/private", true)
	if err != nil {
		return fmt.Errorf("open node2's private list: %w", err)
	}
	// why: a later test in the same world finds node2's sys offering as it was.
	defer func() { err = errors.Join(err, private.Set(ctx, &services.PrivateList{})) }()

	if err := private.Set(ctx, &services.PrivateList{Entries: []*services.PrivateEntry{{Service: sysapi.Service}}}); err != nil {
		return fmt.Errorf("hide sys on node2: %w", err)
	}
	if err := step("hidden_leaves", func() error { return offered(watch, n1) }); err != nil {
		return err
	}
	if err := private.Set(ctx, &services.PrivateList{}); err != nil {
		return fmt.Errorf("show sys on node2: %w", err)
	}
	return step("shown_returns", func() error { return offered(watch, n1, n2) })
}

// await waits until cond returns nil, checking it at each change of the follow.
func await(watch *servicescli.Watcher, cond func() error) error {
	deadline := time.After(stepWait)
	for {
		err := cond()
		if err == nil {
			return nil
		}
		select {
		case <-watch.Changed():
		case <-watch.Done():
			return fmt.Errorf("the follow ended: %v; %w", watch.Err(), err)
		case <-deadline:
			return err
		}
	}
}

// offered checks that the follow holds one offering of each of nodes and no other.
func offered(watch *servicescli.Watcher, nodes ...swarm.Node) error {
	offerings := map[string]*services.Update{}
	for _, u := range watch.Offerings() {
		offerings[u.ProviderID.String()] = u
	}
	if len(offerings) != len(nodes) {
		return fmt.Errorf("%v offerings of sys; want %v", len(offerings), len(nodes))
	}
	for _, n := range nodes {
		if err := complete(offerings[n.Identity]); err != nil {
			return fmt.Errorf("node %v: %w", n.Identity, err)
		}
	}
	return nil
}

// complete checks the attachments of one offering.
func complete(u *services.Update) error {
	if u == nil || u.Info == nil {
		return errors.New("no offering with attachments")
	}
	held := map[string]astral.Object{}
	for _, o := range u.Info.Objects() {
		held[o.ObjectType()] = o
	}
	for _, name := range always {
		if held[name] == nil {
			return fmt.Errorf("no %v", name)
		}
	}
	if held["mod.sys.hardware"].(*sysapi.Hardware).CPUCores == 0 {
		return errors.New("no CPU cores")
	}
	if held["mod.sys.astrald_version"].(*sysapi.AstraldVersion).Version == "" {
		return errors.New("an empty astrald version")
	}
	if b, ok := held["mod.sys.battery"].(*sysapi.Battery); ok && b.Level%5 != 0 {
		return fmt.Errorf("battery level %v is no multiple of 5", b.Level)
	}
	return nil
}
