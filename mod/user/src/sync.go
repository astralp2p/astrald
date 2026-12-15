package user

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
)

func (mod *Module) syncAlias(ctx *astral.Context, nodeID *astral.Identity) (err error) {
	swarmUser := mod.Identity()
	if swarmUser == nil {
		return user.ErrNoActiveContract
	}

	// why this node as the caller: a member no longer relays as the user
	// (operator decision, 2026-12-01). The peer's SeeSwarm admits this node
	// by its Membership, which the user or a ManageSwarmAction holder issued.
	var q = query.New(mod.node.Identity(), nodeID, user.OpInfo, nil)
	ch, err := query.Route(ctx, mod.node, q)
	if err != nil {
		return err
	}
	defer ch.Close()
	// why: the module's stop waits for the alias pull (pullGroup), so a peer
	// that withholds its answer must not hold the receive until the link closes.
	stopClose := context.AfterFunc(ctx, func() { ch.Close() })
	defer stopClose()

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

	if mod.Dir.DisplayName(swarmUser) == "" {
		mod.Dir.SetAlias(swarmUser, string(info.UserAlias))
	}

	mod.log.Info("syncAlias: updating %v alias %v", nodeID, info.NodeAlias)

	return mod.Dir.SetAlias(nodeID, string(info.NodeAlias))
}

// aliasPulls bounds the pulls of the alias of one member.
// note: provisional, like swarmRetryMax.
const aliasPulls = 5

// pullAlias pulls the alias of node, a member the swarm has just gained, and
// pulls again after the swarm retry backoff while the pull fails, up to
// aliasPulls pulls.
//
// why again: node refuses user.info until it holds the membership of this
// node, which reaches it by its own follow of this node, and nothing reports
// when that happens.
func (mod *Module) pullAlias(node *astral.Identity) {
	delay := swarmRetryFirst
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
		delay = nextSwarmRetry(delay)
	}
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
