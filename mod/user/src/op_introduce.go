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

// introduceWait bounds the route, the exchange and the wait of user.introduce.
const introduceWait = 30 * time.Second

type opIntroduceArgs struct {
	Identity string `query:"required"`
	In       string
	Out      string
}

// OpIntroduce makes this node and the named node, two members of one swarm,
// exchange their memberships (user.exchange_membership).
// Spec: .ai/system/protocols/user/ops/user.introduce.md
func (mod *Module) OpIntroduce(ctx *astral.Context, q *routing.IncomingQuery, args opIntroduceArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: the op makes this node read and follow any target.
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

	nodeID, err := mod.resolveNode(args.Identity)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if nodeID.IsEqual(mod.node.Identity()) || nodeID.IsEqual(mod.Identity()) {
		return ch.Send(user.ErrIntroduceSelf)
	}

	// why the ban check: it binds every caller, so it does not rest on the auth module's veto alone.
	if !mod.Auth.Authorize(ctx, &user.IntroduceNodeAction{Check: auth.NewCheck(q.Caller()), SubjectID: nodeID}) ||
		mod.isBanned(q.Caller()) {
		return ch.Send(auth.ErrNotPermitted)
	}

	if err := mod.introduce(ctx, ac, nodeID); err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(&astral.Ack{})
}

// introduce exchanges memberships with nodeID and returns once this node
// counts nodeID as a member.
// why the wait: nodeID's membership can rest on its manager's, which the follow pulls first.
func (mod *Module) introduce(ctx *astral.Context, ac *auth.SignedContract, nodeID *astral.Identity) error {
	if ac.ExpiresAt.Time().Before(time.Now()) {
		return auth.ErrContractExpired
	}
	if mod.isExpelled(mod.Identity(), nodeID) {
		return user.ErrExpelled
	}

	// why: a session without a token has the Network zone stripped (mod/apphost/src/guest.go).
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
