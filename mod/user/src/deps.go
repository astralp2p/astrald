package user

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/bip137sig"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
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
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/vfs"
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
	// why required: SwarmState lives in the node's own VFS, which the vfs
	// module creates; a module list without vfs stops the node at load.
	VFS vfs.Module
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
	mod.Transports.TCP, _ = core.Load[listenPorter](mod.node, tcpmod.ModuleName)
	mod.Transports.KCP, _ = core.Load[listenPorter](mod.node, kcpmod.ModuleName)

	// bind the config
	err = tree.BindPath(ctx, &mod.config, mod.Tree.Root(), "/mod/user/config", true)
	if err != nil {
		return err
	}

	// why NoLocal: a failed save of the ownership history must fail, not fall back to memory.
	mod.config.Owned.NoLocal = true
	// why NoLocal: a claim whose swarm user is not saved must fail; after a
	// restart Identity would read the issuer of a holder-issued Membership as
	// the user.
	mod.config.User.NoLocal = true

	mod.Nodes.AddLinkAdmitter(mod)
	mod.Auth.AddAdmitter(mod.admitToIndex)
	// why: expulsion leaves the node's contracts in force, so the authorizers
	// refuse a banned identity at every level of a walk instead.
	mod.Auth.AddVeto(mod.isBanned)

	mod.Auth.Add(authmod.Func[*auth.SeeObjectsAction](mod.AuthorizeSeeObjects))
	mod.Auth.Add(objectsAuthorizer[*auth.StoreObjectsAction](mod))
	mod.Auth.Add(objectsAuthorizer[*auth.AdminObjectsAction](mod))
	mod.Auth.Add(mod.serveObjectsAuthorizers()...)
	mod.Auth.Add(mod.registerSignerAuthorizer())
	mod.Auth.Add(mod.serviceDiscoveryAuthorizers()...)
	mod.Auth.Add(mod.seeSwarmAuthorizers()...)
	mod.Auth.Add(authmod.Func[*user.AdminSwarmAction](mod.AuthorizeAdminSwarm))
	mod.Auth.Add(mod.adoptNodeAuthorizer())
	mod.Auth.Add(mod.networkAuthorizers()...)
	mod.Auth.Add(authmod.Func[*auth.AdminManageAppsAction](mod.AuthorizeAdminManageApps))
	mod.Auth.Add(authmod.Func[*auth.ConfigureNodeStateAction](mod.AuthorizeConfigureNodeState))
	mod.Auth.Add(authmod.Func[*auth.ServeAppsAction](mod.AuthorizeServeApps))
	mod.Auth.Add(authmod.Func[*auth.SeeNodeStateAction](mod.AuthorizeSeeNodeState))
	mod.Auth.Add(authmod.Func[*auth.UseBlueprintsAction](mod.AuthorizeUseBlueprints))
	mod.Auth.Add(authmod.Func[*vfsapi.ReadAction](mod.AuthorizeVFSRead))
	mod.Auth.Add(authmod.NodeLocal(authmod.Func[*vfsapi.ReadAction](mod.AuthorizeMemberSwarmStateRead)))
	mod.Auth.Add(authmod.Func[*vfsapi.WriteAction](mod.AuthorizeVFSWrite))
	mod.Auth.Add(authmod.Func[*shell.ShellAction](mod.AuthorizeShell))
	mod.Auth.Add(mod.answerAuthorizers()...)
	mod.Auth.Add(mod.managerAnswerAuthorizers()...)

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
