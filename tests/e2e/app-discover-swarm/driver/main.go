// Command driver tells one story across node1 and node2: a provider app on
// node2 advertises the echo-swarm service and serves the echo op; the User
// finds the provider with reach=swarm, and a consumer app on node1 calls it on
// node2.
//
//	driver drive  <session.json>   prints facts as JSON
//	driver verify <session.json>   the same story with fresh identities
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarm"
)

const service = "echo-swarm"

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: driver drive|verify <session.json>")
		os.Exit(2)
	}
	facts := map[string]bool{}
	err := story(os.Args[2], facts)
	if os.Args[1] == "drive" {
		out, _ := json.Marshal(map[string]any{"app_discover_swarm": facts})
		fmt.Println(string(out))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

func story(path string, facts map[string]bool) error {
	nodes, err := loadNodes(path)
	if err != nil {
		return err
	}
	n1, n2 := nodes["node1"], nodes["node2"]
	node2, err := astral.ParseIdentity(n2.Identity)
	if err != nil {
		return err
	}
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	user, err := s.User()
	if err != nil {
		return err
	}
	ctx := astral.NewContext(nil)

	// the provider: an app on node2 that advertises echo-swarm and serves echo
	a, err := register(ctx, n2)
	if err != nil {
		return err
	}
	echo, err := startEcho(ctx, a, service)
	if err != nil {
		return err
	}
	defer echo.stop()

	// the consumer: an app on node1 that calls the provider the User's
	// discovery finds. No contract grants an app discovery
	// (DiscoverServiceAction, mod/user/src/authorizers.go), so the User
	// discovers. The User cannot call the provider itself: node2 refuses a
	// relay for a caller with no hosting contract. node2 relays the app's call
	// only once it holds the consumer's hosted identity contract
	consumer, err := register(ctx, n1)
	if err != nil {
		return err
	}
	if err := swarm.AwaitHost(ctx, connect(n2.Endpoint, n2.Token), consumer.id, n1.Identity); err != nil {
		return fmt.Errorf("node2 never named node1 as the consumer's host: %w", err)
	}

	d := provider.DiscoverOnce(ctx, user, services.ReachSwarm, service)
	found := d.Complete() && len(d.NotGranted) == 0 && len(d.Providers) == 1 && d.Providers[0].IsEqual(echo.id)
	if err := step(facts, "consumer_found_the_provider", found, "swarm discovery: providers %v, not granted %v, outcome %+v, err %v; want %v alone", d.Providers, d.NotGranted, d.Outcome, d.Err, echo.id); err != nil {
		return err
	}

	// note: discovery does not wait for the provider's hosted identity contract to
	// reach node1 (the route_not_found race), so the call waits until node1 names
	// node2 as the provider's host.
	hosts, err := awaitHost(ctx, connect(n1.Endpoint, n1.Token), echo.id, node2)
	if err := step(facts, "node1_knows_the_host", err == nil && len(hosts) == 1, "apphost.hosts on node1 named %v (err %v); want node2 %v alone", hosts, err, node2); err != nil {
		return err
	}

	answer, err := call(ctx, consumer, d.Providers[0], "hello")
	if err := step(facts, "provider_echoed", err == nil && answer == "hello", "echo answered %q, err %v; want \"hello\"", answer, err); err != nil {
		return err
	}
	return step(facts, "provider_saw_the_consumer", echo.servedOnlyBy(consumer.id), "the provider served %v; want %v alone", echo.served(), consumer.id)
}
