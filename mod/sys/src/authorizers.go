package sys

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// AuthorizeConfigureNodeState grants changes to this node's tree, its mounts
// and its alias table to the appointed manager, in every node state.
//
// why the manager: it configures the node it manages; see
// .ai/system/protocols/sys/README.md#manager.
// why after the claim too: a claim keeps the manager, and the manager keeps
// configuring the node.
func (mod *Module) AuthorizeConfigureNodeState(_ *astral.Context, a *auth.ConfigureNodeStateAction) bool {
	return mod.isManager(a.Actor())
}

// AuthorizeVFSManage grants the administration of every VFS of this node to
// the appointed manager, in every node state.
//
// why the manager: it lists every VFS and sets its limits and evaluator for
// the node it manages; see .ai/system/protocols/sys/README.md#manager.
func (mod *Module) AuthorizeVFSManage(_ *astral.Context, a *vfsapi.ManageAction) bool {
	return mod.isManager(a.Actor())
}

// AuthorizeVFSRead grants reading every VFS of this node to the appointed
// manager, in every node state. No write is granted.
//
// note: the vfs module registers its own read handler concurrently, so that
// handler may ask the VFS's evaluator about the manager before this one runs.
func (mod *Module) AuthorizeVFSRead(_ *astral.Context, a *vfsapi.ReadAction) bool {
	return mod.isManager(a.Actor())
}

// AuthorizeRegisterSigner grants the appointed manager a crypto.register_signer
// binding of any key while the node is unclaimed.
//
// why the manager: it claims the node with user.bootstrap, and in key mode a
// binding of the user's key, such as a Coldcard's app, signs the claim; see
// https://wiki.satforge.dev/doc/join-nodes-through-a-carrier-and-the-user-key-claim-carry_join-and-answer_request-waqi5XhEp9
// (join decision 4a).
// why unclaimed only: once the node is claimed, the manager must not take a
// binding of the user's key.
// note: the op checks the action at admission only, so a binding opened before
// the claim serves after it until its channel closes.
func (mod *Module) AuthorizeRegisterSigner(ctx *astral.Context, a *auth.RegisterSignerAction) bool {
	return mod.NodeState(ctx) == user.StateUnclaimed && mod.isManager(a.Actor())
}

// AuthorizeAdminManageApps grants the administration of this node's app and
// agent credentials to the appointed manager, in every node state, for a
// query that originates on this node.
//
// why the manager: it provisions the apps of the node it manages, the user's
// token included (D134, operator decision of 2026-12-11:
// https://wiki.satforge.dev/doc/control-plane-astrald-decide-how-the-apps-page-and-as-user-ops-get-admin_manage_apps-on-the-tip-LmUTfsi5HA).
// It holds the action by appointment, not by contract, so the action stays on
// the notRequestable list of mod/auth.
// why local queries only: a token minted here authenticates as any identity it
// names, so a query from a link or an mcp listener is refused, and so is a
// context that names no origin (authmod.IsLocalQuery).
func (mod *Module) AuthorizeAdminManageApps(ctx *astral.Context, a *auth.AdminManageAppsAction) bool {
	return authmod.IsLocalQuery(ctx) && mod.isManager(a.Actor())
}

// AuthorizeAnswerRequest grants calling user.answer_request to the appointed
// manager, in every node state, for a query that originates on this node.
//
// why the manager: it answers the requests of the node it manages, as the node
// or, on a node that holds the user key, as the user. It holds the action by
// appointment, so the action stays on the notRequestable list of mod/auth.
// why local queries only: an answer is signed with the keys this node holds
// (authmod.IsLocalQuery).
func (mod *Module) AuthorizeAnswerRequest(ctx *astral.Context, a *user.AnswerRequestAction) bool {
	return authmod.IsLocalQuery(ctx) && mod.isManager(a.Actor())
}

// isManager reports whether actor is the non-zero appointed manager.
func (mod *Module) isManager(actor *astral.Identity) bool {
	manager := mod.Manager()
	return !manager.IsZero() && actor.IsEqual(manager)
}
