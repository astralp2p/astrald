package user

import (
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeApproveJoin allows the user and every ManageSwarmAction holder
// other than this node to approve a join (authorizeUserOrSwarmManager).
//
// why holders: a ManageSwarmAction holder adds nodes (c9_addnodes, operator
// 2026-12-14).
// note: the approval signs the Membership with the user key, so a holder
// approves only on a node that holds it, and only as a caller that may
// choose the user key (mayAnswerAsUser, c7_asuser_gate).
// note: the appointed manager approves through its own clause, on a query
// from this node, and asks this node for the user key's signature
// (managerAnswer, c7_reversal).
func (mod *Module) AuthorizeApproveJoin(_ *astral.Context, a *user.ApproveJoinAction) bool {
	return mod.authorizeUserOrSwarmManager(a.Actor())
}

// AuthorizeApproveExpel allows the user and every ManageSwarmAction holder
// other than this node to approve an expulsion (authorizeUserOrSwarmManager).
//
// why holders: a ManageSwarmAction holder expels nodes (c9_addnodes, operator
// 2026-12-14).
// note: the Expulsion that answers is signed with the user key, so a holder
// approves only on a node that holds it, and only as a caller that may
// choose the user key (mayAnswerAsUser, c7_asuser_gate; a ManageSwarm
// holder's expel: pending operator decision).
// note: the appointed manager approves through its own clause, on a query
// from this node (managerAnswer, c7_reversal).
func (mod *Module) AuthorizeApproveExpel(_ *astral.Context, a *user.ApproveExpelAction) bool {
	return mod.authorizeUserOrSwarmManager(a.Actor())
}

// authorizeUserOrSwarmManager allows the user and every ManageSwarmAction
// holder other than this node (c9_addnodes).
//
// why not this node, though it holds ManageSwarmAction once claimed: a local
// caller carrying no identity is promoted to it (core/router.go), and on a
// node that holds the user key this clause would let any local process
// approve joins and expel. This node adds nodes through user.adopt (child 4),
// and the appointed manager answers on a query from this node
// (managerAnswer, c7_reversal).
// note: a join or an expulsion is still signed with the user key; a holder
// calling on a node without it gets the error of the signer (a ManageSwarm
// holder's expel: pending operator decision).
func (mod *Module) authorizeUserOrSwarmManager(actor *astral.Identity) bool {
	return mod.authorizeUser(actor) ||
		(!actor.IsEqual(mod.node.Identity()) && mod.Holds(actor, manageSwarmAction))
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
