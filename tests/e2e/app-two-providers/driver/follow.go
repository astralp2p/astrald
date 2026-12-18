package main

import (
	"errors"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
)

// followPrivate opens a swarm follow of privateService for an app, which
// holds no discovery permission: no contract grants an app one. Its initial
// attempt shows neither the private provider on node1 nor the one on node2,
// and lists the service as not granted. The User then discovers the same
// service on the same node and sees both providers, so the empty follow means
// hidden, not absent.
func followPrivate(ctx *astral.Context, sess *session, facts map[string]bool) error {
	n1, n2 := sess.Nodes["node1"], sess.Nodes["node2"]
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
		"follow of %v by an app: initial %v, providers %v, not granted %v; want no provider and %v not granted",
		privateService, before.initial, before.providers, before.notGranted, privateService); err != nil {
		return err
	}
	return userSeesPrivate(ctx, sess, [2]*astral.Identity{hidNear.id, hidFar.id}, facts)
}

// userSeesPrivate is the control of the follow above: the User is a swarm
// caller and holds mod.services.discover_service_action unconstrained (mod/user
// authorizers), so its swarm discovery of privateService on node1 finds both
// providers in private.
func userSeesPrivate(ctx *astral.Context, sess *session, private [2]*astral.Identity, facts map[string]bool) error {
	if sess.Facts.UserToken == "" {
		return errors.New("the session holds no user_token fact: the User control cannot run")
	}
	d := provider.DiscoverOnce(ctx, connect(sess.Nodes["node1"].Endpoint, sess.Facts.UserToken), services.ReachSwarm, privateService)
	both := d.Complete() && len(d.Providers) == 2 && holdsBoth(d.Providers, private[0], private[1])
	return step(facts, "user_sees_both_private_providers", both,
		"the User's swarm discovery of %v: providers %v, outcome %+v, err %v; want %v and %v",
		privateService, d.Providers, d.Outcome, d.Err, private[0], private[1])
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
