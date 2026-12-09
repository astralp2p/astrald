package user

import (
	"errors"
	"slices"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
)

type opCarryJoinArgs struct {
	Tier string `query:"required"`
	In   string
	Out  string
}

// OpCarryJoin starts the join of the caller, a node linked to this claimed
// node, to the swarm at tier. It sends this node's membership first. It then
// sends the caller's membership when SwarmState holds one in force; else it
// sends the open join request this node carries for the caller and the
// proposal of the membership that answers it, and files each of the two that
// the set lacks. EOS ends the stream.
//
// why: no named action guards this op; it is the network entry of a join. It
// refuses members and expelled nodes, and files nothing the user does not
// have to answer.
// why a link: a joiner is a node, so it links to this node; an app a member
// relays for and a local caller hold no link.
// why this node's membership first: the joiner checks that its proposal and
// its membership name the issuer of that membership, and follows this node.
//
// Design: https://wiki.satforge.dev/doc/join-nodes-through-a-carrier-and-the-user-key-claim-carry_join-and-answer_request-waqi5XhEp9
func (mod *Module) OpCarryJoin(ctx *astral.Context, q *routing.IncomingQuery, args opCarryJoinArgs) error {
	ch := q.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	joiner := q.Caller()
	if !mod.Nodes.IsLinked(joiner) {
		return ch.Send(auth.ErrNotPermitted)
	}
	tier, err := parseTier(args.Tier)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if err := mod.waitReady(ctx); err != nil {
		return err
	}

	membership := mod.ActiveContract()
	switch {
	case membership == nil:
		return ch.Send(user.ErrNoActiveContract)
	case mod.isBanned(joiner):
		return ch.Send(user.ErrExpelled)
	}

	objs, err := mod.carryJoin(ctx, joiner, tier)
	switch {
	case errors.Is(err, usermod.ErrAlreadyMember), errors.Is(err, usermod.ErrTooManyJoinRequests):
		return ch.Send(astral.Err(err))
	case err != nil:
		mod.log.Error("carry the join of %v: %v", joiner, err)
		return ch.Send(astral.Err(err))
	}

	for _, obj := range slices.Concat([]astral.Object{membership}, objs, []astral.Object{&astral.EOS{}}) {
		if err := ch.Send(obj); err != nil {
			return err
		}
	}
	return nil
}

// carryJoin returns what user.carry_join sends joiner after this node's
// membership: the membership of joiner in force in SwarmState, else the open
// join request this node carries for joiner at tier and the proposal of the
// membership that answers it, filing each of the two that the set lacks.
//
// why the membership before the member check: a joiner the user approved
// while it was offline collects its membership here, from any member.
// why the lock: the lookup and the filing are one step, so two calls for one
// joiner file one request, and the caps hold for calls at once.
func (mod *Module) carryJoin(ctx *astral.Context, joiner *astral.Identity, tier user.Tier) ([]astral.Object, error) {
	if m := membershipIn(mod.swarmState, joiner, time.Now()); m != nil {
		return []astral.Object{m}, nil
	}
	if mod.IsSwarmMember(joiner) {
		return nil, usermod.ErrAlreadyMember
	}

	mod.carryMu.Lock()
	defer mod.carryMu.Unlock()

	r, err := mod.openJoinRequest(ctx, joiner, tier)
	if err != nil {
		return nil, err
	}
	p, err := mod.proposeJoin(ctx, r)
	if err != nil {
		return nil, err
	}
	return []astral.Object{r, p}, nil
}
