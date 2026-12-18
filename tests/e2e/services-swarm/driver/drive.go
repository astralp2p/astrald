package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// drive runs every scenario, stops at the first failure, and prints which
// steps passed as JSON facts.
func drive(w *world) error {
	facts := map[string]bool{}
	err := scenarios(w, facts)
	out, _ := json.Marshal(map[string]any{"services_swarm": facts})
	fmt.Println(string(out))
	return err
}

func scenarios(w *world, facts map[string]bool) error {
	// the app's discovery scope: player and wallet on node1
	app, cli, err := w.consumer()
	if err != nil {
		return err
	}
	f := servicescli.New(nil, cli)
	if err := w.request(cli, provider.DiscoveryClauseOn([]*astral.Identity{w.node1}, "player", "wallet")); err != nil {
		return err
	}
	id1, c1, err := w.app(w.admin1, w.n1)
	if err != nil {
		return err
	}
	id2, c2, err := w.app(w.admin2, w.n2)
	if err != nil {
		return err
	}

	// node1: a two-service provider built on NewProvider.
	local := &evaluated{}
	p1 := servicescli.NewProvider(map[string]servicescli.OfferingFunc{
		"player": func(ctx *astral.Context, c *astral.Identity) (*services.Update, error) {
			return local.offer(ctx, c, "player")
		},
		"wallet": func(ctx *astral.Context, c *astral.Identity) (*services.Update, error) {
			return local.offer(ctx, c, "wallet")
		},
	})
	if err := p1.Serve(w.ctx, c1); err != nil {
		return err
	}
	defer p1.Close()
	// node2: one private player, which the app's scope, node1 alone, keeps from
	// it until the scope widens.
	remote := &evaluated{}
	b2, err := c2.AdvertiseOpen(w.ctx, []string{"player"}, false, remote.offer)
	if err != nil {
		return err
	}
	defer b2.Close()

	r := oneShot(f.DiscoverIn(w.ctx, services.ReachSwarm, []string{"player"}, false))
	hidden := r.complete() && len(r.providers) == 1 && strings.HasSuffix(r.providers[0], "/player") && keys(r.notGranted...) == "player"
	if err := step(facts, "swarm_hides_private_from_app", expect(hidden, "a swarm discovery of node2's private player: %+v; want node1's player alone, player not granted", r)); err != nil {
		return err
	}

	// why before the control: node1 carries the User's swarm discovery in its
	// own name, so node2's provider evaluates node1 once the control ran.
	if err := step(facts, "member_evaluates_the_app", expect(remote.saw(app) && !remote.saw(w.node1), "node2's provider evaluated %v", remote.callers)); err != nil {
		return err
	}

	if err := userSeesPrivate(w, id1, id2, facts); err != nil {
		return err
	}

	r = oneShot(f.Discover(w.ctx, []string{"player", "wallet"}, false))
	if err := step(facts, "local_two_service_binding", expect(r.complete() && len(r.providers) == 2, "local discovery: %+v", r)); err != nil {
		return err
	}

	// the scope widens to player and wallet, slow and none, on any node
	if err := w.request(cli, provider.DiscoveryClause("player", "wallet", "slow", "none")); err != nil {
		return err
	}
	if err := step(facts, "swarm_one_shot_complete", awaitTwo(w, f)); err != nil {
		return err
	}
	return follow(w, f, followCtx{facts: facts, local: local, p1: p1, b2: b2, c2: c2, remote: remote})
}

// awaitTwo runs a swarm discovery of player until it is complete and finds
// node1's provider and node2's private one.
//
// why a wait: node2's provider answers for the app only once the swarm state
// sync delivered the contracts of the widened clause to node2.
func awaitTwo(w *world, f *servicescli.Client) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		r := oneShot(f.DiscoverIn(w.ctx, services.ReachSwarm, []string{"player"}, false))
		if r.complete() && len(r.providers) == 2 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("swarm discovery after the clause widened: %+v; want node1's player and node2's private one", r)
		}
		time.Sleep(time.Second)
	}
}

