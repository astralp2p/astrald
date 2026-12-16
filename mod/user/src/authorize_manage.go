package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// AuthorizeManageSwarm allows the user identity ManageSwarmAction, and nobody
// else. A node holds the power when the auth walk allows it
// (mod.Auth.Authorize): a contract from the user to the node that carries the
// permit, its Membership or a later contract, reaches this handler, and the
// walk's veto refuses an expelled node.
//
// why not NodeLocal: a contract chain reaches it, so the permit a user→node
// contract carries grants the power to its subject.
// why no code enforces the shape of the permit: the user issues it with
// Delegation 0 and no constraint by convention (user.NewMembership), and
// never passes ManageSwarmAction on as a delegable permit.
// note: "Privileged node" in a comment means a ManageSwarmAction holder, and
// "Trusted node" a ManageUserDataAction holder; the former tiers gave those
// names. The powers are independent: a Privileged node is Trusted only when it
// holds both.
func (mod *Module) AuthorizeManageSwarm(ctx *astral.Context, a *user.ManageSwarmAction) bool {
	return mod.authorizeUser(a.Actor())
}

// AuthorizeManageUserData allows the user identity ManageUserDataAction, and
// nobody else. See AuthorizeManageSwarm.
func (mod *Module) AuthorizeManageUserData(ctx *astral.Context, a *user.ManageUserDataAction) bool {
	return mod.authorizeUser(a.Actor())
}

// AuthorizeManagerIssuesUserData allows a ManageSwarmAction holder to issue
// ManageUserDataAction, so the Membership a manager node issues carries the
// power through the auth walk to its subject. authmod.ChainIssuer registers it.
//
// why ChainIssuer: it answers for the issuer of a contract alone; a clause for
// a manager that also answered for the caller would grant the power to every
// manager as itself.
// why no manage_swarm counterpart: the user issues manage_swarm with Delegation
// 0, so no chain reaches a node's issuance of it.
func (mod *Module) AuthorizeManagerIssuesUserData(ctx *astral.Context, a *user.ManageUserDataAction) bool {
	return mod.Auth.Authorize(ctx, &user.ManageSwarmAction{Action: auth.NewAction(a.Actor())})
}
