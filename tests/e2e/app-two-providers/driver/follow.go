package main

import (
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
)

// followWithoutPermit opens a swarm follow of privateService for an app
// without a permit: its initial attempt shows neither the private provider on
// node1 nor the one on node2, and lists the service as not granted.
func followWithoutPermit(ctx *astral.Context, n1, n2 node, facts map[string]bool) error {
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
	return step(facts, "follow_starts_without_private_providers", empty,
		"follow of %v without a permit: initial %v, providers %v, not granted %v; want no provider and %v not granted",
		privateService, before.initial, before.providers, before.notGranted, privateService)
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
