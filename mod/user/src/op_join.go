package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nearby"
	userapi "github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/core"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// joinWait bounds the wait of user.join, user.adopt and user.introduce for a
// route to the node they name.
// why: a node answers a scan within its 2-second reply window (mod/nearby/src/scan_reply.go).
const joinWait = 3 * time.Second

const joinPoll = 250 * time.Millisecond

type opJoinArgs struct {
	Node   string `query:"required"`
	Powers string
	In     string
	Out    string
}

// OpJoin makes this unclaimed node join the swarm of Node, a member of it, for
// Powers: Node carries the join (user.carry_join), this node signs the
// proposal, and the membership the user signs claims this node. Node invites
// this node by calling the op itself (user.adopt).
// Spec: .ai/system/protocols/user/ops/user.join.md
func (mod *Module) OpJoin(ctx *astral.Context, q *routing.IncomingQuery, args opJoinArgs) error {
	conn := q.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	nodeID, err := mod.resolveNode(args.Node)
	// why the link: a local session or a bind_http client can pose as the inviting node by origin alone.
	invited := err == nil && !nodeID.IsEqual(mod.node.Identity()) && q.Caller().IsEqual(nodeID) &&
		q.Origin() == astral.OriginNetwork && mod.Nodes.IsLinked(q.Caller())
	switch {
	case invited && mod.ActiveContract() != nil:
		err = userapi.ErrAlreadyClaimed
	case invited && mod.Nearby.Mode() == nearby.ModeSilent:
		err = auth.ErrNotPermitted
	case invited:
	case !mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &userapi.ClaimNodeAction{Check: auth.NewCheck(q.Caller())}):
		err = auth.ErrNotPermitted
	case q.Origin() != "" && q.Origin() != astral.OriginLocal:
		err = astral.NewErrOriginNotAllowed(q.Origin())
	case mod.ActiveContract() != nil:
		err = userapi.ErrAlreadyClaimed
	case err != nil:
	case nodeID.IsEqual(mod.node.Identity()):
		err = userapi.ErrJoinSelf
	}
	if err == nil {
		_, err = userapi.ParsePowers(args.Powers)
	}
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	ctx = ctx.IncludeZone(astral.ZoneNetwork)
	mod.joinTarget.Store(nodeID)
	defer mod.joinTarget.CompareAndSwap(nodeID, nil)
	mod.findRoute(ctx, nodeID)
	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()
	s, err := mod.joinThrough(waitCtx, nodeID, args.Powers)
	if err == nil {
		err = mod.claim(ctx, s.user, s.membership)
	}
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	// why: a carrier-issued membership is admitted only once the set holds the carrier's own.
	if !s.membership.Issuer.IsEqual(s.user) {
		mod.addSwarmEntry(s.carrierMembership)
		mod.addSwarmEntry(s.membership)
	}
	return ch.Send(s.membership)
}

// joinThrough asks carrier, as this node, to carry this node into its swarm
// for powers, and returns the session that holds the membership it hands over.
func (mod *Module) joinThrough(ctx *astral.Context, carrier *astral.Identity, powers string) (*joinSession, error) {
	// why: the session reads the ban set, which Run builds before ready.
	if err := mod.waitReady(ctx); err != nil {
		return nil, err
	}
	s := &joinSession{mod: mod, carrier: carrier}
	client := userClient.New(carrier, core.NewClientAs(mod.node, mod.node.Identity()))
	err := client.CarryJoin(ctx, powers, func(obj astral.Object) (astral.Object, error) {
		return s.receive(ctx, obj)
	})
	switch {
	case err != nil:
		return nil, err
	case s.membership == nil:
		return nil, usermod.ErrNoMembershipHandedOver
	}
	return s, nil
}

// findRoute scans with nearby, unless nodeID is linked or resolves an
// endpoint, and waits up to joinWait for an endpoint.
func (mod *Module) findRoute(ctx *astral.Context, nodeID *astral.Identity) {
	if mod.hasRoute(ctx, nodeID) {
		return
	}
	if err := mod.Nearby.Scan(); err != nil {
		mod.log.Logv(1, "route to %v: nearby scan: %v", nodeID, err)
	}

	wait, cancel := ctx.WithTimeout(joinWait)
	defer cancel()
	poll := time.NewTicker(joinPoll)
	defer poll.Stop()
	for {
		select {
		case <-poll.C:
			if mod.hasRoute(wait, nodeID) {
				return
			}
		case <-wait.Done():
			mod.log.Logv(1, "route to %v: none after %v", nodeID, joinWait)
			return
		}
	}
}

func (mod *Module) hasRoute(ctx *astral.Context, nodeID *astral.Identity) bool {
	if mod.Nodes.IsLinked(nodeID) {
		return true
	}

	// why cancel: the resolvers stop sending once the first endpoint is read.
	ctx, cancel := ctx.WithCancel()
	defer cancel()
	endpoints, err := mod.Nodes.ResolveEndpoints(ctx, nodeID)
	if err != nil {
		return false
	}
	_, ok := <-endpoints
	return ok
}
