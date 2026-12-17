package user

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/crypto"
	usermod "github.com/astralp2p/astrald/mod/user"
)

type opAdoptArgs struct {
	Node   string `query:"required"`
	Powers string
	In     string
	Out    string
}

// OpAdopt brings Node, an unclaimed node, into the swarm with Powers (power
// words, none when empty) through this node. It asks Node, as this node,
// to join through this node (user.join). Node then calls user.carry_join on
// this node, which files the join request and the proposal, and Node signs
// the proposal. When the caller is the user, the op approves the request as
// the issuer of the proposal, this node or the user, once Node has signed; on
// a node without the user key the request waits for user.answer_request on a
// node that holds it. When the caller is this node or its manager, the op
// approves the request only when this node issued the proposal. The op waits while
// the caller stays connected. The reply is the membership Node's join
// returns.
// Spec: .ai/system/protocols/user/ops/user.adopt.md
//
// why no network origin: a member could otherwise relay the query as the
// user and add any node to the swarm.
// why the user's call is the approval: the user names the node and the powers
// in the call, and the request this node files for them asks for nothing
// else.
// why the call of this node or its manager approves only as this node: this
// node then signs with its own key, which its manage_swarm power covers, and
// never with the user key.
// why no join protocol of its own: Node admits the invitation in user.join
// (admitJoin), signs its own proposal, and the user key signs the membership,
// so nothing bypasses SwarmState.
// why the wait ends with the connection: the adoption keeps no state, and a
// later call re-attaches to the same request (openJoinRequest).
//
// Design: https://wiki.satforge.dev/doc/join-nodes-through-a-carrier-and-the-user-key-claim-carry_join-and-answer_request-waqi5XhEp9
func (mod *Module) OpAdopt(ctx *astral.Context, q *routing.IncomingQuery, args opAdoptArgs) error {
	conn := q.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	nodeID, err := mod.admitAdopt(ctx, q, args.Node)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	words, err := userapi.ParsePowers(args.Powers)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	powers := strings.Join(words, ",")

	// why: the query to Node is this node's own, and a session without a
	// token has the Network zone stripped (mod/apphost/src/guest.go).
	ctx = ctx.IncludeZone(astral.ZoneNetwork)
	mod.findRoute(ctx, nodeID)

	// why: the caller sends nothing more, and only the conn tells the
	// adoption that nobody waits for its outcome.
	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	m, err := mod.adopt(waitCtx, q.Caller(), nodeID, powers)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(m)
}

// admitAdopt returns the node a user.adopt query from q names, or the
// refusal of the query.
//
// why the resolution before the authorization: the action carries the node.
// why the ban and the membership: the join this node carries would refuse
// both, after the node signed nothing; the refusal here names the cause.
func (mod *Module) admitAdopt(ctx *astral.Context, q *routing.IncomingQuery, node string) (*astral.Identity, error) {
	switch {
	case q.Origin() == astral.OriginNetwork:
		return nil, astral.NewErrOriginNotAllowed(q.Origin())
	case mod.ActiveContract() == nil:
		return nil, userapi.ErrNoActiveContract
	}

	nodeID, err := mod.resolveNode(node)
	switch {
	case err != nil:
		return nil, err
	case nodeID.IsEqual(mod.node.Identity()):
		return nil, userapi.ErrJoinSelf
	case !mod.mayAdopt(ctx, q.Caller(), nodeID):
		return nil, auth.ErrNotPermitted
	case mod.isBanned(nodeID):
		return nil, userapi.ErrExpelled
	case membershipIn(mod.swarmState, mod.Identity(), nodeID, time.Now()) != nil:
		return nil, usermod.ErrNodeAlreadyMember
	}
	return nodeID, nil
}

