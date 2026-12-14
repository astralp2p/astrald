package nodes

import (
	"errors"
	"io"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/mod/nodes"
)

// RouteQuery routes a query to its target over a link, reusing an existing one,
// else through the relays q.Extra lists, else over a retrieved link. Network
// zone only.
//
// An existing link to the target wins. When q.Extra lists relays, the query goes
// through them at once and never retrieves a link to the target; when none of
// them accepts, the answer follows relayAnswers.result. When q.Extra lists no
// relay, a link to the target is retrieved, and when none is, the answer
// follows unrelayed.
//
// why no ask for a missing hosted_app contract and no caller proof: the swarm
// state sync delivers hosted_app contracts, so a query routed before it delivered one stays
// a missing route, and the relay refuses a caller whose contract it does not
// hold.
//
// why relays first: an app identity has no endpoints of its own, and the
// preprocessors name its relays from the index, so retrieval of a link to it
// can only fail slowly (a stale endpoint, a dead onion).
//
// why no retrieval after the relays failed: the relays are the path the index
// names, and a retrieval that cannot succeed for an app would only delay the
// answer by up to retrieveTimeout. Operator decision, 2026-11-20.
func (mod *Module) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (rw io.WriteCloser, err error) {
	// check if the context allows for network queries
	if !ctx.Zone().Is(astral.ZoneNetwork) {
		return query.RouteNotFound()
	}

	// check if we're querying ourselves
	if q.Target.IsEqual(mod.node.Identity()) {
		return query.RouteNotFound()
	}

	if link := mod.linkPool.SelectLinkWith(q.Target); link != nil {
		return link.RouteQuery(ctx, q, w)
	}

	if relayList := queryRelays(q); len(relayList) > 0 {
		return mod.routeRelayed(ctx, q, w, relayList)
	}

	retrieveCtx, cancel := ctx.WithTimeout(retrieveTimeout)
	defer cancel()

	// todo: there is error printed out  when calling identity that we cannot link with (e.g. other'session node app)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-mod.retrieveLink(retrieveCtx, q.Target):
		// why: a refused peer is reached through no relay either.
		if errors.Is(result.Err, nodes.ErrLinkDenied) {
			return query.RouteNotFound()
		}
		if result.Err != nil {
			mod.log.Error("retrieve link failed: %v", result.Err)
			break
		}

		return result.Link.RouteQuery(ctx, q, w)
	}

	return mod.unrelayed(ctx, q.Target)
}

const (
	// retrieveTimeout bounds the retrieval of a link to the target.
	retrieveTimeout = 120 * time.Second
	// relayReachTimeout bounds the linking to the relays of one query, all of
	// them together. It derives from the caller's context, so a shorter caller
	// deadline wins.
	relayReachTimeout = 120 * time.Second
)

// retrieveLink retrieves a link to target with the strategies a query may use.
//
// why Module.retrieve: tests set that field, so a retrieval that blocks or
// counts needs no link strategy.
func (mod *Module) retrieveLink(ctx *astral.Context, target *astral.Identity) <-chan LinkResult {
	if mod.retrieve != nil {
		return mod.retrieve(ctx, target)
	}
	return mod.linkPool.RetrieveLink(ctx, target, WithStrategies(nodes.StrategyBasic, nodes.StrategyTor))
}

// routeRelayed routes q through relays in order. Linking to a relay gets its
// own reach context, derived from the caller's.
func (mod *Module) routeRelayed(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser, relays []*astral.Identity) (io.WriteCloser, error) {
	reachCtx, cancel := ctx.WithTimeout(relayReachTimeout)
	defer cancel()

	relayed := &relayedQuery{ctx: ctx, q: q, w: w, reach: func(relayID *astral.Identity) (astral.Router, error) {
		return mod.reachRelay(reachCtx, q, relayID)
	}}

	return relayed.route(relays)
}

