package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeApproveJoin allows the user to approve a join, and this node when
// the auth walk allows it ManageSwarmAction, and nobody else.
//
// why the user: the approval signs the membership with the user key.
// why this node: a manager node admits a node with its own key (join decision
// 5); only the carrier files the proposal that names it, so no other node's
// signature answers a request.
// why no other power clause: a manager or a Privileged node holds the right
// only through a contract the user signs, never through its role.
func (mod *Module) AuthorizeApproveJoin(ctx *astral.Context, a *user.ApproveJoinAction) bool {
	actor := a.Actor()
	return mod.authorizeUser(actor) ||
		(!actor.IsZero() && actor.IsEqual(mod.node.Identity()) &&
			mod.Auth.Authorize(ctx, &user.ManageSwarmAction{Action: auth.NewAction(actor)}))
}

// AuthorizeApproveExpel allows the user to approve an expulsion, and nobody
// else.
//
// why: only the user expels (operator, 2026-12-01), so no power covers it.
func (mod *Module) AuthorizeApproveExpel(_ *astral.Context, a *user.ApproveExpelAction) bool {
	return mod.authorizeUser(a.Actor())
}

// authorizeUser allows the user identity, and nobody else.
//
// why: a zero actor is refused first. The user identity is nil on an unclaimed
// node, and Identity.IsEqual reports a zero identity equal to nil.
// why this node is not in the rule: a local caller carrying no identity is
// promoted to it (core/router.go).
func (mod *Module) authorizeUser(actor *astral.Identity) bool {
	return !actor.IsZero() && actor.IsEqual(mod.Identity())
}
