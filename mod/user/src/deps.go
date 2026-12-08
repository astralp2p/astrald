package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/bip137sig"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/mod/events"
	kcpmod "github.com/astralp2p/astrald/mod/kcp"
	"github.com/astralp2p/astrald/mod/nearby"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/scheduler"
	shellmod "github.com/astralp2p/astrald/mod/shell"
	sysmod "github.com/astralp2p/astrald/mod/sys"
	tcpmod "github.com/astralp2p/astrald/mod/tcp"
	"github.com/astralp2p/astrald/mod/tree"
)

type Deps struct {
	Apphost   apphostmod.Module
	Auth      authmod.Module
	Crypto    crypto.Module
	Dir       dir.Module
	Events    events.Module
	Objects   objectsmod.Module
	Nodes     nodesmod.Module
	Scheduler scheduler.Module
	Shell     shellmod.Module
	Sys       sysmod.Module
	Nearby    nearby.Module
	Tree      tree.Module
}

// keyDeriver is the part of the bip137sig module user.bootstrap reads.
type keyDeriver interface {
	DeriveKey(seed bip137sig.Seed, path string) (cryptoapi.PrivateKey, error)
}

// OptionalDeps holds the bip137sig module. Without it user.bootstrap refuses.
type OptionalDeps struct {
	Bip137sig keyDeriver
}

// listenPorter is the part of the tcp and kcp modules the nearby status composer reads.
type listenPorter interface {
	ListenPort() int
}

// Transports holds the tcp and kcp modules. A node without one sends port 0 for it in
// its nearby status.
type Transports struct {
	TCP listenPorter
	KCP listenPorter
}

func (mod *Module) LoadDependencies(ctx *astral.Context) (err error) {
	err = core.Inject(mod.node, &mod.Deps)
	if err != nil {
		return
	}

	// why optional: core.Inject fails on a missing module, and only
	// user.bootstrap needs bip137sig.
	_ = core.Inject(mod.node, &mod.OptionalDeps)

	// why: one lookup per transport, since core.Inject stops at the first missing module.
	mod.Transports.TCP, _ = core.Load[listenPorter](mod.node, tcpmod.ModuleName)
	mod.Transports.KCP, _ = core.Load[listenPorter](mod.node, kcpmod.ModuleName)

	// bind the config
	err = tree.BindPath(ctx, &mod.config, mod.Tree.Root(), "/mod/user/config", true)
	if err != nil {
		return err
	}

	// why NoLocal: a failed save must fail the setter, not fall back to memory.
	mod.policy.SwarmJoin.NoLocal = true
	mod.policy.SwarmInvite.NoLocal = true
	mod.policy.ContractAccept.NoLocal = true
	mod.config.Owned.NoLocal = true
	if err = tree.BindPath(ctx, &mod.policy, mod.Tree.Root(), policyPath, true); err != nil {
		return err
	}

	mod.Nodes.AddLinkAdmitter(mod)
	mod.Auth.OnContractIndexed(mod.onContractIndexed)
	// why: every path into the auth index, the indexer included, passes the one relay rule.
	mod.Auth.AddAdmitter(func(sc *auth.SignedContract) error {
		return mod.AdmitRelayContract(nil, sc)
	})
	// why: expulsion leaves the node's contracts in force, so the authorizers
	// refuse a banned identity at every level of a walk instead.
	mod.Auth.AddVeto(mod.isBanned)

	mod.addAuthorizers()

	// why: localuser as a name, to match localuser as a filter
	err = mod.Dir.AddResolver(mod)
	if err != nil {
		return
	}

	// add localswarm filter
	mod.Dir.SetFilter("localswarm", func(identity *astral.Identity) bool {
		if identity.IsZero() {
			return false
		}
		for _, swarm := range mod.LocalSwarm() {
			if identity.IsEqual(swarm) {
				return true
			}
		}
		return false
	})

	// add localuser filter
	mod.Dir.SetFilter("localuser", func(identity *astral.Identity) bool {
		if identity.IsZero() {
			return false
		}
		return identity.IsEqual(mod.Identity())
	})

	return
}

// addAuthorizers registers the module's authorization handlers with the auth
// module.
//
// why one function: the tier tests register the same handlers on a real auth
// module, so they test what production registers.
// why no RelayFor handler: no node relays with the user as caller, at any tier
// (matrix, operator 2026-12-01). A node relays for its own identity under the
// nodes module's rule.
// why NodeLocal for the Trusted and Member clauses: a Trusted node's and a
// Member's rights answer for the node itself. Reached from a chain link, they
// would let it hand them to any identity by signing a contract (operator,
// 2026-12-08).
// why the Privileged clauses are not NodeLocal: a Privileged node heads an
// app's contract chain for the rights of its matrix row (operator, 2026-12-08).
// why SeeNodeState, UseBlueprints and the VFS reads and writes have Privileged
// handlers of their own: authorizeUserOrNode is shared by the actions no tier
// holds, Shell, ConfigureNodeState and AdminManageApps among them (matrix,
// operator 2026-12-01).
func (mod *Module) addAuthorizers() {
	mod.Auth.Add(
		authmod.Func[*auth.SeeObjectsAction](mod.AuthorizeSeeObjects),
		authmod.NodeLocal(authmod.Func[*auth.SeeObjectsAction](mod.AuthorizeTrustedSeeObjects)),
		authmod.Func[*auth.StoreObjectsAction](mod.AuthorizeStoreObjects),
		authmod.Func[*auth.AdminObjectsAction](mod.AuthorizeAdminObjects),
		authmod.Func[*auth.ServeObjectsAction](mod.AuthorizeServeObjects),
		authmod.Func[*services.ServiceDiscoveryAction](mod.AuthorizeServiceDiscovery),
		authmod.Func[*user.SeeSwarmAction](mod.AuthorizeSeeSwarm),
		authmod.NodeLocal(authmod.Func[*user.SeeSwarmAction](mod.AuthorizeTrustedSeeSwarm)),
		authmod.NodeLocal(authmod.Func[*user.SeeSwarmAction](mod.AuthorizeMemberSeeSwarm)),
		authmod.Func[*user.AdminSwarmAction](mod.AuthorizeAdminSwarm),
	)
	mod.Auth.Add(mod.networkAuthorizers()...)
	mod.Auth.Add(
		authmod.Func[*auth.AdminManageAppsAction](mod.AuthorizeAdminManageApps),
		authmod.Func[*auth.ConfigureNodeStateAction](mod.AuthorizeConfigureNodeState),
		authmod.Func[*auth.ServeAppsAction](mod.AuthorizeServeApps),
		authmod.Func[*auth.SeeNodeStateAction](mod.AuthorizeSeeNodeState),
		authmod.Func[*auth.SeeNodeStateAction](mod.AuthorizePrivilegedSeeNodeState),
		authmod.Func[*auth.UseBlueprintsAction](mod.AuthorizeUseBlueprints),
		authmod.Func[*auth.UseBlueprintsAction](mod.AuthorizePrivilegedUseBlueprints),
		authmod.Func[*vfsapi.ReadAction](mod.AuthorizePrivilegedVFSRead),
		authmod.Func[*vfsapi.WriteAction](mod.AuthorizePrivilegedVFSWrite),
		authmod.Func[*shell.ShellAction](mod.AuthorizeShell),
	)
}
