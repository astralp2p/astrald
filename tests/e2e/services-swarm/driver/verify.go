package main

import (
	"fmt"

	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astrald/tests/e2e/internal/swarm"
)

// verify checks the swarm property on its own, with identities the driver
// never used: an open provider on node2 is found from node1 only with
// reach=swarm, by an app hosted on node1, and evaluates the asking app.
//
// why no clause: no contract grants an app discovery; the app is a swarm
// caller and sees the open provider without one.
func verify(w *world) error {
	app, cli, err := w.consumer()
	if err != nil {
		return err
	}
	// why: node2 answers the discovery node1 carries in the app's name only
	// once it holds the app's hosted identity contract
	if err := swarm.AwaitHost(w.ctx, w.admin2, app, w.n1.Identity); err != nil {
		return err
	}
	f := servicescli.New(nil, cli)
	providerID, c2, err := w.app(w.admin2, w.n2)
	if err != nil {
		return err
	}
	seen := &evaluated{}
	b, err := c2.Advertise(w.ctx, []string{"oracle-check"}, seen.offer)
	if err != nil {
		return err
	}
	defer b.Close()

	if r := oneShot(f.Discover(w.ctx, []string{"oracle-check"}, false)); !r.complete() || len(r.providers) != 0 {
		return fmt.Errorf("local reach found a provider on another node: %+v", r)
	}
	r := oneShot(f.DiscoverIn(w.ctx, services.ReachSwarm, []string{"oracle-check"}, false))
	if !r.complete() || len(r.providers) != 1 || r.providers[0] != providerID.String()+"/oracle-check" {
		return fmt.Errorf("reach=swarm: %+v; want node2's provider %v alone, complete", r, providerID)
	}
	if !seen.saw(app) {
		return fmt.Errorf("node2's provider evaluated %v; want the app %v", seen.callers, app)
	}
	fmt.Println("oracle: node2's provider found from node1 with reach=swarm, evaluated for the app")
	return nil
}
