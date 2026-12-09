package user

import (
	"errors"
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
)

// NOTE: Legacy methods below are result of lack of universal solution to
// this set of problems

func (mod *Module) syncAlias(ctx *astral.Context, nodeID *astral.Identity) (err error) {
	ac := mod.ActiveContract()
	if ac == nil {
		return user.ErrNoActiveContract
	}

	// why this node as the caller: a member no longer relays as the user, and
	// only the user adds nodes (operator decision, 2026-12-01). The peer's
	// SeeSwarm admits this node by the membership the user key signed.
	var q = query.New(mod.node.Identity(), nodeID, user.OpInfo, nil)
	ch, err := query.Route(ctx, mod.node, q)
	if err != nil {
		return err
	}
	defer ch.Close()

	obj, err := ch.Receive()
	if err != nil {
		return err
	}

	// note: a remote node sends its refusal in-band, as an error object.
	if refusal, ok := obj.(*astral.ErrorMessage); ok {
		return fmt.Errorf("refused: %w", refusal)
	}

	info, ok := obj.(*user.Info)
	if !ok {
		return fmt.Errorf("protocol error: invalid object type %s", obj.ObjectType())
	}

	if len(info.NodeAlias) == 0 {
		return nil
	}

	if mod.Dir.DisplayName(ac.Issuer) == "" {
		mod.Dir.SetAlias(ac.Issuer, string(info.UserAlias))
	}

	mod.log.Info("syncAlias: updating %v alias %v", nodeID, info.NodeAlias)

	return mod.Dir.SetAlias(nodeID, string(info.NodeAlias))
}

// aliasPulls bounds the pulls of the alias of one member.
// note: provisional, like followRetryMax.
const aliasPulls = 5

// pullAlias pulls the alias of node, a member the swarm has just gained, and
// pulls again after a backoff that doubles from followRetryFirst while the
// pull fails, up to aliasPulls pulls.
//
// why again: node refuses user.info until it holds the membership of this
// node, which reaches it by its own follow of this node, and nothing reports
// when that happens.
func (mod *Module) pullAlias(node *astral.Identity) {
	delay := followRetryFirst
	for pull := 1; ; pull++ {
		err := mod.syncAlias(mod.ctx, node)
		if err == nil {
			return
		}
		if pull == aliasPulls || errors.Is(err, user.ErrNoActiveContract) {
			mod.log.Error("pull the alias of %v: %v", node, err)
			return
		}
		mod.log.Logv(1, "pull the alias of %v: %v", node, err)

		select {
		case <-mod.ctx.Done():
			return
		case <-mod.after(delay):
		}
		delay *= 2
	}
}

func (mod *Module) syncSiblings(ctx *astral.Context, with *astral.Identity) {
	ac := mod.ActiveContract()
	if ac == nil {
		return
	}

	contracts, err := mod.ActiveNodeContracts(ac.Issuer)
	if err != nil {
		mod.log.Error("syncSiblings: error getting active contracts: %v", err)
		return
	}

	for _, contract := range contracts {
		if contract.Subject.IsEqual(mod.node.Identity()) {
			continue
		}

		if contract.Subject.IsEqual(with) {
			continue
		}

		mod.Objects.Push(ctx, with, contract)
	}

}

// syncExpulsions pushes every ban in SwarmState issued by the active user to
// the remote node. The remote node's own ban is the subject's trigger to leave
// the swarm, and the subject's answer to it closes this node's links with the
// subject (AdmitLink).
// note: a member refuses every pushed ban but its own; it pulls the others
// from SwarmState.
func (mod *Module) syncExpulsions(ctx *astral.Context, with *astral.Identity) {
	ac := mod.ActiveContract()
	if ac == nil {
		return
	}

	for _, signed := range mod.expulsionsBy(ac.Issuer) {
		err := mod.Objects.Push(ctx, with, signed)
		if signed.Subject.IsEqual(with) && isBanAnswer(err) {
			mod.onBanAnswered(with)
		}
	}
}

func (mod *Module) pushActiveContract(ctx *astral.Context, remoteIdentity *astral.Identity) {
	contract := mod.ActiveContract()
	if contract == nil {
		return
	}

	mod.Objects.Push(ctx, remoteIdentity, contract)
}

// siblingPushTimeout bounds one push to a linked sibling.
const siblingPushTimeout = 15 * time.Second

// PushToSiblings sends obj to every linked sibling.
// why: each push runs on its own and is bounded, so a stalled sibling never
// delays the others.
func (mod *Module) PushToSiblings(ctx *astral.Context, obj astral.Object) {
	for _, sib := range mod.getSiblings() {
		go func() {
			pctx, cancel := ctx.WithTimeout(siblingPushTimeout)
			defer cancel()

			if err := mod.Objects.Push(pctx, sib, obj); err != nil {
				mod.log.Logv(1, "push %v to sibling %v: %v", obj.ObjectType(), sib, err)
			}
		}()
	}
}

// PushToLocalSwarm broadcasts obj to every member of the local swarm except the node itself.
func (mod *Module) PushToLocalSwarm(ctx *astral.Context, obj astral.Object) {
	for _, sib := range mod.LocalSwarm() {
		if sib.IsEqual(mod.node.Identity()) {
			continue
		}
		sib := sib
		mod.Objects.Push(ctx, sib, obj)
	}
}