// unrelayed answers a query that no link and no relay reaches: the caller's
// cancel or deadline when the routing context ended, unavailable when the
// target is a node this node holds an endpoint for, since a later attempt may
// link to it, and a missing route otherwise.
//
// why the context first: a link retrieval that failed because the caller's
// context ended answers that end, not the retrieval's failure.
//
// why not for an identity without endpoints: a typo in a node identity, or an
// app this node holds no hosted_app contract of, stays a missing route.
func (mod *Module) unrelayed(ctx *astral.Context, target *astral.Identity) (io.WriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if mod.db.HasEndpoints(target) {
		return nil, unavailable()
	}
	return query.RouteNotFound()
}

// queryRelays returns the relays q.Extra lists.
func queryRelays(q *astral.InFlightQuery) []*astral.Identity {
	value, _ := q.Extra.Get(nodes.ExtraRelayVia)
	relays, _ := value.([]*astral.Identity)
	return relays
}

// reachRelay returns a link to relayID for q. reachCtx bounds the retrieval of a
// link to the relay.
func (mod *Module) reachRelay(reachCtx *astral.Context, q *astral.InFlightQuery, relayID *astral.Identity) (astral.Router, error) {
	// never use the target as a relay to itself
	if relayID.IsEqual(q.Target) {
		return nil, errTargetIsRelay
	}

	link := mod.linkPool.SelectLinkWith(relayID)
	if link == nil {
		result := <-mod.retrieveLink(reachCtx, relayID)
		if result.Err != nil {
			return nil, result.Err
		}
		link = result.Link
	}

	return link, nil
}

// errTargetIsRelay is reach's answer for a relay that is the target itself.
var errTargetIsRelay = errors.New("the target is not its own relay")

// relayedQuery is one query routed through the relays its Extra lists.
type relayedQuery struct {
	ctx   *astral.Context
	q     *astral.InFlightQuery
	w     io.WriteCloser
	reach func(relayID *astral.Identity) (astral.Router, error)
}

// relayAnswers collects what the relays that did not accept answered.
type relayAnswers struct {
	refused     *astral.ErrRejected // the first refusal
	unavailable bool                // a relay was unreachable or answered 7
}

// route asks each relay in order and answers the first that accepts. When none
// accepts, it answers the first refusal, else unavailable when a relay was
// unavailable, else a missing route. See astral-docs topics/app-routing.md,
// Resolving the host.
//
// why a refusal does not end the loop: it answers for one relay's path, and a
// later relay may still accept.
//
// why a refusal outranks unavailable: a refusal is final, and a retry would
// meet it again.
func (r *relayedQuery) route(relays []*astral.Identity) (io.WriteCloser, error) {
	var answers relayAnswers

	for _, relayID := range relays {
		rw, err := r.ask(relayID)
		if err == nil {
			return rw, nil
		}
		if r.ctx.Err() != nil {
			return nil, r.ctx.Err()
		}
		answers.add(err)
	}

	return answers.result()
}

// add records one relay's answer.
func (a *relayAnswers) add(err error) {
	var reject *astral.ErrRejected
	switch {
	case errors.Is(err, &astral.ErrRouteNotFound{}):
	case errors.As(err, &reject) && reject.Code != astral.CodeUnavailable:
		if a.refused == nil {
			a.refused = reject
		}
	default:
		a.unavailable = true
	}
}

// result is the answer of a loop no relay accepted.
func (a *relayAnswers) result() (io.WriteCloser, error) {
	switch {
	case a.refused != nil:
		return nil, a.refused
	case a.unavailable:
		return nil, unavailable()
	default:
		return query.RouteNotFound()
	}
}

// ask asks one relay the query.
//
// why unavailable for a reach failure: a relay that reach did not reach was
// never asked the query, and a later attempt may reach it.
func (r *relayedQuery) ask(relayID *astral.Identity) (io.WriteCloser, error) {
	relay, err := r.reach(relayID)
	switch {
	case errors.Is(err, errTargetIsRelay):
		return query.RouteNotFound()
	case err != nil:
		return nil, unavailable()
	}

	return relay.RouteQuery(r.ctx, r.q, r.w)
}