// userSeesPrivate is the control of swarm_hides_private_from_app: the User is a
// swarm caller and holds mod.services.discover_service_action unconstrained
// (mod/user authorizers), so the same discovery from it finds node2's
// private player too, and the app's view is hidden, not empty.
func userSeesPrivate(w *world, id1, id2 *astral.Identity, facts map[string]bool) error {
	if w.userToken == "" {
		return errors.New("the session holds no user_token fact: the User control cannot run")
	}
	user := servicescli.New(nil, connect(w.n1.Endpoint, w.userToken))
	r := oneShot(user.DiscoverIn(w.ctx, services.ReachSwarm, []string{"player"}, false))
	want := keys(id1.String()+"/player", id2.String()+"/player")
	return step(facts, "user_sees_private_player", expect(r.complete() && keys(r.providers...) == want, "the User's swarm discovery of player: %+v; want node1's player and node2's private one: %v", r, want))
}

// followCtx is what the follow steps work on: the providers of both nodes and
// what they evaluated.
type followCtx struct {
	facts  map[string]bool
	local  *evaluated
	p1     *servicescli.Provider
	b2     *servicescli.Binding
	c2     *servicescli.Client
	remote *evaluated
}

func follow(w *world, f *servicescli.Client, fc followCtx) error {
	watch, err := f.WatchIn(w.ctx, services.ReachSwarm, []string{"player", "wallet"})
	if err != nil {
		return err
	}
	// two services on node1, one on node2
	if err := step(fc.facts, "swarm_follow_initial", holdsN(watch, 3)); err != nil {
		return err
	}
	all := watchKeys(watch)

	before := infoOf(watch)
	fc.local.gen.Add(1)
	if err := fc.p1.ChangeAll(); err != nil {
		return err
	}
	if err := step(fc.facts, "change_gives_a_new_view", waitFor(watch, func() bool { return infoOf(watch) != before })); err != nil {
		return err
	}

	fc.b2.Close()
	if err := step(fc.facts, "member_provider_loss_removes", holdsN(watch, 2)); err != nil {
		return err
	}
	b2, err := fc.c2.AdvertiseOpen(w.ctx, []string{"player"}, false, fc.remote.offer)
	if err != nil {
		return err
	}
	defer b2.Close()
	if err := step(fc.facts, "member_provider_returns", holds(watch, all...)); err != nil {
		return err
	}
	return outcomes(w, f, fc.facts)
}

func outcomes(w *world, f *servicescli.Client, facts map[string]bool) error {
	_, slowCli, err := w.app(w.admin1, w.n1)
	if err != nil {
		return err
	}
	block := make(chan struct{})
	defer close(block)
	b, err := slowCli.Advertise(w.ctx, []string{"slow"}, func(*astral.Context, *astral.Identity, string) (*services.Update, error) {
		<-block
		return nil, nil
	})
	if err != nil {
		return err
	}
	defer b.Close()
	r := oneShot(f.Discover(w.ctx, []string{"slow"}, false))
	inc := r.outcome != nil && !r.outcome.Complete && len(r.outcome.Incomplete) == 1 && r.outcome.Incomplete[0] == "slow"
	if err := step(facts, "silent_provider_incomplete", expect(r.err == nil && inc, "%+v", r)); err != nil {
		return err
	}

	start := time.Now()
	r = oneShot(f.DiscoverIn(w.ctx, services.ReachSwarm, []string{"none"}, false))
	return step(facts, "unregistered_bare_eos", expect(r.complete() && len(r.providers) == 0 && time.Since(start) < 3*time.Second, "%+v after %v", r, time.Since(start)))
}

func watchKeys(w *servicescli.Watcher) []string {
	var out []string
	for _, u := range w.Offerings() {
		out = append(out, u.ProviderID.String()+"/"+string(u.Name))
	}
	return out
}

func holdsN(w *servicescli.Watcher, n int) error {
	return waitFor(w, func() bool { return len(w.Offerings()) == n })
}

func waitFor(w *servicescli.Watcher, cond func() bool) error {
	deadline := time.After(20 * time.Second)
	for !cond() {
		select {
		case <-w.Changed():
		case <-w.Done():
			return fmt.Errorf("follow ended: %v", w.Err())
		case <-deadline:
			return fmt.Errorf("follow holds %v", watchKeys(w))
		}
	}
	return nil
}

func infoOf(w *servicescli.Watcher) string {
	out := ""
	for _, u := range w.Offerings() {
		if u.Info != nil {
			out += fmt.Sprint(u.Info.Objects())
		}
	}
	return out
}
