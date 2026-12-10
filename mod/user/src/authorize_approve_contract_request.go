package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// AuthorizeApproveContractRequest allows the user and every Privileged node to
// approve the ContractRequest a.RequestID that the set holds, when the actor
// did not file it, its filer holds an active membership, and the actor holds
// every permit it asks for, each one that a request may ask for
// (authmod.RequestablePermit).
//
// why the actor's own permits: the approving node issues the link to the
// filer, and a link passes on only what its issuer holds (chain ticket, auth
// model review 2026-12-08).
// why the user and Privileged nodes alone: a Member or a Trusted node holds its
// tier rights for itself alone (NodeLocal), so a link it issued would head no
// chain on another node, yet would fulfil the request.
// why not the filer: its link would name it as both issuer and subject.
// why the filer's membership: a link makes its subject hold each permit, and
// a filer whose membership lapsed is no member to hand it to. The host asks
// the same action of the issuer of its host link when it reads it
// (apphost hostLink), so a lapsed host links no app either.
// why the clause answers at every hop: the user and a Privileged node head
// contract chains (authorizers ticket, operator 2026-12-08), so either may
// extend the right with a contract that names the action.
//
// note: each permit's action is asked with no target, so a handler that
// decides by its target refuses it. ServiceDiscovery's handler refuses this
// node and decides by NodeID, so no node approves a ServiceDiscovery permit.
// note: a Privileged node's permits are asked on its own node, where its node
// clause answers too. The deny-list holds every action that only the user and
// the node itself hold, so that clause heads no chain
// (authmod.RequestablePermit).
func (mod *Module) AuthorizeApproveContractRequest(ctx *astral.Context, a *user.ApproveContractRequestAction) bool {
	actor := a.Actor()
	if !mod.authorizeUser(actor) && !mod.AtLeast(actor, user.TierPrivilegedMember) {
		return false
	}
	obj, _ := mod.swarmState.Get(a.RequestID)
	r, ok := obj.(*user.SignedContractRequest)
	if !ok || r.IsNil() || r.FiledBy.IsEqual(actor) || !mod.AtLeast(r.FiledBy, user.TierMember) {
		return false
	}
	return !slices.ContainsFunc(r.Permits, func(p *auth.Permit) bool {
		return !mod.holdsPermit(ctx, actor, p)
	})
}

// holdsPermit reports whether a request may ask for p and auth allows the
// action of p to actor.
func (mod *Module) holdsPermit(ctx *astral.Context, actor *astral.Identity, p *auth.Permit) bool {
	if authmod.RequestablePermit(p) != nil {
		return false
	}
	action, ok := astral.New(string(p.Action)).(auth.ActionObject)
	if !ok {
		return false
	}
	action.SetActor(actor)
	return mod.Auth.Authorize(ctx, action)
}
