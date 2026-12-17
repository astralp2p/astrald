package user

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// registerSignerAuthorizer returns AuthorizeRegisterSignerAsIssuer registered
// ChainIssuer.
//
// why one constructor: the tests register the same handler on a real auth
// module, so a change here reaches them.
func (mod *Module) registerSignerAuthorizer() authmod.TypedHandler {
	return authmod.ChainIssuer(authmod.Func[*authapi.RegisterSignerAction](mod.AuthorizeRegisterSignerAsIssuer))
}

// AuthorizeRegisterSignerAsIssuer allows this node, as the issuer of a
// contract, the claim of any key. registerSignerAuthorizer registers it
// ChainIssuer, so it admits the subject of a contract this node signed and
// never this node as the caller.
//
// why: a signer app claims its keys through a contract this node signed for
// it: the app link of an apphost.request_contract
// (mod/apphost/src/react_chain.go), or the node→app contract ProvisionApp
// signs for the manager. The user or a Privileged node approves such a
// request because this clause answers for the node that issues each link of
// it (holdsPermit).
// why any key: the action refuses a permit that carries a constraint, so no
// permit names a key (auth.RegisterSignerAction.ApplyConstraints).
// note: this is the only rule of the action. No identity claims a key as
// itself, and crypto.register_signer refuses this node as the caller before it
// asks.
func (mod *Module) AuthorizeRegisterSignerAsIssuer(ctx *astral.Context, a *authapi.RegisterSignerAction) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}
