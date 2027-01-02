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
		authmod.Func[*user.SwarmManagerRole](mod.isUser),
		authmod.Func[*user.SwarmTrustedMemberRole](mod.isUser),
		authmod.ByRole[*user.SwarmManagerRole, *user.SwarmTrustedMemberRole](),
		authmod.Func[*user.SwarmMemberRole](mod.isUser),
		authmod.Func[*user.SwarmMemberRole](mod.isNode),
		authmod.ByRole[*user.SwarmTrustedMemberRole, *user.SwarmMemberRole](),

		authmod.Func[*user.ClaimNodeAction](mod.isNode),
		authmod.Func[*user.AdoptNodeAction](mod.isUser),
		authmod.ByRole[*user.SwarmManagerRole, *user.AdoptNodeAction](mod.managerMayAdopt),
		authmod.Func[*user.ExpelNodeAction](mod.isUser),
		authmod.Func[*user.IntroduceNodeAction](mod.isUser),
		authmod.Func[*user.FileExpelRequestAction](mod.isUser),
		authmod.Func[*user.FileExpelRequestAction](mod.isNode),
		authmod.Func[*user.AnswerRequestAction](mod.isLocalUser),
		authmod.Func[*user.AnswerRequestAction](mod.isLocalNode),
		authmod.ByRole[*user.SwarmManagerRole, *user.ApproveContractRequestAction](mod.mayApprove),
		authmod.Func[*user.ApproveContractRequestAction](mod.mayApproveAppActions),
		authmod.ByRole[*user.SwarmMemberRole, *user.SeeSwarmAction](),
		authmod.Func[*user.ManageMnemonicAction](mod.isLocalUser),

		authmod.Func[*objects.ReadObjectAction](mod.isUser),
		authmod.ByRole[*user.SwarmTrustedMemberRole, *objects.ReadObjectAction](),
		authmod.Func[*objects.SearchObjectAction](mod.isUser),
		authmod.ByRole[*user.SwarmTrustedMemberRole, *objects.SearchObjectAction](),
		authmod.Func[*objects.ListRepositoriesAction](mod.isUser),
		authmod.Func[*objects.StoreObjectAction](mod.isUser),
		authmod.Func[*objects.DeleteObjectAction](mod.isUser),
		authmod.Func[*objects.ManageRepositoryAction](mod.isUser),
		authmod.Func[*objects.ReadBlueprintAction](mod.isUser),
		authmod.Func[*objects.RegisterBlueprintAction](mod.isUser),
		authmod.Func[*objects.RegisterDescriberAction](mod.isUser),
		authmod.Func[*objects.RegisterFinderAction](mod.isUser),
		authmod.Func[*objects.RegisterSearcherAction](mod.isUser),
		authmod.Func[*indexing.RegisterIndexerAction](mod.isUser),
		authmod.Func[*indexing.ManageIndexingAction](mod.isUser),
		authmod.Func[*fs.AttachPathAction](mod.isUser),
		authmod.Func[*vfs.ManageAction](mod.isUser),
		authmod.Func[*vfs.ReadAction](mod.isUser),
		authmod.ByRole[*user.SwarmTrustedMemberRole, *vfs.ReadAction](),
		// why Delegable: only the user roots a write of another identity's VFS, and no role stands for the user alone.
		authmod.Delegable[*vfs.WriteAction](mod.isUser),
		authmod.Func[*tree.ReadAction](mod.isUser),
		authmod.Func[*tree.WriteAction](mod.isUser),
		authmod.Func[*dir.ListAliasesAction](mod.isUser),
		authmod.Func[*dir.ApplyFiltersAction](mod.isUser),
		authmod.Func[*dir.SetAliasAction](mod.isUser),
		authmod.Func[*log.ListenAction](mod.isUser),
		authmod.Func[*nodes.SeeLinksAction](mod.isUser),
		authmod.Func[*nodes.ManageLinksAction](mod.isUser),
		authmod.Func[*nodes.ManageEndpointsAction](mod.isUser),
		authmod.Func[*nodes.SeeSessionsAction](mod.isUser),
		authmod.Func[*nodes.ManageSessionsAction](mod.isUser),
		authmod.Func[*nat.PunchAction](mod.isUser),
		authmod.Func[*nat.SeeHolesAction](mod.isUser),
		authmod.Func[*nat.ConfigureNatAction](mod.isUser),
		authmod.Func[*kcp.SeeEndpointPortsAction](mod.isUser),
		authmod.Func[*tcp.ManageListenerAction](mod.isUser),
		authmod.Func[*ip.SeeAddressesAction](mod.isUser),
		authmod.Func[*nearby.SeeNearbyAction](mod.isUser),
		authmod.Func[*nearby.BroadcastAction](mod.isUser),
		authmod.Func[*apphost.RegisterHandlerAction](mod.isUser),
		authmod.Func[*apphost.ManageHandlerAction](mod.isUser),
		authmod.Func[*apphost.CancelQueryAction](mod.isUser),
		authmod.Func[*apphost.ManageTokenAction](mod.isUser),
		authmod.Func[*apphost.HoldObjectAction](mod.isUser),
		authmod.Func[*services.AdvertiseServiceAction](mod.isUser),
		authmod.Func[*services.DiscoverServiceAction](mod.isUser),
		authmod.Func[*shell.OpenShellAction](mod.isUser),
		authmod.Func[*authapi.RegisterSignerAction](mod.isUser),
		authmod.Func[*authapi.ManageAuthorizerAction](mod.isUser),
		authmod.Func[*authapi.AskAuthorizationAction](mod.isUser),
	}
}

