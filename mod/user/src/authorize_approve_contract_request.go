package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// AuthorizeApproveContractRequest allows the user and every ManageSwarmAction
// holder to approve the ContractRequest a.RequestID that the set holds, when the actor
// did not file it, its filer holds an active membership, and every permit it
// asks for is one that a request may ask for (authmod.RequestablePermit) and
// that the actor or this node may issue (holdsPermit).
//
// why issue: the approving node issues the link to the filer, and a link
// passes on only what its issuer may issue (chain ticket, auth model review
// 2026-12-08).
// why the user and ManageSwarmAction holders alone: approving a request is a
// power of the former Privileged row, which ManageSwarmAction carries
// (operator, 2026-12-14). A Member holds its membership rights for itself
// alone (NodeLocal), so a link it issued would head no chain on another node,
// yet would fulfil the request.
// why not the filer: its link would name it as both issuer and subject. The
// user's approval on the filer's node links the app directly when that node
// holds ManageSwarmAction (approveOwnRequest), and this refusal keeps the
// filer's reactor from it.
// why the filer's membership: a link makes its subject hold each permit, and
// a filer whose membership lapsed is no member to hand it to. The host asks
// the same action of the issuer of its host link when it reads it
// (apphost hostLink), so a lapsed host links no app either.
// why the clause answers at every hop: the user and a ManageSwarmAction
// holder head contract chains (authorizers ticket, operator 2026-12-08), so
// either may extend the right with a contract that names the action.
//
// note: this node's own clauses answer too, on the approving node and on the
// host. The deny-list holds every action that only the user and the node
// itself hold, so those clauses pass on only what a node grants as an issuer
// (authmod.RequestablePermit).
func (mod *Module) AuthorizeApproveContractRequest(ctx *astral.Context, a *user.ApproveContractRequestAction) bool {
	actor := a.Actor()
	if !mod.authorizeUser(actor) && !mod.Holds(actor, manageSwarmAction) {
		return false
	}
	obj, _ := mod.swarmState.Get(a.RequestID)
	r, ok := obj.(*user.SignedContractRequest)
	if !ok || r.IsNil() || r.FiledBy.IsEqual(actor) || !mod.IsSwarmMember(r.FiledBy) {
		return false
	}
	return !slices.ContainsFunc(r.Permits, func(p *auth.Permit) bool {
		return !mod.holdsPermit(ctx, actor, p)
	})
}

// holdsPermit reports whether a request may ask for p and actor or this node
// may issue the action of p (authmod.Module.AuthorizeIssuer).
//
// why as an issuer: the walk asks the issuer of a link one hop above its
// subject, where a ChainIssuer clause answers and a NodeLocal membership
// clause does not.
// why this node too: on the approving node, this node issues the link. On the
// host, which asks this action when it reads its host link (apphost
// hostLink), a right the host grants as the issuer of the app link,
// ServeObjects or RegisterSigner, needs no approver that holds it: the user
// or a ManageSwarmAction holder consents to it.
//
// note: the action carries no constraint value and no target: no role,
// service, node or key. The clauses that admit the user, a ManageSwarmAction
// holder or this node as an issuer ignore them. The user's indexer clause of
// ServeObjects refuses the empty role, and this node's issuer clause answers
// for that action.
func (mod *Module) holdsPermit(ctx *astral.Context, actor *astral.Identity, p *auth.Permit) bool {
	if authmod.RequestablePermit(p) != nil {
		return false
	}
	action, ok := astral.New(string(p.Action)).(auth.ActionObject)
	if !ok {
		return false
	}
	action.SetActor(actor)
	if mod.Auth.AuthorizeIssuer(ctx, action) {
		return true
	}
	action.SetActor(mod.node.Identity())
	return mod.Auth.AuthorizeIssuer(ctx, action)
}
