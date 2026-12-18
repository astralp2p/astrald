// Command driver tells one story on node1: a provider app advertises the
// echo-local service, privately, and serves the echo op; the User, who holds
// discovery of every service, finds the provider and calls it; an app, which a
// contract can no longer grant discovery, runs a discovery and is told the
// service is not granted.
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
	s, err := provider.Load(path)
	if err != nil {
		return err
	}
	user, err := s.User()
	if err != nil {
		return err
	}
	var userID string
	if err := s.Fact("user_id", &userID); err != nil {
		return err
	}
	userIdentity, err := astral.ParseIdentity(userID)
	if err != nil {
		return err
	}
	ctx := astral.NewContext(nil)

	// the provider: an app on node1 that advertises echo-local and serves echo
	a, err := register(ctx, n1)
	if err != nil {
		return err
	}
	echo, err := startEcho(ctx, a, service)
	if err != nil {
		return err
	}
	defer echo.stop()

	// the consumer: the User, who alone is permitted to discover a private
	// service on node1 (DiscoverServiceAction, mod/user/src/authorizers.go);
	// no contract grants an app that clause
	consumer := &app{id: userIdentity, client: user, n: n1}
	d := provider.DiscoverOnce(ctx, consumer.client, services.ReachLocal, service)
	found := d.Complete() && len(d.NotGranted) == 0 && len(d.Providers) == 1 && d.Providers[0].IsEqual(echo.id)
	if err := step(facts, "consumer_found_the_provider", found, "local discovery as the User: providers %v, not granted %v, outcome %+v, err %v; want %v alone", d.Providers, d.NotGranted, d.Outcome, d.Err, echo.id); err != nil {
		return err
	}
	answer, err := call(ctx, consumer, echo.id, "hello")
	if err := step(facts, "provider_echoed", err == nil && answer == "hello", "echo answered %q, err %v; want \"hello\"", answer, err); err != nil {
		return err
	}
	if err := step(facts, "provider_saw_the_consumer", echo.servedOnlyBy(consumer.id), "the provider served %v; want %v alone", echo.served(), consumer.id); err != nil {
		return err
	}

	// a stranger: an app on node1 with no discovery clause. The provider is
	// private, so the stranger sees nothing though the consumer found it; the
	// stream names the service it is not granted.
	stranger, err := register(ctx, n1)
	if err != nil {
		return err
	}
	d = provider.DiscoverOnce(ctx, stranger.client, services.ReachLocal, service)
	filtered := d.Complete() && len(d.Providers) == 0 && len(d.NotGranted) == 1 && d.NotGranted[0] == service
	return step(facts, "stranger_filtered", filtered, "discovery without a clause: providers %v, not granted %v, err %v; want nothing, %q not granted", d.Providers, d.NotGranted, d.Err, service)
}
