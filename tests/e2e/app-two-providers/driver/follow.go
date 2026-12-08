package main

import (
	"errors"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
)

// followWithoutPermit opens a swarm follow of privateService for an app
// without a permit: its initial attempt shows neither the private provider on
// node1 nor the one on node2, and lists the service as not granted. The User
// then discovers the same service on the same node and sees both providers, so
// the empty follow means hidden, not absent.
func followWithoutPermit(ctx *astral.Context, n1, n2 node, userToken string, facts map[string]bool) error {
	hidNear, err := startProviderOf(ctx, n1, privateService, false)
	if err != nil {
		return err
	}
	defer hidNear.stop()
	hidFar, err := startProviderOf(ctx, n2, privateService, false)
	if err != nil {
		return err
	}
	defer hidFar.stop()

	stranger, err := register(ctx, n1)
	if err != nil {
		return err
	}
	fctx, cancel := ctx.WithCancel()
	defer cancel()
	events, err := servicescli.New(nil, stranger.client).DiscoverIn(fctx, services.ReachSwarm, []string{privateService}, true)
	if err != nil {
		return err
	}
	before := readInitial(events, 60*time.Second)
	empty := before.initial && len(before.providers) == 0 && slices.Contains(before.notGranted, privateService)
	if err := step(facts, "follow_starts_without_private_providers", empty,
		"follow of %v without a permit: initial %v, providers %v, not granted %v; want no provider and %v not granted",
		privateService, before.initial, before.providers, before.notGranted, privateService); err != nil {
		return err
	}

	// the control: the User is a swarm caller and holds every discovery permit
	// (mod/user AuthorizeServiceDiscovery), so it sees private providers too
	if userToken == "" {
		return errors.New("the session holds no user_token fact: the User control cannot run")
	}
	d := discoverOnce(ctx, connect(n1.Endpoint, userToken), services.ReachSwarm, privateService)
	both := d.complete() && len(d.providers) == 2 && holdsBoth(d.providers, hidNear.id, hidFar.id)
	return step(facts, "user_sees_both_private_providers", both,
		"the User's swarm discovery of %v: providers %v, outcome %+v, err %v; want %v and %v",
		privateService, d.providers, d.outcome, d.err, hidNear.id, hidFar.id)
}

// followStart is what a follow carried up to its initial outcome.
type followStart struct {
	initial    bool
	providers  []*astral.Identity
	notGranted []string
}

func readInitial(events <-chan servicescli.Event, d time.Duration) followStart {
	var s followStart
	deadline := time.After(d)
	for {
		select {
		case ev, ok := <-events:
			switch {
			case !ok:
				return s
			case ev.NotGranted != nil:
				s.notGranted = ev.NotGranted
			case ev.Update != nil && bool(ev.Update.Available):
				s.providers = append(s.providers, ev.Update.ProviderID)
			case ev.Initial != nil:
				s.initial = true
				return s
			}
		case <-deadline:
			return s
		}
	}
}
