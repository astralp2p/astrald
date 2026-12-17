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
	usermod "github.com/astralp2p/astrald/mod/user"
)

// joinWait bounds the wait of user.join, user.adopt and user.introduce for a
// route to the node they name.
// Spec: .ai/system/protocols/user/ops/user.join.md,
// .ai/system/protocols/user/ops/user.introduce.md
//
// why: a node answers a scan within its 2-second reply window
// (mod/nearby/src/scan_reply.go), so the reply arrives within the wait.
const joinWait = 3 * time.Second

// joinPoll is how often findRoute checks for a route during joinWait.
const joinPoll = 250 * time.Millisecond

type opJoinArgs struct {
	Node   string `query:"required"`
	Powers string
	In     string
	Out    string
}

// OpJoin makes this unclaimed node join the swarm of Node, a member of it, for
// Powers (power words, none when empty). It asks Node to carry the join
// (user.carry_join), signs the proposal of its membership with the node key,
// and claims this node with the membership Node hands over once the user
// signed it. The op waits while the caller stays connected, and a later call
// re-attaches to the same request. The reply is the membership. Node invites
// this node when it calls the op itself, as user.adopt does.
// Spec: .ai/system/protocols/user/ops/user.join.md
//
// why the origin and caller gates of user.bootstrap: the op claims this node,
// so it admits the same queries (isNodeOrManager), and the invitation
// (admitJoin).
// why: no named action guards this op; only the node itself, the manager, or
// the node that invites this node may start the claim of an unclaimed node.
// why the wait ends with the connection: the join keeps no state, and a call
// after the user signed collects the membership from any member.
// note: the claim follows the SwarmState of Node, which is linked
// (followLinkedPeers).
//
// Design: https://wiki.satforge.dev/doc/join-nodes-through-a-carrier-and-the-user-key-claim-carry_join-and-answer_request-waqi5XhEp9
func (mod *Module) OpJoin(ctx *astral.Context, q *routing.IncomingQuery, args opJoinArgs) error {
	conn := q.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	nodeID, err := mod.admitJoin(q, args.Node)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if _, err := userapi.ParsePowers(args.Powers); err != nil {
		return ch.Send(astral.Err(err))
	}

	// why: the request is this node's own query, and a session without a token
	// has the Network zone stripped (mod/apphost/src/guest.go).
	ctx = ctx.IncludeZone(astral.ZoneNetwork)

	// why CompareAndSwap: a later join that replaced the target keeps it.
	// note: concurrent joins share one target, the last one set.
	mod.joinTarget.Store(nodeID)
	defer mod.joinTarget.CompareAndSwap(nodeID, nil)
	mod.findRoute(ctx, nodeID)

	// why: the caller sends nothing more, and only the conn tells the join
	// that nobody waits for its outcome.
	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	s, err := mod.joinThrough(waitCtx, nodeID, args.Powers)
	if err == nil {
		err = mod.claim(ctx, s.user, s.membership)
	}
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	// why: a membership the carrier issued is admitted once the set holds the
	// carrier's own, and a node this one carries a join for asks for the
	// carrier's at once, before any pull brings it.
	if !s.membership.Issuer.IsEqual(s.user) {
		mod.addSwarmEntry(s.carrierMembership)
		mod.addSwarmEntry(s.membership)
	}
	return ch.Send(s.membership)
}

// admitJoin returns the node a user.join query from q names, or the refusal
// of the query. It admits a local query of this node or the manager, and an
// invitation: a query that arrives over a link from the node it names, which
// asks this node to join through it (user.adopt).
//
// why the invitation: the old user.accept_membership let a member claim a
// fresh LAN node with no setup step (mod/nearby/src/module.go:73), and
// user.adopt keeps that step-free claim.
// why the invitation bypasses nothing: this node still signs its own
// proposal, and the user key still signs the membership, both in SwarmState.
// why the link: a local session on an unclaimed node, such as an app that
// serves a handler for its own identity, could otherwise pose as the carrier;
// a remote bind_http client also carries origin network with its token's
// identity as caller, so the origin alone proves no link.
// why the caller check before the origin: the invitation is the only network
// query this op admits, so a caller that does not invite has no origin worth
// naming.
func (mod *Module) admitJoin(q *routing.IncomingQuery, node string) (*astral.Identity, error) {
	self := mod.node.Identity()
	nodeID, err := mod.resolveNode(node)
	if err == nil && !nodeID.IsEqual(self) && q.Caller().IsEqual(nodeID) &&
		q.Origin() == astral.OriginNetwork && mod.Nodes.IsLinked(q.Caller()) {
		if err := mod.admitInvitation(); err != nil {
			return nil, err
		}
		return nodeID, nil
	}

	switch {
	case !mod.isNodeOrManager(q.Caller()):
		return nil, auth.ErrNotPermitted
	case q.Origin() != "" && q.Origin() != astral.OriginLocal:
		return nil, astral.NewErrOriginNotAllowed(q.Origin())
	case mod.ActiveContract() != nil:
		return nil, userapi.ErrAlreadyClaimed
	case err != nil:
		return nil, err
	case nodeID.IsEqual(self):
		return nil, userapi.ErrJoinSelf
	}
	return nodeID, nil
}

// admitInvitation refuses an invitation to join while this node is claimed
// or its nearby mode is Silent.
//
// why Silent: an operator who chose silence is not adopted.
func (mod *Module) admitInvitation() error {
	switch {
	case mod.ActiveContract() != nil:
		return userapi.ErrAlreadyClaimed
	case mod.Nearby.Mode() == nearby.ModeSilent:
		return auth.ErrNotPermitted
	}
	return nil
}

// joinThrough asks carrier, as this node, to carry this node into its swarm
// for powers, and returns the session that holds the user of the swarm and the
// membership carrier hands over once it is approved. Each object carrier sends
// goes through the joinSession.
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

// findRoute gives user.join, user.adopt and user.introduce a route to nodeID
// on the local network. Unless the node is linked or resolves an endpoint, it
// scans with nearby and waits up to joinWait, bounded by ctx, for an
// endpoint. It returns without a route when none appears; the request then
// fails with route not found.
// Spec: .ai/system/protocols/user/ops/user.join.md,
// .ai/system/protocols/user/ops/user.introduce.md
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

// hasRoute reports whether nodeID is linked or resolves at least one endpoint.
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
