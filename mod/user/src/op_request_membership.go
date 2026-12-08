package user

import (
	"errors"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

// errRequestTierNotMember answers a membership request that names a tier above member.
var errRequestTierNotMember = errors.New("request_membership issues member only; a higher tier comes only from user.adopt on an unclaimed node")

type opRequestMembershipArgs struct {
	Tier string
	In   string
	Out  string
}

// OpRequestMembership allows a caller node to request membership in this node's swarm.
// Requires an active contract; applies the swarm join-request policy to the caller before issuing membership.
// It issues user.TierMember only. A tier argument naming another tier is refused before the policy runs.
// Pushes the resulting signed contract to the local swarm asynchronously.
//
// why: no named action guards this op; the swarm join policy decides every
// requester, and only a claimed node answers.
func (mod *Module) OpRequestMembership(ctx *astral.Context, q *routing.IncomingQuery, args opRequestMembershipArgs) (err error) {
	conn := q.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	ctx = ctx.IncludeZone(astral.ZoneNetwork)

	ac := mod.ActiveContract()

	if ac == nil {
		// We don't have an active contract to invite
		return ch.Send(user.ErrNoActiveContract)
	}

	// why: a requester joins as a Member only (matrix, operator 2026-12-08). A
	// higher tier is the user's choice through user.adopt, which reaches only an
	// unclaimed node: user.accept_membership refuses a claimed one, so a node
	// that joined here stays a Member until its membership expires or it is
	// expelled. No path promotes a Member today.
	// why refused and not ignored: a requester asking for a higher tier would
	// otherwise get a Member membership without being told.
	tier, err := parseTier(args.Tier)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if tier != user.TierMember {
		return ch.Send(astral.Err(errRequestTierNotMember))
	}

	target := q.Caller()

	// why: the requester sends nothing more, and only the conn tells a waiting
	// decision that nobody waits for its answer.
	policyCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	// note: the policy decides on the requester alone; user.SwarmJoinRequest
	// carries no tier, because a requester gets user.TierMember only.
	dec, err := mod.GetSwarmJoinPolicy()(policyCtx, &user.SwarmJoinRequest{Requester: target})
	switch {
	case err != nil:
		mod.log.Logv(1, "join request from %v declined: %v", target, err)
		return ch.Send(user.ErrRequestDeclined)
	case !bool(dec.Allow):
		return ch.Send(user.ErrRequestDeclined)
	}

	signed, err := mod.IssueMembership(ctx, target, tier)
	if err != nil {
		return ch.Send(astral.NewError(err.Error()))
	}

	err = mod.Auth.IndexContract(ctx, signed)
	if err != nil {
		return ch.Send(astral.NewError(err.Error()))
	}

	_, err = mod.Objects.Store(ctx, mod.Objects.WriteDefault(), signed)
	if err != nil {
		return ch.Send(astral.NewError(err.Error()))
	}

	go mod.PushToLocalSwarm(mod.ctx, signed)

	// why: PushToLocalSwarm only sends the new contract, leaving the invitee
	// without the inviter's own and sibling contracts. The LinkCreatedEvent
	// trigger already fired before indexing, so sync the joined node here.
	mod.Scheduler.Schedule(mod.NewSyncNodesTask(signed.Subject))

	return ch.Send(signed)
}
