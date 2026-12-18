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

// regrantWithin bounds how long the open follow takes to show both private
// providers once the app holds the clause.
//
// why not 2 s: the node re-checks an open follow when the contract of the
// clause is indexed, and node2's provider answers the re-evaluation only
// once the swarm state sync delivered that contract to node2.
const regrantWithin = 30 * time.Second

// followWithoutClause opens a swarm follow of privateService for an app
// without a clause: its initial attempt shows neither the private provider on
// node1 nor the one on node2, and lists the service as not granted. The User
// then discovers the same service on the same node and sees both providers, so
// the empty follow means hidden, not absent. Last, the app asks its host for
// the clause, and the follow it holds open shows both providers, with no
// reopen.
func followWithoutClause(ctx *astral.Context, sess *session, facts map[string]bool) error {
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
		"follow of %v without a clause: initial %v, providers %v, not granted %v; want no provider and %v not granted",
		privateService, before.initial, before.providers, before.notGranted, privateService); err != nil {
		return err
	}
	if err := userSeesPrivate(ctx, sess, [2]*astral.Identity{hidNear.id, hidFar.id}, facts); err != nil {
		return err
	}

	user := connect(n1.Endpoint, sess.Facts.UserToken)
	if err := provider.RequestClauses(ctx, stranger.client, user, provider.DiscoveryClause(privateService)); err != nil {
		return err
	}
	seen := awaitProviders(events, regrantWithin, hidNear.id, hidFar.id)
	return step(facts, "grant_shows_both_without_reopen", holdsBoth(seen, hidNear.id, hidFar.id),
		"follow of %v after the clause showed %v within %v; want %v and %v", privateService, seen, regrantWithin, hidNear.id, hidFar.id)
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

// awaitProviders reads the follow until it showed every wanted provider or d
// passed, and returns the providers it showed.
func awaitProviders(events <-chan servicescli.Event, d time.Duration, want ...*astral.Identity) []*astral.Identity {
	var seen []*astral.Identity
	deadline := time.After(d)
	for {
		missing := false
		for _, w := range want {
			missing = missing || !slices.ContainsFunc(seen, w.IsEqual)
		}
		if !missing {
			return seen
		}
		select {
		case ev, ok := <-events:
			if !ok {
				return seen
			}
			if ev.Update != nil && bool(ev.Update.Available) {
				seen = append(seen, ev.Update.ProviderID)
			}
		case <-deadline:
			return seen
		}
	}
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
