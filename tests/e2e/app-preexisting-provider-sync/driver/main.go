// Command driver tells the consumer half and the provider half of one story:
// a provider app registered and advertising on a node that is not yet in the
// User's swarm becomes discoverable and callable once that node has joined.
//
//	driver provider <session.json>               serves until stdin closes; prints JSON lines
//	driver consumer <session.json> <provider-id> prints facts as JSON
//
// The Python driver (script.py) runs the provider, joins its node, then runs
// the consumer, with the User's token for ppsyncuser in PPSYNC_USER_TOKEN.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

const service = "ppsync-echo"

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: driver provider <session.json> | consumer <session.json> <provider-id>")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "provider":
		err = runProvider(os.Args[2])
	case "consumer":
		if len(os.Args) != 4 {
			err = errors.New("consumer needs a provider id")
			break
		}
		err = runConsumer(os.Args[2], os.Args[3])
	default:
		err = fmt.Errorf("unknown mode %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

func emit(v any) {
	out, _ := json.Marshal(v)
	fmt.Println(string(out))
}

// runProvider registers the provider app on the joiner, advertises the service,
// prints its identity, and serves until stdin closes; then it prints the
// callers it answered.
func runProvider(path string) error {
	nodes, err := loadNodes(path)
	if err != nil {
		return err
	}
	ctx := astral.NewContext(nil)
	a, err := register(ctx, nodes["ppsyncjoiner"])
	if err != nil {
		return err
	}
	p, err := startEcho(ctx, a, service)
	if err != nil {
		return err
	}
	emit(map[string]string{"provider": a.id.String()})
	_, _ = io.Copy(io.Discard, bufio.NewReader(os.Stdin))
	p.stop()
	emit(map[string]any{"served": p.served()})
	return nil
}

// runConsumer registers an app on the User's node, has the User answer its
// request for discovery of the service, finds the provider with reach=swarm
// and calls it.
func runConsumer(path, providerID string) error {
	nodes, err := loadNodes(path)
	if err != nil {
		return err
	}
	facts := map[string]any{}
	// why exit 0 on a failed step: the oracle judges the recorded steps and
	// names the one that failed; a failure is a fact carrying its error.
	if err := consume(path, nodes, providerID, facts); err != nil {
		facts["consumer_error"] = err.Error()
		fmt.Fprintln(os.Stderr, "FAIL:", err)
	}
	emit(map[string]any{"app_preexisting_provider_sync": facts})
	return nil
}

func consume(_ string, nodes map[string]node, providerID string, facts map[string]any) error {
	user, joiner := nodes["ppsyncuser"], nodes["ppsyncjoiner"]
	prov, err := astral.ParseIdentity(providerID)
	if err != nil {
		return err
	}
	host, err := astral.ParseIdentity(joiner.Identity)
	if err != nil {
		return err
	}
	ctx := astral.NewContext(nil)

	consumer, err := register(ctx, user)
	if err != nil {
		return err
	}
	facts["consumer"] = consumer.id.String()
	answerer := provider.Connect(user.Endpoint, os.Getenv("PPSYNC_USER_TOKEN"))
	if err := provider.RequestPermits(ctx, consumer.client, answerer, provider.DiscoveryPermit(service)); err != nil {
		return err
	}

	// why a window: the link to the joined node and its first discovery
	// answer arrive after the join returns.
	var d provider.Discovery
	deadline := time.Now().Add(30 * time.Second)
	for {
		d = provider.DiscoverOnce(ctx, consumer.client, services.ReachSwarm, service)
		if (d.Complete() && len(d.Providers) > 0) || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Second)
	}
	found := d.Complete() && len(d.NotGranted) == 0 && len(d.Providers) == 1 && d.Providers[0].IsEqual(prov)
	if err := step(facts, "discovered_after_join", found, "swarm discovery: providers %v, not granted %v, outcome %+v, err %v; want %v alone", d.Providers, d.NotGranted, d.Outcome, d.Err, prov); err != nil {
		return err
	}

	// note: the first call after discovery can fail with route_not_found (the
	// provider's hosted_app contract may trail the discovery update). The failure is
	// a fact, not a verdict; the call is retried once, after apphost.hosts on
	// the User's node names the joiner.
	answer, err := call(ctx, consumer, prov, "hello")
	facts["first_call_route_not_found"] = false
	if err != nil && routeNotFound(err) {
		facts["first_call_route_not_found"] = true
		facts["first_call_error"] = err.Error()
		if _, herr := awaitHost(ctx, connect(user.Endpoint, user.Token), prov, host); herr != nil {
			return herr
		}
		answer, err = call(ctx, consumer, prov, "hello")
	}
	if err := step(facts, "provider_echoed", err == nil && answer == "hello", "echo answered %q, err %v; want \"hello\"", answer, err); err != nil {
		return err
	}

	hosts, err := hostsOf(ctx, connect(user.Endpoint, user.Token), prov)
	return step(facts, "user_node_knows_the_host", err == nil && len(hosts) == 1 && hosts[0].IsEqual(host), "apphost.hosts on the User's node named %v (err %v); want the joiner %v alone", hosts, err, host)
}

func routeNotFound(err error) bool {
	return errors.Is(err, astral.NewErrRouteNotFound()) ||
		strings.Contains(strings.ToLower(err.Error()), "route not found") ||
		strings.Contains(err.Error(), "route_not_found")
}
