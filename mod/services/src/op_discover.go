package services

import (
	"errors"
	"fmt"
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/services/src/coordinator"
)

type opDiscoverArgs struct {
	Services string
	Follow   bool
	Reach    string
	For      string
	Tagged   bool

	In  string
	Out string
}

var (
	errForOverLink        = errors.New("for is accepted only over a link")
	errForIsLocal         = errors.New("a discovery for an app is not carried further")
	errSwarmFromLink      = errors.New("reach=swarm is accepted only from a local app")
	errNotHost            = errors.New("not permitted to discover for this app")
	errCarryWithoutNames  = errors.New("a discovery for an app without services requires a swarm manager")
	errFollowWithoutNames = errors.New("follow requires services")
	errTaggedWithoutFor   = errors.New("tagged is accepted only with for")
)

// OpDiscover evaluates services for the caller and streams the offerings the
// caller may see. An eos ends the initial attempt, preceded by
// services.incomplete when some contribution did not resolve. Without follow
// the channel closes after the eos; with follow it carries later views and
// removals. A request naming services opens with services.not_granted when
// the caller lacks a clause for some of them.
//
// With reach=swarm the node also carries the discovery to every member of its
// local swarm. A member receives it as a query from this node naming in for
// the app, or this node for the user, evaluates its own providers for that
// identity, and tags each offering with its visibility; this node filters.
//
// Spec: .ai/system/protocols/services/ops/services.discover.md
func (mod *Module) OpDiscover(ctx *astral.Context, q *routing.IncomingQuery, args opDiscoverArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	changes := mod.authority.changeCount()
	d, err := mod.admitDiscovery(ctx, q, args)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if len(d.notGranted) > 0 {
		if err := ch.Send(notGranted(d.notGranted)); err != nil {
			return err
		}
	}

	ctx, cancel := ctx.WithCancel()
	defer cancel()
	if d.request.Swarm {
		d.request.Carrier = mod.newCarrier(ctx, d)
	}

	st := mod.coord.Discover(d.request)
	defer st.Close()
	if d.request.Follow {
		od := &openDiscovery{d: d, st: st}
		mod.authority.addOpen(od)
		defer mod.authority.removeOpen(od)
		// why: a change scheduled between admission and registration found
		// no follow to re-check.
		if mod.authority.changeCount() != changes {
			mod.authority.schedule(d.request.Caller)
		}
	}

	go closeWhenConsumerLeaves(ch, st)
	go closeOnCancel(ctx, st)

	return st.Run(&channelSink{ch: ch, json: args.Out == channel.JSON})
}

// closeWhenConsumerLeaves closes the stream once the consumer closes its end of
// the channel.
func closeWhenConsumerLeaves(ch *channel.Channel, st *coordinator.Stream) {
	// why: the consumer sends nothing; a read ending is how the node learns
	// the consumer closed the stream.
	ch.Drain()
	st.Close()
}

// closeOnCancel closes the stream when the op's context ends first.
func closeOnCancel(ctx *astral.Context, st *coordinator.Stream) {
	select {
	case <-ctx.Done():
		st.Close()
	case <-st.Done():
	}
}

// discovery is an admitted request: the stream to enroll, the view that
// filters swarm members' offerings for its caller, and the requested services
// the caller is not granted, as last sent. A discovery a swarm member carries
// to this node has no view and records the carrying node, and whether that node
// receives open offerings alone.
type discovery struct {
	request    coordinator.Request
	view       *callerView
	notGranted []string
	carrier    *astral.Identity
	openOnly   bool
}

// admitDiscovery applies every admission rule before any work starts.
// Clauses do not refuse a caller; they decide what it sees.
func (mod *Module) admitDiscovery(ctx *astral.Context, q *routing.IncomingQuery, args opDiscoverArgs) (*discovery, error) {
	var names []string
	if args.Services != "" {
		parsed, err := services.ParseNames(args.Services)
		if err != nil {
			return nil, err
		}
		names = parsed
	} else if args.Follow {
		return nil, errFollowWithoutNames
	}
	reach, err := services.ParseReach(args.Reach)
	if err != nil {
		return nil, err
	}

	if args.For != "" {
		return mod.admitCarry(ctx, q, args, names)
	}
	if args.Tagged {
		return nil, errTaggedWithoutFor
	}

	req := coordinator.Request{Caller: q.Caller(), Names: names, Follow: args.Follow}
	nodeIDs := []*astral.Identity{mod.node.Identity()}
	if reach == services.ReachSwarm {
		// why: an app asks its own node; a node asked over a link answers
		// from its own providers, so carrying stays one hop.
		if q.Origin() == astral.OriginNetwork {
			return nil, errSwarmFromLink
		}
		req.Swarm = true
		// why: the coordinator carries to its own member set; refreshing it
		// here covers a discovery admitted before Run seeds it.
		nodeIDs = append(nodeIDs, mod.refreshMembers()...)
	}

	d := &discovery{view: mod.newCallerView(ctx, req.Caller)}
	if len(names) == 0 {
		req.All = true
		req.Names = mod.coord.Names()
	} else {
		d.notGranted = d.view.notGranted(ctx, names, nodeIDs)
	}
	req.Filter = d.view.localFilter(ctx, req.Names)
	d.request = req
	return d, nil
}

