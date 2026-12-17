package user

import (
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
)

type opCarryJoinArgs struct {
	Powers string
	In     string
	Out    string
}

// OpCarryJoin carries the join of the caller, a node linked to this claimed
// node, to the swarm for powers: it sends this node's membership, then the
// caller's membership if one is in force, else the join request and proposal
// it files, and the answers until the caller's membership arrives.
// why a link: a joiner is a node; an app a member relays for and a local caller hold no link.
// Design: https://wiki.satforge.dev/doc/join-nodes-through-a-carrier-and-the-user-key-claim-carry_join-and-answer_request-waqi5XhEp9
func (mod *Module) OpCarryJoin(ctx *astral.Context, q *routing.IncomingQuery, args opCarryJoinArgs) error {
	conn := q.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	joiner := q.Caller()
	if !mod.Nodes.IsLinked(joiner) {
		return ch.Send(auth.ErrNotPermitted)
	}
	words, err := userapi.ParsePowers(args.Powers)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	powers := strings.Join(words, ",")
	if err := mod.waitReady(ctx); err != nil {
		return err
	}

	membership := mod.ActiveContract()
	switch {
	case membership == nil:
		return ch.Send(userapi.ErrNoActiveContract)
	case mod.isBanned(joiner):
		return ch.Send(userapi.ErrExpelled)
	}

	// why: the joiner roots a manager-issued membership in the user by the manager's own.
	if !membership.Issuer.IsEqual(mod.Identity()) {
		links, err := mod.Auth.SignedContracts().WithIssuer(mod.Identity()).WithSubject(membership.Issuer).
			WithAction(&userapi.SwarmManagerRole{}).Find(ctx)
		i := slices.IndexFunc(links, func(sc *auth.SignedContract) bool { return userapi.IsMembership(sc.Contract) })
		if err != nil || i < 0 {
			return ch.Send(userapi.ErrNoActiveContract)
		}
		if err := ch.Send(links[i]); err != nil {
			return err
		}
	}

	join, err := mod.carryJoin(ctx, joiner, powers)
	switch {
	case errors.Is(err, usermod.ErrTooManyJoinRequests):
		return ch.Send(astral.Err(err))
	case err != nil:
		mod.log.Error("carry the join of %v: %v", joiner, err)
		return ch.Send(astral.Err(err))
	}

	if err := ch.Send(membership); err != nil {
		return err
	}
	return mod.carrySession(ctx, conn, ch, join)
}

type carriedJoin struct {
	membership *auth.SignedContract
	request    *userapi.SignedJoinRequest
	proposal   *userapi.SignedContractProposal
}

// carrySession streams what follows this node's membership in user.carry_join.
func (mod *Module) carrySession(ctx *astral.Context, conn io.ReadWriteCloser, ch *channel.Channel, join carriedJoin) error {
	if join.membership != nil {
		if err := ch.Send(join.membership); err != nil {
			return err
		}
		return ch.Send(&astral.EOS{})
	}

	if err := ch.Send(join.request); err != nil {
		return err
	}
	if err := mod.askJoinerSignature(ctx, ch, join.proposal); err != nil {
		return ch.Send(astral.Err(err))
	}

	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	m, err := mod.awaitJoin(waitCtx, ch, join.request)
	switch {
	case waitCtx.Err() != nil:
		// note: nil when the joiner left, ctx.Err() when the node stops.
		return ctx.Err()
	case err != nil:
		return ch.Send(astral.Err(err))
	}
	if err := ch.Send(m); err != nil {
		return err
	}
	return ch.Send(&astral.EOS{})
}

// askJoinerSignature asks the joiner to sign p, unless the set holds its
// signature, and adds the signature.
// why the second look under the lock: ECDSA signatures are randomized, so concurrent sessions would add one each.
func (mod *Module) askJoinerSignature(ctx *astral.Context, ch *channel.Channel, p *userapi.SignedContractProposal) error {
	id, err := astral.ResolveObjectID(p)
	if err != nil {
		return err
	}
	joiner := p.Contract.Subject
	if signedBy(mod.swarmState, id, joiner) {
		return nil
	}
	if err := ch.Send(p); err != nil {
		return err
	}
	var sig *crypto.Signature
	if err := ch.Switch(channel.Expect(&sig), channel.FailOnEOF()); err != nil {
		return err
	}

	mod.carryMu.Lock()
	defer mod.carryMu.Unlock()
	if signedBy(mod.swarmState, id, joiner) {
		return nil
	}
	_, err = mod.swarmState.Add(ctx, &userapi.ContractSignature{ProposalID: id, Signer: joiner, Sig: sig})
	return err
}

// awaitJoin returns the membership that answers r, or ErrRequestExpired, and
// sends ch every other answer but a proposal.
func (mod *Module) awaitJoin(ctx *astral.Context, ch *channel.Channel, r *userapi.SignedJoinRequest) (astral.Object, error) {
	id, err := astral.ResolveObjectID(r)
	if err != nil {
		return nil, err
	}
	return mod.SwarmAwait(ctx, id, func(answer astral.Object) {
		if _, ok := answer.(*userapi.SignedContractProposal); !ok {
			_ = ch.Send(answer)
		}
	})
}

// carryJoin returns joiner's membership in force, else the join request and
// proposal this node files or finds for it.
// why the lock: two calls for one joiner file one request, and the caps hold.
func (mod *Module) carryJoin(ctx *astral.Context, joiner *astral.Identity, powers string) (carriedJoin, error) {
	if m := membershipIn(mod.swarmState, mod.Identity(), joiner, time.Now()); m != nil {
		return carriedJoin{membership: m}, nil
	}
	mod.carryMu.Lock()
	defer mod.carryMu.Unlock()

	r, err := mod.openJoinRequest(ctx, joiner, powers)
	if err != nil {
		return carriedJoin{}, err
	}
	p, err := mod.proposeJoin(ctx, r)
	if err != nil {
		return carriedJoin{}, err
	}
	return carriedJoin{request: r, proposal: p}, nil
}
