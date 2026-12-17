package user

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// trustedSeeObjectsAuthorizer returns AuthorizeTrustedSeeObjects registered
// NodeLocal.
//
// why one constructor: the tests register the same handler on a real auth
// module, so a change here reaches them.
func (mod *Module) trustedSeeObjectsAuthorizer() authmod.TypedHandler {
	return authmod.NodeLocal(authmod.Func[*authapi.SeeObjectsAction](mod.AuthorizeTrustedSeeObjects))
}

// AuthorizeTrustedSeeObjects grants object reads to a Trusted or Privileged
// node of this node's swarm acting as itself.
//
// why: Trusted sees files, and a rule that admitted any member admits Trusted
// and Privileged instead (authorizers ticket, operator 2026-12-08).
// why NodeLocal: a power clause answers for the node acting as itself, never
// for a contract's issuer (operator, 2026-12-08). Asked at every hop, it would
// let a Trusted node hand object reads to any identity by signing a contract.
// note: a Privileged node also reads objects through AuthorizeSeeObjects,
// which a chain reaches.
// note: this covers every object, the user's key and mnemonic stored on a
// software-key node included. The exposure is known (operator, 2026-12-08).
// note: it grants no vfs.ReadAction. Browsing a VFS stays Privileged only
// (operator, 2026-12-08).
func (mod *Module) AuthorizeTrustedSeeObjects(ctx *astral.Context, a *authapi.SeeObjectsAction) bool {
	return mod.Auth.Authorize(ctx, &user.ManageUserDataAction{Action: authapi.NewAction(a.Actor())})
}
