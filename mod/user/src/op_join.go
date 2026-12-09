package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/core"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// joinWait bounds the wait of user.join for a route to the swarm node.
//
// why: a node answers a scan within its 2-second reply window
// (mod/nearby/src/scan_reply.go), so the reply arrives within the wait.
const joinWait = 3 * time.Second

// joinPoll is how often user.join checks for a route during joinWait.
const joinPoll = 250 * time.Millisecond

type opJoinArgs struct {
	Node string `query:"required"`
	Tier string
	In   string
	Out  string
}

// OpJoin makes this unclaimed node join the swarm of Node, a member of it, at
// Tier, user.TierMember when empty. It asks Node to carry the join
// (user.carry_join), signs the proposal of its membership with the node key,
// and claims this node with the membership Node hands over once the user
// signed it. The op waits while the caller stays connected, and a later call
// re-attaches to the same request. The reply is the membership.
// Spec: .ai/system/protocols/user/ops/user.join.md
//
// why the origin and caller gates of user.bootstrap: the op claims this node,
// so it admits the same queries; see isNodeOrManager.
// why: no named action guards this op; only the node itself or the manager may
// claim an unclaimed node (isNodeOrManager).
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
	tier, err := parseTier(args.Tier)
	if err != nil {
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

	m, err := mod.joinThrough(waitCtx, nodeID, tier)
	if err == nil {
		err = mod.claim(ctx, m)
	}
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(m)
}

// admitJoin returns the node a user.join query from q names, or the refusal
// of the query.
func (mod *Module) admitJoin(q *routing.IncomingQuery, node string) (*astral.Identity, error) {
	switch q.Origin() {
	case "", astral.OriginLocal:
	default:
		return nil, astral.NewErrOriginNotAllowed(q.Origin())
	}
	switch {
	case mod.ActiveContract() != nil:
		return nil, user.ErrAlreadyClaimed
	case !mod.isNodeOrManager(q.Caller()):
		return nil, auth.ErrNotPermitted
	}

	nodeID, err := mod.Dir.ResolveIdentity(node)
	switch {
	case err != nil:
		return nil, dir.ErrUnknownIdentity
	case nodeID.IsZero():
		return nil, astral.ErrZeroIdentity
	case nodeID.IsEqual(mod.node.Identity()):
		return nil, user.ErrJoinSelf
	}
	return nodeID, nil
}

// joinThrough asks carrier, as this node, to carry this node into its swarm
// at tier, and returns the membership carrier hands over once the user signed
// it. Each object carrier sends goes through a joinSession.
func (mod *Module) joinThrough(ctx *astral.Context, carrier *astral.Identity, tier user.Tier) (*auth.SignedContract, error) {
	s := &joinSession{mod: mod, carrier: carrier, tier: tier}
	client := userClient.New(carrier, core.NewClientAs(mod.node, mod.node.Identity()))
	err := client.CarryJoin(ctx, tier, func(obj astral.Object) (astral.Object, error) {
		return s.receive(ctx, obj)
	})
	switch {
	case err != nil:
		return nil, err
	case s.membership == nil:
		return nil, usermod.ErrNoMembershipHandedOver
	}
	return s.membership, nil
}

// findRoute gives user.join a route to nodeID on the local network. Unless the
// node is linked or resolves an endpoint, it scans with nearby and waits up to
// joinWait, bounded by ctx, for an endpoint. It returns without a route when
// none appears; the request then fails with route not found.
// Spec: .ai/system/protocols/user/ops/user.join.md
func (mod *Module) findRoute(ctx *astral.Context, nodeID *astral.Identity) {
	if mod.hasRoute(ctx, nodeID) {
		return
	}
	if err := mod.Nearby.Scan(); err != nil {
		mod.log.Logv(1, "join %v: nearby scan: %v", nodeID, err)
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
			mod.log.Logv(1, "join %v: no route after %v", nodeID, joinWait)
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