// note: the user is nil on an unclaimed node, and a zero identity equals nil.
func (mod *Module) isUser(_ *astral.Context, a authapi.Authorizable) bool {
	return !a.Actor().IsZero() && a.Actor().IsEqual(mod.Identity())
}

func (mod *Module) isNode(_ *astral.Context, a authapi.Authorizable) bool {
	return a.Actor().IsEqual(mod.node.Identity())
}

func (mod *Module) isLocalUser(ctx *astral.Context, a authapi.Authorizable) bool {
	return authmod.IsLocalQuery(ctx) && mod.isUser(ctx, a)
}

func (mod *Module) isLocalNode(ctx *astral.Context, a authapi.Authorizable) bool {
	return authmod.IsLocalQuery(ctx) && mod.isNode(ctx, a)
}

// why: only the user makes a manager.
func (mod *Module) managerMayAdopt(_ *astral.Context, a *user.AdoptNodeAction) bool {
	return !slices.Contains(a.Powers, astral.String8(user.SwarmManagerRole{}.ObjectType()))
}

// mayApproveAppActions passes a swarm trusted member, the filer too, for a request for actions that apps own alone.
//
// why the filer: its approval lends it nothing, since the external authority of the action answers for it.
// why no ByRole row: the role is a chain root, so a contract could then lend the approval.
func (mod *Module) mayApproveAppActions(ctx *astral.Context, a *user.ApproveContractRequestAction) bool {
	obj, _ := mod.swarmState.Get(a.RequestID)
	r, ok := obj.(*user.SignedContractRequest)
	return ok && !r.IsNil() && mod.IsSwarmMember(r.FiledBy) && authmod.AreAppActions(r.Permits) &&
		mod.Auth.Authorize(ctx, &user.SwarmTrustedMemberRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(a.Actor())}})
}

// mayApprove passes an actor that did not file the request and roots each of its clauses, but for the actions that apps
// own, which the actor does not lend. A request for those alone is for mayApproveAppActions.
func (mod *Module) mayApprove(ctx *astral.Context, a *user.ApproveContractRequestAction) bool {
	obj, _ := mod.swarmState.Get(a.RequestID)
	r, ok := obj.(*user.SignedContractRequest)
	if !ok || r.IsNil() || r.FiledBy.IsEqual(a.Actor()) || !mod.IsSwarmMember(r.FiledBy) {
		return false
	}
	_, lent := authmod.SplitAppActions(r.Permits)
	if len(lent) == 0 || authmod.ValidateRequested(r.Permits) != nil {
		return false
	}
	for _, p := range lent {
		action, ok := astral.New(string(p.Type)).(authapi.Authorizable)
		if !ok {
			return false
		}
		action.SetActor(a.Actor())
		if !mod.Auth.AuthorizeIssuer(ctx, action) {
			return false
		}
	}
	return true
}