// admitCarry admits a swarm member's query carrying an app's discovery: the
// sending node must represent the app. A node that may discover every named
// service here receives every offering and filters them for its caller; any
// other member of the swarm receives open offerings alone.
func (mod *Module) admitCarry(ctx *astral.Context, q *routing.IncomingQuery, args opDiscoverArgs, names []string) (*discovery, error) {
	if q.Origin() != astral.OriginNetwork {
		return nil, errForOverLink
	}
	if reach, _ := services.ParseReach(args.Reach); reach != services.ReachLocal {
		return nil, errForIsLocal
	}
	app, err := astral.ParseIdentity(args.For)
	if err != nil || app.IsZero() {
		return nil, fmt.Errorf("invalid for: %q", args.For)
	}
	if !mod.hostsApp(ctx, q.Caller(), app) {
		return nil, errNotHost
	}

	req := coordinator.Request{Caller: app, Names: names, Follow: args.Follow, Tagged: args.Tagged}
	openOnly := false
	if err := mod.authorizeDiscovery(ctx, q.Caller(), names); err != nil {
		if !mod.isOtherMember(q.Caller()) {
			return nil, err
		}
		// why here: a private offering must not leave this node for a carrier
		// that may not discover it, so the carrier's own filter is too late.
		openOnly = true
		req.Filter = &coordinator.Visibility{SwarmCaller: true}
	}
	if len(names) == 0 {
		req.All = true
		req.Names = mod.coord.Names()
	}
	return &discovery{request: req, carrier: q.Caller(), openOnly: openOnly}, nil
}

// hostsApp reports whether host is app, as for the user, or issued app an
// active contract that gives it HostedIdentityRole.
// note: no membership check; authorizeDiscovery and isOtherMember refuse a
// banned carrier.
func (mod *Module) hostsApp(ctx *astral.Context, host, app *astral.Identity) bool {
	if host.IsEqual(app) {
		return true
	}
	contracts, err := mod.Auth.SignedContracts().
		WithIssuer(host).
		WithSubject(app).
		WithAction(&apphost.HostedIdentityRole{}).
		Find(ctx)
	return err == nil && len(contracts) > 0
}

// authorizeDiscovery checks the actor may discover every named service on this
// node. One refusal refuses the request. An empty list asks for every service
// here, which only a manager of this node's swarm may discover.
//
// why not this node: a local caller carrying no identity is promoted to it (core/router.go). It arrives as a carrier
// from a remote HTTP client that holds a token issued to it; a link never connects a node to itself.
func (mod *Module) authorizeDiscovery(ctx *astral.Context, actor *astral.Identity, names []string) error {
	self := actor.IsEqual(mod.node.Identity())
	if len(names) == 0 && (self || !mod.Auth.Authorize(ctx, &user.SwarmManagerRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(actor)}})) {
		return errCarryWithoutNames
	}
	for _, name := range names {
		if self || !mod.Auth.Authorize(ctx, &services.DiscoverServiceAction{Check: auth.NewCheck(actor), Service: astral.String8(name), NodeID: mod.node.Identity()}) {
			return fmt.Errorf("not permitted to discover %q", name)
		}
	}
	return nil
}

func notGranted(names []string) *services.NotGranted {
	ng := &services.NotGranted{}
	for _, name := range names {
		ng.Services = append(ng.Services, astral.String8(name))
	}
	return ng
}

// swarmMembers are the other members of this node's local swarm.
//
// note: it names the members a discovery is carried to, and those that may
// carry one here for open offerings.
func (mod *Module) swarmMembers() []*astral.Identity {
	var list []*astral.Identity
	for _, id := range mod.User.LocalSwarm() {
		if !id.IsEqual(mod.node.Identity()) {
			list = append(list, id)
		}
	}
	return list
}

// isOtherMember reports whether id is a current member of this node's local
// swarm other than this node.
func (mod *Module) isOtherMember(id *astral.Identity) bool {
	return slices.ContainsFunc(mod.swarmMembers(), id.IsEqual)
}

// channelSink writes a discovery stream to the consumer's channel. A write that
// does not finish in writeTimeout closes the channel.
type channelSink struct {
	ch   *channel.Channel
	json bool // the consumer reads JSON
}

func (s *channelSink) send(obj astral.Object) error {
	return s.ch.SendTimeout(obj, writeTimeout)
}

func (s *channelSink) Update(u *services.Update) error {
	if s.json {
		u = withoutUnparsed(u)
	}
	return s.send(u)
}

func (s *channelSink) TaggedUpdate(u *services.TaggedUpdate) error {
	if s.json {
		u = &services.TaggedUpdate{Open: u.Open, Update: withoutUnparsed(u.Update)}
	}
	return s.send(u)
}

func (s *channelSink) Removed(r *services.Removed) error { return s.send(r) }

func (s *channelSink) NotGranted(ng *services.NotGranted) error { return s.send(ng) }

func (s *channelSink) Boundary(incomplete *services.Incomplete) error {
	if incomplete != nil {
		if err := s.send(incomplete); err != nil {
			return err
		}
	}
	return s.send(&astral.EOS{})
}

// withoutUnparsed returns u without the Info objects this node has no blueprint
// for, which have no JSON form. It leaves u as it is, because other streams
// share it.
func withoutUnparsed(u *services.Update) *services.Update {
	if u == nil || u.Info == nil {
		return u
	}
	info, dropped := astral.NewBundle(), false
	for _, o := range u.Info.Objects() {
		if _, unparsed := o.(*astral.UnparsedObject); unparsed {
			dropped = true
			continue
		}
		// note: Append refuses only a duplicate, and u.Info holds none.
		_ = info.Append(o)
	}
	if !dropped {
		return u
	}
	out := *u
	out.Info = info
	return &out
}
