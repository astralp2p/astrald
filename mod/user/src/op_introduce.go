package user

import (
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/core"
)

// introduceWait bounds the work of user.introduce after its checks: the route,
// the membership exchange and the wait for the named node's membership.
// note: provisional, the bound of the push the op made before.
// note: a parent deadline that comes first bounds the work too.
const introduceWait = 30 * time.Second

type opIntroduceArgs struct {
	Identity string `query:"required"`
	In       string
	Out      string
}

// OpIntroduce makes this node and the named node, two members of one swarm,
// meet through SwarmState. The two nodes exchange their memberships
// (user.exchange_membership), and each admits the other's by its signatures
// and its anchor. The reply is an ack, or an error. Nothing is pushed.
// Requires an active contract; the caller must be authorized for
// user.AdminSwarmAction over the named node and must not be expelled
// (auth.ErrNotPermitted otherwise).
// Spec: .ai/system/protocols/user/ops/user.introduce.md
//
// why no network origin: the op makes this node read and follow any target,
// so only a caller on this node starts it.
// note: no node relays as the user since AUTH-RELAY #693 (handleRelayQuery in
// mod/nodes/src/mux.go), so the check is defence in depth.
// note: a shell.shell command carries its session's origin
// (mod/shell/src/session.go), so a command of a shell session over a link is
// refused too.
func (mod *Module) OpIntroduce(ctx *astral.Context, q *routing.IncomingQuery, args opIntroduceArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(q.Origin()))
	}
	// why: the ban checks read the set Run builds before ready.
	if err := mod.waitReady(ctx); err != nil {
		return err
	}

	ac := mod.ActiveContract()
	if ac == nil {
		return ch.Send(user.ErrNoActiveContract)
	}

	// why: the action carries the node, so resolution runs before authorization.
	nodeID, err := mod.resolveNode(args.Identity)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if nodeID.IsEqual(mod.node.Identity()) || nodeID.IsEqual(mod.Identity()) {
		return ch.Send(user.ErrIntroduceSelf)
	}

	// why the ban check: the veto this module registers makes Authorize refuse a
	// banned caller already; the op names the refusal itself so it does not rest
	// on the auth module alone, and it asks the predicate the veto asks.
	if !mod.Auth.Authorize(ctx, &user.AdminSwarmAction{
		Action:  auth.NewAction(q.Caller()),
		Subject: nodeID,
	}) || mod.isBanned(q.Caller()) {
		return ch.Send(auth.ErrNotPermitted)
	}

	if err := mod.introduce(ctx, ac, nodeID); err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(&astral.Ack{})
}

// introduce exchanges memberships with nodeID (user.exchange_membership):
// nodeID adds ac, this node's membership, and answers its own, which this node
// adds. Then this node follows the set of nodeID, and introduce returns once
// it counts nodeID as a member. nodeID follows this node's set once it learns
// ac (SwarmMemberJoined, object_receiver.go).
//
// why the exchange: SeeSwarm admits a member only by the membership the
// serving node holds, and the two nodes hold none of each other's, so each
// would refuse the other's follow. Each node admits the other's membership as
// every entry, so neither accepts a pushed contract.
// why the wait: the membership of nodeID can rest on a membership this node
// lacks, such as the one of the manager node that admitted nodeID; the follow
// pulls it, and only then is the membership of nodeID admitted.
// why no explicit link: the exchange routes over a direct link to nodeID,
// which it opens when none exists (mod/nodes/src/query_router.go).
func (mod *Module) introduce(ctx *astral.Context, ac *auth.SignedContract, nodeID *astral.Identity) error {
	if ac.ExpiresAt.Time().Before(time.Now()) {
		return auth.ErrContractExpired
	}
	if mod.isExpelled(mod.Identity(), nodeID) {
		return user.ErrExpelled
	}

	// why: the exchange is this node's own query, and a session without a
	// token has the Network zone stripped (mod/apphost/src/guest.go).
	ctx, cancel := ctx.IncludeZone(astral.ZoneNetwork).WithTimeout(introduceWait)
	defer cancel()

	mod.findRoute(ctx, nodeID)
	self := mod.node.Identity()
	client := userClient.New(nodeID, core.NewClientAs(mod.node, self))
	theirs, err := client.ExchangeMembership(ctx.WithIdentity(self), ac)
	if err != nil {
		return err
	}
	mod.admitMembership(ctx, theirs, nodeID)
	mod.swarmChanged(nodeID)
	return mod.awaitMember(ctx, nodeID)
}

// awaitMember returns once this node counts nodeID as a member of its swarm,
// or with an error once ctx ends.
func (mod *Module) awaitMember(ctx *astral.Context, nodeID *astral.Identity) error {
	poll := time.NewTicker(joinPoll)
	defer poll.Stop()
	for !mod.IsSwarmMember(nodeID) {
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for the membership of %v: %w", nodeID, ctx.Err())
		case <-poll.C:
		}
	}
	return nil
}