// mayAdopt reports whether caller may start the adoption of nodeID: the
// AdminSwarm action allows it (the user), or caller is this node or its
// manager and this node holds the manage_swarm power.
//
// why this node and its manager: they run the node that issues the
// membership, and they reach this op only locally (admitAdopt).
func (mod *Module) mayAdopt(ctx *astral.Context, caller, nodeID *astral.Identity) bool {
	if mod.Auth.Authorize(ctx, &userapi.AdminSwarmAction{Action: auth.NewAction(caller), Subject: nodeID}) {
		return true
	}
	node := mod.node.Identity()
	return mod.isNodeOrManager(caller) && mod.Auth.Authorize(ctx, &userapi.ManageSwarmAction{Action: auth.NewAction(node)})
}

// adopt asks target, as this node, to join the swarm through this node for
// powers, and returns the membership its join returns. Meanwhile it approves
// the join request (approveJoin): as any issuer when caller is the user, and
// only as this node when caller is this node or its manager.
func (mod *Module) adopt(ctx *astral.Context, caller, target *astral.Identity, powers string) (*auth.SignedContract, error) {
	ctx, cancel := ctx.WithCancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()

	// note: any other caller that passes AdminSwarm approves nothing, and its
	// request waits for the issuer's answer.
	isUser := caller.IsEqual(mod.Identity())
	if isUser || mod.isNodeOrManager(caller) {
		var only *astral.Identity
		if !isUser {
			only = mod.node.Identity()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			mod.approveJoin(ctx, target, powers, only)
		}()
	}

	self := mod.node.Identity()
	return userClient.New(target, core.NewClientAs(mod.node, self)).Join(ctx, self.String(), powers)
}

// approveJoin approves the open join request this node carries for joiner for
// powers once joiner has signed the proposal of its membership, as the issuer
// of that proposal: this node when it holds the manage_swarm power and the
// request fits it, else the user. A non-nil only limits the approval to a
// proposal that only issued. It returns when the request has its result or
// ctx ends.
//
// why after the joiner's signature: approveJoinRequest refuses a proposal
// the joiner has not signed.
// why the issuer of the proposal: each signer finds only the proposal it
// issues.
// note: the outcome and any expiry reach the caller through the target's
// Join, so the result of SwarmAwait is dropped.
func (mod *Module) approveJoin(ctx *astral.Context, joiner *astral.Identity, powers string, only *astral.Identity) {
	id := mod.awaitJoinRequest(ctx, joiner, powers)
	if id == nil {
		return
	}
	_, _ = mod.SwarmAwait(ctx, id, func(answer astral.Object) {
		s, ok := answer.(*userapi.ContractSignature)
		if !ok || !s.Signer.IsEqual(joiner) {
			return
		}
		obj, _ := mod.swarmState.Get(s.ProposalID)
		p, ok := obj.(*userapi.SignedContractProposal)
		if !ok || p.IsNil() || (only != nil && !p.Contract.Issuer.IsEqual(only)) {
			return
		}
		_, err := mod.answerRequest(ctx, p.Contract.Issuer, id, true)
		switch {
		case errors.Is(err, &crypto.ErrKeyNotHeld{}):
			mod.log.Logv(1, "adopt %v: this node holds no key of the user; the request %v waits for user.answer_request", joiner, id)
		case err != nil:
			mod.log.Error("adopt %v: approve the request %v as %v: %v", joiner, id, p.Contract.Issuer, err)
		}
	})
}

// awaitJoinRequest returns the ID of the open join request this node carries
// for joiner for powers, once SwarmState holds it, or nil when ctx ends first.
func (mod *Module) awaitJoinRequest(ctx *astral.Context, joiner *astral.Identity, powers string) *astral.ObjectID {
	// why: Scan sends until its ctx ends.
	ctx, cancel := ctx.WithCancel()
	defer cancel()

	carrier := mod.node.Identity()
	for id := range mod.swarmState.Scan(ctx, true) {
		obj, _ := mod.swarmState.Get(id)
		r, ok := obj.(*userapi.SignedJoinRequest)
		if ok && !r.IsNil() && r.Carrier.IsEqual(carrier) && r.Joiner.IsEqual(joiner) && string(r.Powers) == powers &&
			time.Now().Before(r.Timeout.Time()) {
			return id
		}
	}
	return nil
}
