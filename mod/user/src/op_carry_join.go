package user

import (
	"errors"
	"io"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

type opCarryJoinArgs struct {
	In  string
	Out string
}

// OpCarryJoin carries the join of the caller, a node linked to this claimed
// node, to the swarm. It sends this node's chain first, root first, then this
// node's membership (c4_chain): the chain is what the membership rests on
// when a ManageSwarmAction holder issued it (swarmstate.ChainOf), and empty
// when the user did. When this node issues the caller's membership, it then
// sends the contracts that membership rests on: this node's
// ManageSwarmAction contract with its chain (carrierChain). It then
// sends the caller's membership and EOS when SwarmState holds one in force.
// Else it sends the open join request this node carries for the caller and,
// while the set lacks the caller's signature on it, the proposal of the
// membership that answers the request; it files each of the two that the set
// lacks. The membership is from the user, or from this node while a
// user.adopt call on the node-key path records the caller (pendingAdoption).
// The caller replies to the proposal with its signature, which the op
// adds. The op then streams the answers to the request while the caller stays
// connected, and ends with the caller's membership and EOS once SwarmState
// holds it, or with ErrRequestExpired.
//
// why: no named action guards this op; it is the network entry of a join. It
// hands a member its membership, refuses expelled nodes, and files nothing
// the user does not have to answer.
// why a link: a joiner is a node, so it links to this node; an app a member
// relays for and a local caller hold no link.
// why this node's chain and membership first: the joiner reads the swarm's
// user from the issuer of the chain's root, checks that its proposal and its
// membership rest on that user, and follows this node.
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

	adoption := mod.adoptions.get(joiner)
	join, err := mod.carryJoin(ctx, joiner, adoption)
	switch {
	case errors.Is(err, usermod.ErrTooManyJoinRequests):
		return ch.Send(astral.Err(err))
	case err != nil:
		mod.log.Error("carry the join of %v: %v", joiner, err)
		return ch.Send(astral.Err(err))
	}

	for _, sc := range mod.carrierChain(membership, adoption, join.membership) {
		if err := ch.Send(sc); err != nil {
			return err
		}
	}
	return mod.carrySession(ctx, conn, ch, join)
}

// carrierChain returns what user.carry_join sends before the join, root
// first and each once: the chain of membership, this node's own; then, when
// this node issues the joiner's membership, the contracts that membership
// rests on: the ManageSwarmAction contract and its chain that adoption
// records, or the chain of handed, the joiner's membership in force, when
// this node issued it; and last membership (c4_chain).
//
// why the chain of handed: a joiner that collects a membership this node
// issued after the adoption ended checks it against the chain it reads, as
// it checks the proposal (joinSession.check).
// why each once: a ManageSwarmAction contract rests on a Membership of this
// node, often this node's own, which the stream sends last.
// why membership last: a joiner may read the chain until the carrier's own
// Membership, as user.carry_join step 1 describes it.
func (mod *Module) carrierChain(membership *auth.SignedContract, adoption *pendingAdoption, handed *auth.SignedContract) []*auth.SignedContract {
	swarmUser := mod.Identity()
	chain := swarmstate.ChainOf(mod.swarmState, swarmUser, membership)
	if adoption != nil {
		chain = append(chain, adoption.chain...)
	}
	if handed != nil && handed.Issuer.IsEqual(mod.node.Identity()) {
		chain = append(chain, swarmstate.ChainOf(mod.swarmState, swarmUser, handed)...)
	}
	links := appendNew([]*auth.SignedContract{membership}, chain...)
	return append(links[1:], membership)
}

// appendNew appends to links, in order, each of more whose entry ID links
// does not hold.
func appendNew(links []*auth.SignedContract, more ...*auth.SignedContract) []*auth.SignedContract {
	seen := map[astral.ObjectID]bool{}
	for _, sc := range links {
		if id, err := astral.ResolveObjectID(sc); err == nil {
			seen[*id] = true
		}
	}
	for _, sc := range more {
		id, err := astral.ResolveObjectID(sc)
		if err != nil || seen[*id] {
			continue
		}
		seen[*id] = true
		links = append(links, sc)
	}
	return links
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
// join request this node carries for joiner and the proposal of the
// membership that answers it, filing each of the two that the set lacks. The
// proposal is from this node when adoption, the record of a user.adopt call
// for joiner, is set (proposeJoin).
//
// why the membership first: a joiner the user approved while it was offline
// collects its membership here, from any member.
// note: a member is a node with a Membership in force in SwarmState
// (IsSwarmMember), so the lookup answers every member.
// why the lock: the lookup and the filing are one step, so two calls for one
// joiner file one request, and the caps hold for calls at once.
func (mod *Module) carryJoin(ctx *astral.Context, joiner *astral.Identity, adoption *pendingAdoption) (carriedJoin, error) {
	if m := mod.membershipIn(mod.Identity(), joiner, time.Now()); m != nil {
		return carriedJoin{membership: m}, nil
	}

	mod.carryMu.Lock()
	defer mod.carryMu.Unlock()

	r, err := mod.openJoinRequest(ctx, joiner)
	if err != nil {
		return carriedJoin{}, err
	}
	p, err := mod.proposeJoin(ctx, r, adoption)
	if err != nil {
		return carriedJoin{}, err
	}
	return carriedJoin{request: r, proposal: p}, nil
}
