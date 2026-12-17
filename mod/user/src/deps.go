package user

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/bip137sig"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	shellapi "github.com/astralp2p/astral-go/api/shell"
	userapi "github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/mod/events"
	"github.com/astralp2p/astrald/mod/kcp"
	"github.com/astralp2p/astrald/mod/nearby"
	"github.com/astralp2p/astrald/mod/nodes"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/scheduler"
	shellmod "github.com/astralp2p/astrald/mod/shell"
	"github.com/astralp2p/astrald/mod/sys"
	"github.com/astralp2p/astrald/mod/tcp"
	"github.com/astralp2p/astrald/mod/tree"
	usermod "github.com/astralp2p/astrald/mod/user"
	vfsmod "github.com/astralp2p/astrald/mod/vfs"
)

type Deps struct {
	Apphost   apphost.Module
	Auth      authmod.Module
	Crypto    cryptomod.Module
	Dir       dir.Module
	Events    events.Module
	Objects   objects.Module
	Nodes     nodes.Module
	Scheduler scheduler.Module
	Shell     shellmod.Module
	Sys       sys.Module
	Nearby    nearby.Module
	Tree      tree.Module
	// why required: SwarmState lives in the node's own VFS, which the vfs
	// module creates; a module list without vfs stops the node at load.
	VFS vfsmod.Module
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
	// why before the store: every module is loaded before this stage, so the
	// table is complete before any entry is admitted.
	mod.kinds = mod.newSwarmKinds(loadedModules(mod.node))
	mod.swarmState = mod.newSwarmState(swarmFiles{node: mod.node, repos: mod.Objects, kinds: mod.kinds.swarm.Names()})
	mod.swarmPuller = mod.newSwarmPuller(mod.swarmState)
	signer := &subjectSigner{node: mod.node.Identity(), sign: mod.signAsNode}
	mod.AddSwarmReactor("subject_signer", usermod.ReactOn(signer.react))
	mod.AddSwarmReactor("assembler", assembler{})
	mod.AddSwarmReactor("answer_contract", usermod.ReactOn(mod.answerContract))

	// why optional: core.Inject fails on a missing module, and only
	// user.bootstrap needs bip137sig.
	_ = core.Inject(mod.node, &mod.OptionalDeps)

	// why: one lookup per transport, since core.Inject stops at the first missing module.
	mod.Transports.TCP, _ = core.Load[listenPorter](mod.node, tcp.ModuleName)
	mod.Transports.KCP, _ = core.Load[listenPorter](mod.node, kcp.ModuleName)

	// bind the config
	err = tree.BindPath(ctx, &mod.config, mod.Tree.Root(), "/mod/user/config", true)
	if err != nil {
		return err
	}

	// why NoLocal: a failed save of the ownership history must fail, not fall back to memory.
	mod.config.Owned.NoLocal = true

	mod.Nodes.AddLinkAdmitter(mod)
	mod.Auth.OnContractIndexed(mod.onContractIndexed)
	mod.Auth.AddAdmitter(mod.admitToIndex)
	// why: expulsion leaves the node's contracts in force, so the authorizers
	// refuse a banned identity at every level of a walk instead.
	mod.Auth.AddVeto(mod.isBanned)

	mod.Auth.Add(authmod.Func[*authapi.SeeObjectsAction](mod.AuthorizeSeeObjects))
	mod.Auth.Add(mod.trustedSeeObjectsAuthorizer())
	mod.Auth.Add(objectsAuthorizer[*authapi.StoreObjectsAction](mod))
	mod.Auth.Add(objectsAuthorizer[*authapi.AdminObjectsAction](mod))
	mod.Auth.Add(mod.serveObjectsAuthorizers()...)
	mod.Auth.Add(mod.registerSignerAuthorizer())
	mod.Auth.Add(mod.serviceDiscoveryAuthorizers()...)
	mod.Auth.Add(mod.seeSwarmAuthorizers()...)
	mod.Auth.Add(authmod.Func[*userapi.AdminSwarmAction](mod.AuthorizeAdminSwarm))
	mod.Auth.Add(authmod.Func[*userapi.ManageSwarmAction](mod.AuthorizeManageSwarm))
	mod.Auth.Add(authmod.Func[*userapi.ManageUserDataAction](mod.AuthorizeManageUserData))
	mod.Auth.Add(authmod.ChainIssuer(authmod.Func[*userapi.ManageUserDataAction](mod.AuthorizeManagerIssuesUserData)))
	mod.Auth.Add(mod.networkAuthorizers()...)
	mod.Auth.Add(authmod.Func[*authapi.AdminManageAppsAction](mod.AuthorizeAdminManageApps))
	mod.Auth.Add(authmod.Func[*authapi.ConfigureNodeStateAction](mod.AuthorizeConfigureNodeState))
	mod.Auth.Add(authmod.Func[*authapi.ServeAppsAction](mod.AuthorizeServeApps))
	mod.Auth.Add(authmod.Func[*authapi.SeeNodeStateAction](mod.AuthorizeSeeNodeState))
	mod.Auth.Add(authmod.Func[*authapi.UseBlueprintsAction](mod.AuthorizeUseBlueprints))
	mod.Auth.Add(authmod.Func[*vfsapi.ReadAction](mod.AuthorizeVFSRead))
	mod.Auth.Add(authmod.Func[*vfsapi.WriteAction](mod.AuthorizeVFSWrite))
	mod.Auth.Add(authmod.Func[*shellapi.ShellAction](mod.AuthorizeShell))
	mod.Auth.Add(mod.answerAuthorizers()...)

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
