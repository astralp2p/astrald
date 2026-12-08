package services

import (
	"slices"
	"sync"
	"time"

	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/nodes"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/services/src/coordinator"
)

// Restoring a lost member: retry on a new link to it, and otherwise after a
// capped backoff, while the follow is open.
// note: provisional values, like the coordinator's.
const (
	carryRetryFirst = time.Second
	carryRetryMax   = time.Minute
)

// memberCarry is one swarm member's part of a discovery: the contribution it
// feeds, the view that filters it for the caller, and the services and follow
// flag it asks the member for.
type memberCarry struct {
	contribution *coordinator.Contribution
	view         *callerView
	names        []string // nil asks for every service
	follow       bool
}

// discoveryCarrier starts the member carries of one discovery. Each carry
// runs under its own context, derived from the op's.
type discoveryCarrier struct {
	mod    *Module
	ctx    *astral.Context
	view   *callerView
	names  []string // nil asks for every service
	follow bool
}

func (mod *Module) newCarrier(ctx *astral.Context, d *discovery) *discoveryCarrier {
	// why: with All the request's names are this node's snapshot; a member is
	// asked for every service of its own.
	names := d.request.Names
	if d.request.All {
		names = nil
	}
	return &discoveryCarrier{mod: mod, ctx: ctx, view: d.view, names: names, follow: d.request.Follow}
}

// Carry starts feeding r until stop is called or the op ends.
func (c *discoveryCarrier) Carry(r *coordinator.Contribution) (stop func()) {
	ctx, cancel := c.ctx.WithCancel()
	go c.mod.carry(ctx, memberCarry{contribution: r, view: c.view, names: c.names, follow: c.follow})
	return cancel
}

// carry feeds one swarm member's contribution to a stream: the member's own
// discovery for the caller, asked by this node naming the caller in for. With
// follow it restores the contribution after a loss for as long as ctx lasts.
func (mod *Module) carry(ctx *astral.Context, c memberCarry) {
	r := c.contribution
	delay := carryRetryFirst
	for {
		// why: register for the link event before asking, so a link created
		// while the member is being asked is not missed.
		linked := mod.links.wait(r.Member())
		initial, err := mod.carryOnce(ctx, c)
		if ctx.Err() != nil {
			return
		}
		if !c.follow {
			if err != nil && !initial {
				r.Lost()
			}
			return
		}
		mod.log.Logv(2, "swarm discovery on %v ended: %v", r.Member(), err)
		// why: a ban closes the link before the member's left event is handled;
		// the current set drops a departed member with member_left and ends its carry.
		if !slices.ContainsFunc(mod.refreshMembers(), r.Member().IsEqual) {
			return
		}
		r.Lost()
		if initial {
			delay = carryRetryFirst
		}
		select {
		case <-ctx.Done():
			return
		case <-linked:
		case <-time.After(delay):
		}
		delay = min(delay*2, carryRetryMax)
	}
}

// carryOnce runs one discovery on the member until it ends, and reports
// whether the member's initial outcome arrived.
func (mod *Module) carryOnce(ctx *astral.Context, c memberCarry) (bool, error) {
	r := c.contribution
	ctx = ctx.IncludeZone(astral.ZoneNetwork)
	caller := c.view.caller
	mod.pushRelayContract(ctx, caller, r.Member())

	client := servicescli.New(r.Member(), core.NewClientAs(mod.node, mod.node.Identity()))
	events, err := client.DiscoverForTagged(ctx, caller, c.names, c.follow)
	if err != nil {
		return false, err
	}

	initial := false
	for ev := range events {
		switch {
		case ev.Update != nil:
			// why: a member that predates visibility ignores tagged and sends
			// plain updates, which count as open.
			open := ev.Open == nil || *ev.Open
			c.view.offer(ctx, r, ev.Update, open)
		case ev.Removed != nil:
			r.Remove(ev.Removed)
		case ev.Initial != nil:
			initial = true
			r.Initial(ev.Initial.Incomplete)
		case ev.Err != nil:
			return initial, ev.Err
		}
	}
	return initial, nil
}

// pushRelayContract shows the member that this node represents app, by pushing
// the relay contract app signed with this node. It does nothing when there is
// none.
// note: the user identity signs no relay contract, and no member relays as the
// user, so a sibling refuses a carry for the user (operator, 2026-12-01).
func (mod *Module) pushRelayContract(ctx *astral.Context, app, member *astral.Identity) {
	contracts, err := mod.Auth.SignedContracts().
		WithIssuer(app).
		WithSubject(mod.node.Identity()).
		WithAction(&nodes.RelayForAction{}).
		Find(ctx)
	if err != nil || len(contracts) == 0 {
		return
	}
	if err := mod.Objects.Push(ctx, member, contracts[0]); err != nil {
		mod.log.Logv(1, "push relay contract of %v to %v: %v", app, member, err)
	}
}

// ReceiveObject watches this node's link events, which restore lost swarm
// contributions, and its swarm member events, which update the member set of
// open swarm follows, close the follows a departed member carries here, and
// re-check every open follow.
func (mod *Module) ReceiveObject(drop objects.Drop) error {
	e, ok := drop.Object().(*events.Event)
	// why: link events report this node's own links; one sent by another node is forged.
	if !ok || !drop.SenderID().IsEqual(mod.node.Identity()) {
		return nil
	}
	switch data := e.Data.(type) {
	case *nodes.LinkCreatedEvent:
		mod.links.notify(data.RemoteIdentity)
	case *user.SwarmMemberJoined:
		// why: the current set, not the event's node, so events that arrive
		// out of order still leave the latest set.
		mod.refreshMembers()
		// why: a join or a claim changes who is a swarm caller.
		mod.authority.scheduleAll()
	case *user.SwarmMemberLeft:
		mod.refreshMembers()
		mod.closeCarriesOf(data.NodeID)
		mod.authority.scheduleAll()
	}
	return nil
}

// linkWaiters signals goroutines waiting for a link to a node.
type linkWaiters struct {
	mu sync.Mutex
	m  map[string]chan struct{}
}

// wait returns a channel closed when a link to id is next created.
func (l *linkWaiters) wait(id *astral.Identity) <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]chan struct{}{}
	}
	ch, ok := l.m[id.String()]
	if !ok {
		ch = make(chan struct{})
		l.m[id.String()] = ch
	}
	return ch
}

func (l *linkWaiters) notify(id *astral.Identity) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ch, ok := l.m[id.String()]; ok {
		close(ch)
		delete(l.m, id.String())
	}
}
