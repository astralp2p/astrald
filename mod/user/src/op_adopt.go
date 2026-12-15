package user

import (
	"errors"
	"sync"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/core"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	usermod "github.com/astralp2p/astrald/mod/user"
)

type opAdoptArgs struct {
	Node string `query:"required"`
	In   string
	Out  string
}

// OpAdopt brings Node, an unclaimed node, into the swarm through this node. It
// asks Node, as this node, to join through this node (user.join). Node then
// calls user.carry_join on this node, which files the join request and the
// proposal, and Node signs the proposal. The caller decides the issuer of the
// membership (c4_rolepath):
//   - the user: the user key issues it, and the op approves the request as the
//     user once Node has signed; on a node without the user key the request
//     waits for user.answer_request on a node that holds it;
//   - this node or its manager, on a node that holds ManageSwarmAction: this
//     node issues it, bounded by its own Membership and ManageSwarmAction
//     contract, and signs it with the node key once Node has signed; no user
//     key signs and no approval is needed;
//   - this node or its manager on any other node: the user key issues it, and
//     the request waits for the user's approval.
//
// The op waits while the caller stays connected. The reply is the membership
// Node's join returns.
// Spec: .ai/system/protocols/user/ops/user.adopt.md
//
// why no network origin: a member could otherwise relay the query as the
// user and add any node to the swarm.
// why the user's call is the approval: the user names the node in the call,
// and the request this node files for it asks for nothing else.
// why the node-key path needs the call of the node or its manager: only the
// record of that call (pendingAdoption) makes this node propose itself as
// the issuer, so a member that carries its own join through this node gets
// the user's Membership, never one from this node (c4_origin).
// why no join protocol of its own: Node admits the invitation in user.join
// (admitJoin), signs its own proposal, and the issuer signs the membership,
// so nothing bypasses SwarmState.
// why the wait ends with the connection: the adoption keeps no state beyond
// the call, and a later call re-attaches to the same request
// (openJoinRequest).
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

	// why: the query to Node is this node's own, and a session without a
	// token has the Network zone stripped (mod/apphost/src/guest.go).
	ctx = ctx.IncludeZone(astral.ZoneNetwork)
	mod.findRoute(ctx, nodeID)

	// why: the caller sends nothing more, and only the conn tells the
	// adoption that nobody waits for its outcome.
	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	m, err := mod.adopt(waitCtx, q.Caller(), nodeID)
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
		return nil, user.ErrNoActiveContract
	}

	nodeID, err := mod.resolveNode(node)
	switch {
	case err != nil:
		return nil, err
	case nodeID.IsEqual(mod.node.Identity()):
		return nil, user.ErrJoinSelf
	case !mod.Auth.Authorize(ctx, &user.AdoptNodeAction{Action: auth.NewAction(q.Caller()), Subject: nodeID}):
		return nil, auth.ErrNotPermitted
	case mod.isBanned(nodeID):
		return nil, user.ErrExpelled
	case mod.membershipIn(mod.Identity(), nodeID, time.Now()) != nil:
		return nil, usermod.ErrNodeAlreadyMember
	}
	return nodeID, nil
}

// adopt asks target, as this node, to join the swarm through this node, and
// returns the membership its join returns. When caller is the user, it
// approves the join request as the user meanwhile (approveJoin). When caller
// is this node or its manager and this node holds ManageSwarmAction, it
// records the adoption, so user.carry_join proposes a Membership from this
// node, and signs that Membership as its issuer meanwhile (approveAsIssuer).
// Any other caller's join waits for the user's approval.
func (mod *Module) adopt(ctx *astral.Context, caller, target *astral.Identity) (*auth.SignedContract, error) {
	ctx, cancel := ctx.WithCancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()

	self := mod.node.Identity()
	switch userID := mod.Identity(); {
	case caller.IsEqual(userID):
		wg.Add(1)
		go func() {
			defer wg.Done()
			mod.approveJoin(ctx, userID, target)
		}()
	case mod.isNodeOrManager(caller) && mod.Holds(self, manageSwarmAction):
		p, err := mod.newPendingAdoption()
		if err != nil {
			return nil, err
		}
		defer mod.adoptions.add(target, p)()
		wg.Add(1)
		go func() {
			defer wg.Done()
			mod.approveAsIssuer(ctx, target)
		}()
	}

	return userClient.New(target, core.NewClientAs(mod.node, self)).Join(ctx, self.String())
}

// approveJoin approves, as userID, the open join request this node carries
// for joiner once joiner has signed the proposal of its membership.
// It returns when the request has its result or ctx ends.
//
// why after the joiner's signature: approveJoinRequest refuses a proposal
// the joiner has not signed.
// note: the outcome and any expiry reach the caller through the target's
// Join, so the result of SwarmAwait is dropped.
func (mod *Module) approveJoin(ctx *astral.Context, userID, joiner *astral.Identity) {
	id := mod.awaitJoinRequest(ctx, joiner)
	if id == nil {
		return
	}
	_, _ = mod.SwarmAwait(ctx, id, func(answer astral.Object) {
		s, ok := answer.(*user.ContractSignature)
		if !ok || !s.Signer.IsEqual(joiner) {
			return
		}
		_, err := mod.answerRequest(ctx, userID, id, true, usermod.AnswerAsUser)
		switch {
		case errors.Is(err, &cryptomod.ErrKeyNotHeld{}):
			mod.log.Logv(1, "adopt %v: this node holds no key of the user; the request %v waits for user.answer_request", joiner, id)
		case err != nil:
			mod.log.Error("adopt %v: approve the request %v as the user: %v", joiner, id, err)
		}
	})
}

// awaitJoinRequest returns the ID of the open join request this node carries
// for joiner, once SwarmState holds it, or nil when ctx ends first.
func (mod *Module) awaitJoinRequest(ctx *astral.Context, joiner *astral.Identity) *astral.ObjectID {
	// why: Scan sends until its ctx ends.
	ctx, cancel := ctx.WithCancel()
	defer cancel()

	carrier := mod.node.Identity()
	for id := range mod.swarmState.Scan(ctx, true) {
		obj, _ := mod.swarmState.Get(id)
		r, ok := obj.(*user.SignedJoinRequest)
		if ok && !r.IsNil() && r.Carrier.IsEqual(carrier) && r.Joiner.IsEqual(joiner) &&
			time.Now().Before(r.Timeout.Time()) {
			return id
		}
	}
	return nil
}
