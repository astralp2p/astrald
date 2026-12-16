package user

import (
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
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
// node, to the swarm for powers. It sends this node's membership first, after
// the user's membership of its issuer when a manager node issued it. It then
// sends the caller's membership and EOS when SwarmState holds one in force.
// Else it sends the open join request this node carries for the caller and,
// while the set lacks the caller's signature on it, the proposal of the
// membership that answers the request; it files each of the two that the set
// lacks. The caller replies to the proposal with its signature, which the op
// adds. The op then streams the answers to the request while the caller stays
// connected, and ends with the caller's membership and EOS once SwarmState
// holds it, or with ErrRequestExpired.
//
// why: no named action guards this op; it is the network entry of a join. It
// refuses members and expelled nodes, and files nothing the user does not
// have to answer.
// why a link: a joiner is a node, so it links to this node; an app a member
// relays for and a local caller hold no link.
// why this node's membership first: the joiner checks that its proposal and
// its membership name the user or this node as issuer, and follows this node.
// why the wait ends with the connection: nobody else reads its outcome, and
// a joiner that calls again, after a restart of either node, re-attaches to
// the same request.
//
// Design: https://wiki.satforge.dev/doc/join-nodes-through-a-carrier-and-the-user-key-claim-carry_join-and-answer_request-waqi5XhEp9
func (mod *Module) OpCarryJoin(ctx *astral.Context, q *routing.IncomingQuery, args opCarryJoinArgs) error {
	conn := q.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	joiner := q.Caller()
	if !mod.Nodes.IsLinked(joiner) {
		return ch.Send(auth.ErrNotPermitted)
	}
	words, err := user.ParsePowers(args.Powers)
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
		return ch.Send(user.ErrNoActiveContract)
	case mod.isBanned(joiner):
		return ch.Send(user.ErrExpelled)
	}

	// why: a node a manager admitted holds a membership the manager issued, and
	// the joiner roots it in the user by the membership of the manager.
	if !membership.Issuer.IsEqual(mod.Identity()) {
		links, err := mod.Auth.SignedContracts().WithIssuer(mod.Identity()).WithSubject(membership.Issuer).
			WithAction(&user.ManageSwarmAction{}).Find(ctx)
		// why: the index holds only contracts in force; the one that expires
		// last outlives the others.
		links = slices.DeleteFunc(links, func(sc *auth.SignedContract) bool { return !user.IsMembership(sc.Contract) })
		if err != nil || len(links) == 0 {
			return ch.Send(user.ErrNoActiveContract)
		}
		last := slices.MaxFunc(links, func(a, b *auth.SignedContract) int { return a.ExpiresAt.Time().Compare(b.ExpiresAt.Time()) })
		if err := ch.Send(last); err != nil {
			return err
		}
	}

	join, err := mod.carryJoin(ctx, joiner, powers)
	switch {
	case errors.Is(err, usermod.ErrAlreadyMember), errors.Is(err, usermod.ErrTooManyJoinRequests):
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

// carriedJoin is what user.carry_join carries for a joiner after this node's
// membership: the joiner's membership in force, or else the open join request
// and the proposal of the membership that answers it.
type carriedJoin struct {
	membership *auth.SignedContract
	request    *user.SignedJoinRequest
	proposal   *user.SignedContractProposal
}

// carrySession streams what follows this node's membership in
// user.carry_join for join: the joiner's membership it hands over, or else
// the join request, the proposal while the joiner has not signed it, and the
// answers to the request until SwarmState holds the joiner's membership. It
// ends with that membership and EOS, or with an error.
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

	// why: the joiner sends nothing more, and only the conn tells the wait
	// that nobody waits for its outcome.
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

// askJoinerSignature sends p, the proposal of a join, to the joiner, its
// subject, and adds the signature the joiner replies with as its
// ContractSignature on p. It sends nothing when the set holds a signature of
// the joiner on p.
//
// why the second look under the lock: sessions of one joiner at once each ask
// it to sign, and a node key signs with randomized ECDSA, so each reply would
// be another entry; the set keeps the first.
// note: admission checks that the signature verifies against the contract of
// p.
func (mod *Module) askJoinerSignature(ctx *astral.Context, ch *channel.Channel, p *user.SignedContractProposal) error {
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
	_, err = mod.swarmState.Add(ctx, &user.ContractSignature{ProposalID: id, Signer: joiner, Sig: sig})
	return err
}

// awaitJoin waits on the join request r until SwarmState holds the membership
// that answers it, or ctx ends, and sends ch every other answer to r but a
// proposal. It returns the membership, or ErrRequestExpired.
//
// why no proposal: the joiner replies to a proposal with its signature, and
// askJoinerSignature alone reads one.
// note: a send fails only when the joiner left, which ends ctx.
func (mod *Module) awaitJoin(ctx *astral.Context, ch *channel.Channel, r *user.SignedJoinRequest) (astral.Object, error) {
	id, err := astral.ResolveObjectID(r)
	if err != nil {
		return nil, err
	}
	return mod.SwarmAwait(ctx, id, func(answer astral.Object) {
		if _, ok := answer.(*user.SignedContractProposal); !ok {
			_ = ch.Send(answer)
		}
	})
}

// carryJoin returns what user.carry_join carries for joiner after this node's
// membership: the membership of joiner in force in SwarmState, else the open
// join request this node carries for joiner for powers and the proposal of the
// membership that answers it, filing each of the two that the set lacks.
//
// why the membership before the member check: a joiner the user approved
// while it was offline collects its membership here, from any member.
// why the lock: the lookup and the filing are one step, so two calls for one
// joiner file one request, and the caps hold for calls at once.
func (mod *Module) carryJoin(ctx *astral.Context, joiner *astral.Identity, powers string) (carriedJoin, error) {
	if m := membershipIn(mod.swarmState, joiner, time.Now()); m != nil {
		return carriedJoin{membership: m}, nil
	}
	if mod.IsSwarmMember(joiner) {
		return carriedJoin{}, usermod.ErrAlreadyMember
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
