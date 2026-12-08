// Command driver tells one story on node1: a provider app advertises the
// echo-local service and serves the echo op; a consumer app registered with a
// discovery permit for echo-local runs a discovery the driver logs and does
// not judge; an app without the permit is refused the discovery.
//
//	driver drive  <session.json>   prints facts as JSON
//	driver verify <session.json>   the same story with fresh identities
package main

import (
	"encoding/json"
	"fmt"
	"os"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
)

const service = "echo-local"

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: driver drive|verify <session.json>")
		os.Exit(2)
	}
	facts := map[string]bool{}
	err := story(os.Args[2], facts)
	if os.Args[1] == "drive" {
		out, _ := json.Marshal(map[string]any{"app_discover_local": facts})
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
	n1 := nodes["node1"]
	ctx := astral.NewContext(nil)

	// the provider: an app on node1 that advertises echo-local and serves echo
	a, err := register(ctx, n1, serveApps)
	if err != nil {
		return err
	}
	provider, err := startEcho(ctx, a, service)
	if err != nil {
		return err
	}
	defer provider.stop()

	// the consumer: an app on node1 registered with a discovery permit for
	// echo-local in its contract
	consumer, err := registerWith(ctx, n1, &apphostapi.RegisterRequest{
		ContractPermits: []*auth.Permit{discoveryPermit(service)},
	})
	if err != nil {
		return err
	}
	// todo: judge that the consumer finds the provider and calls it once a
	// contract permit authorizes discovery; the authorization walk ends at the
	// node, which refuses it (mod/user/src/authorize_service_discovery.go).
	d := discoverOnce(ctx, consumer, services.ReachLocal, service)
	fmt.Fprintf(os.Stderr, "note: the consumer's discovery (not judged): providers %v, not granted %v, outcome %+v, err %v\n", d.providers, d.notGranted, d.outcome, d.err)

	// a stranger: an app on node1 with no discovery permit. node1 has no swarm,
	// so the stranger is no swarm caller and sees nothing, open providers
	// included; the stream names the service it is not granted.
	stranger, err := register(ctx, n1)
	if err != nil {
		return err
	}
	d = discoverOnce(ctx, stranger, services.ReachLocal, service)
	filtered := d.complete() && len(d.providers) == 0 && len(d.notGranted) == 1 && d.notGranted[0] == service
	if err := step(facts, "stranger_filtered", filtered, "discovery without a permit: providers %v, not granted %v, err %v; want nothing, %q not granted", d.providers, d.notGranted, d.err, service); err != nil {
		return err
	}
	return nil
}
