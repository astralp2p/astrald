package user

import (
	"slices"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/api/fs"
	"github.com/astralp2p/astral-go/api/indexing"
	"github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/api/kcp"
	"github.com/astralp2p/astral-go/api/log"
	"github.com/astralp2p/astral-go/api/mcp"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/api/nat"
	"github.com/astralp2p/astral-go/api/nearby"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

func (mod *Module) Authorizers() []authmod.TypedHandler {
	return []authmod.TypedHandler{
		actorIs[*user.SwarmManagerRole](mod.isUser),
		actorIs[*user.SwarmTrustedMemberRole](mod.isUser),
		authmod.ByRole[*user.SwarmManagerRole, *user.SwarmTrustedMemberRole](),
		actorIs[*user.SwarmMemberRole](mod.isUser),
		actorIs[*user.SwarmMemberRole](mod.isNode),
		authmod.ByRole[*user.SwarmTrustedMemberRole, *user.SwarmMemberRole](),

		actorIs[*user.ClaimNodeAction](mod.isNode),
		actorIs[*user.AdoptNodeAction](mod.isUser),
		authmod.ByRole[*user.SwarmManagerRole, *user.AdoptNodeAction](mod.managerMayAdopt),
		actorIs[*user.ExpelNodeAction](mod.isUser),
		actorIs[*user.IntroduceNodeAction](mod.isUser),
		actorIs[*user.FileExpelRequestAction](mod.isUser),
		actorIs[*user.FileExpelRequestAction](mod.isNode),
		authmod.NodeLocal(actorIs[*user.AnswerRequestAction](mod.isLocalUser)),
		authmod.NodeLocal(actorIs[*user.AnswerRequestAction](mod.isLocalNode)),
		authmod.ByRole[*user.SwarmManagerRole, *user.ApproveContractRequestAction](mod.mayApprove),
		// todo: one ByRole[SwarmMemberRole] row once contract validation refuses a see_swarm clause.
		authmod.NodeLocal(actorIs[*user.SeeSwarmAction](mod.holdsMemberRole)),
		authmod.ByRole[*user.SwarmManagerRole, *user.SeeSwarmAction](),
		actorIs[*user.SeeSwarmAction](mod.isNode),
		actorIs[*user.ManageMnemonicAction](mod.isLocalUser),

		actorIs[*objects.ReadObjectAction](mod.isUser),
		authmod.ByRole[*user.SwarmTrustedMemberRole, *objects.ReadObjectAction](),
		actorIs[*objects.SearchObjectAction](mod.isUser),
		authmod.ByRole[*user.SwarmTrustedMemberRole, *objects.SearchObjectAction](),
		actorIs[*objects.ListRepositoriesAction](mod.isUser),
		actorIs[*objects.StoreObjectAction](mod.isUser),
		actorIs[*objects.DeleteObjectAction](mod.isUser),
		actorIs[*objects.ManageRepositoryAction](mod.isUser),
		actorIs[*objects.ReadBlueprintAction](mod.isUser),
		actorIs[*objects.RegisterBlueprintAction](mod.isUser),
		actorIs[*objects.RegisterDescriberAction](mod.isUser),
		actorIs[*objects.RegisterFinderAction](mod.isUser),
		actorIs[*objects.RegisterSearcherAction](mod.isUser),
		actorIs[*indexing.RegisterIndexerAction](mod.isUser),
		actorIs[*indexing.ManageIndexingAction](mod.isUser),
		actorIs[*fs.AttachPathAction](mod.isUser),
		actorIs[*vfs.ManageAction](mod.isUser),
		actorIs[*vfs.ReadAction](mod.isUser),
		authmod.ByRole[*user.SwarmTrustedMemberRole, *vfs.ReadAction](),
		actorIs[*vfs.WriteAction](mod.isUser),
		actorIs[*tree.ReadAction](mod.isUser),
		actorIs[*tree.WriteAction](mod.isUser),
		actorIs[*dir.ListAliasesAction](mod.isUser),
		actorIs[*dir.ApplyFiltersAction](mod.isUser),
		actorIs[*dir.SetAliasAction](mod.isUser),
		actorIs[*log.ListenAction](mod.isUser),
		actorIs[*mcp.SeeAgentAction](mod.isUser),
		actorIs[*mcp.ManageAgentAction](mod.isUser),
		actorIs[*nodes.SeeLinksAction](mod.isUser),
		actorIs[*nodes.ManageLinksAction](mod.isUser),
		actorIs[*nodes.ManageEndpointsAction](mod.isUser),
		actorIs[*nodes.SeeSessionsAction](mod.isUser),
		actorIs[*nodes.ManageSessionsAction](mod.isUser),
		actorIs[*nat.PunchAction](mod.isUser),
		actorIs[*nat.SeeHolesAction](mod.isUser),
		actorIs[*nat.ConfigureNatAction](mod.isUser),
		actorIs[*kcp.SeeEndpointPortsAction](mod.isUser),
		actorIs[*tcp.ManageListenerAction](mod.isUser),
		actorIs[*ip.SeeAddressesAction](mod.isUser),
		actorIs[*nearby.SeeNearbyAction](mod.isUser),
		actorIs[*nearby.BroadcastAction](mod.isUser),
		actorIs[*messaging.SeeMailboxAction](mod.isUser),
		actorIs[*messaging.ManageMailboxAction](mod.isUser),
		actorIs[*apphost.RegisterHandlerAction](mod.isUser),
		actorIs[*apphost.ManageHandlerAction](mod.isUser),
		actorIs[*apphost.CancelQueryAction](mod.isUser),
		actorIs[*apphost.ManageTokenAction](mod.isUser),
		actorIs[*apphost.HoldObjectAction](mod.isUser),
		actorIs[*services.AdvertiseServiceAction](mod.isUser),
		actorIs[*services.DiscoverServiceAction](mod.isUser),
		actorIs[*shell.OpenShellAction](mod.isUser),
		actorIs[*authapi.RegisterSignerAction](mod.isUser),
		actorIs[*authapi.ManageAuthorizerAction](mod.isUser),
	}
}

// why: a Func takes its exact action type, so a predicate on the actor needs this adapter to serve many types.
func actorIs[T authapi.Authorizable](is func(*astral.Context, *astral.Identity) bool) authmod.TypedHandler {
	return authmod.Func[T](func(ctx *astral.Context, a T) bool { return is(ctx, a.Actor()) })
}

// note: the user is nil on an unclaimed node, and a zero identity equals nil.
func (mod *Module) isUser(_ *astral.Context, id *astral.Identity) bool {
	return !id.IsZero() && id.IsEqual(mod.Identity())
}

func (mod *Module) isNode(_ *astral.Context, id *astral.Identity) bool {
	return id.IsEqual(mod.node.Identity())
}

func (mod *Module) isLocalUser(ctx *astral.Context, id *astral.Identity) bool {
	return authmod.IsLocalQuery(ctx) && mod.isUser(ctx, id)
}

func (mod *Module) isLocalNode(ctx *astral.Context, id *astral.Identity) bool {
	return authmod.IsLocalQuery(ctx) && mod.isNode(ctx, id)
}

// why: only the user makes a manager.
func (mod *Module) managerMayAdopt(_ *astral.Context, a *user.AdoptNodeAction) bool {
	return !slices.Contains(a.Powers, astral.String8(user.SwarmManagerRole{}.ObjectType()))
}

func (mod *Module) mayApprove(ctx *astral.Context, a *user.ApproveContractRequestAction) bool {
	obj, _ := mod.swarmState.Get(a.RequestID)
	r, ok := obj.(*user.SignedContractRequest)
	if !ok || r.IsNil() || r.FiledBy.IsEqual(a.Actor()) || !mod.IsSwarmMember(r.FiledBy) {
		return false
	}
	for _, p := range r.Permits {
		action, ok := astral.New(string(p.Type)).(authapi.Authorizable)
		if !ok || authmod.RequestablePermit(p) != nil {
			return false
		}
		action.SetActor(a.Actor())
		if mod.Auth.AuthorizeIssuer(ctx, action) {
			continue
		}
		action.SetActor(mod.node.Identity())
		if !mod.Auth.AuthorizeIssuer(ctx, action) {
			return false
		}
	}
	return true
}
