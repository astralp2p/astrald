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

// OpAdopt brings Node, an unclaimed node, into the swarm with Powers through
// this node: it invites Node to join (user.join), and Node then calls
// user.carry_join here. A call by the user or this node approves the join
// request; any other caller's request waits for user.answer_request.
// Spec: .ai/system/protocols/user/ops/user.adopt.md
func (mod *Module) OpAdopt(ctx *astral.Context, q *routing.IncomingQuery, args opAdoptArgs) error {
	conn := q.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if err := mod.waitReady(ctx); err != nil {
		return err
	}
	// why: a member could otherwise relay the query as the user and add any node.
	if q.Origin() == astral.OriginNetwork {
		return ch.Send(astral.Err(astral.NewErrOriginNotAllowed(q.Origin())))
	}
	if mod.ActiveContract() == nil {
		return ch.Send(astral.Err(userapi.ErrNoActiveContract))
	}
	words, err := userapi.ParsePowers(args.Powers)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	nodeID, err := mod.resolveNode(args.Node)
	switch {
	case err != nil:
	case nodeID.IsEqual(mod.node.Identity()):
		err = userapi.ErrJoinSelf
	case !mod.Auth.Authorize(ctx, adoptAction(q.Caller(), nodeID, words)):
		err = auth.ErrNotPermitted
	case mod.isBanned(nodeID):
		err = userapi.ErrExpelled
	case membershipIn(mod.swarmState, mod.Identity(), nodeID, time.Now()) != nil:
		err = usermod.ErrNodeAlreadyMember
	}
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	// why: a session without a token has the Network zone stripped (mod/apphost/src/guest.go).
	ctx = ctx.IncludeZone(astral.ZoneNetwork)
	mod.findRoute(ctx, nodeID)

	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()
	m, err := mod.adopt(waitCtx, q.Caller(), nodeID, strings.Join(words, ","))
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(m)
}

func adoptAction(actor, node *astral.Identity, words []string) *userapi.AdoptNodeAction {
	a := &userapi.AdoptNodeAction{Check: auth.NewCheck(actor), NodeID: node, Powers: []astral.String8{}}
	for _, w := range words {
		role, _ := userapi.PowerRole(w)
		a.Powers = append(a.Powers, astral.String8(role))
	}
	return a
}

// adopt asks target, as this node, to join through this node, and returns the
// membership its join returns.
func (mod *Module) adopt(ctx *astral.Context, caller, target *astral.Identity, powers string) (*auth.SignedContract, error) {
	ctx, cancel := ctx.WithCancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()

	isUser, isNode := caller.IsEqual(mod.Identity()), caller.IsEqual(mod.node.Identity())
	if isUser || isNode {
		var only *astral.Identity
		if isNode {
			only = caller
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

// approveJoin approves the join request this node carries for joiner, as the
// issuer of the proposal joiner signed; a non-nil only limits it to proposals
// only issued.
// note: the outcome reaches the caller through the target's Join, so the result of SwarmAwait is dropped.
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
// for joiner, or nil when ctx ends first.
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
