package user

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
	"github.com/astralp2p/astrald/mod/user/src/swarmsync"
)

var _ user.Module = &Module{}

type Module struct {
	Deps
	OptionalDeps
	Transports
	ctx    *astral.Context
	config Config
	file   FileConfig
	node   astral.Node
	log    *log.Logger
	assets assets.Assets
	db     *DB
	router routing.OpRouter

	ready chan struct{}

	sibs sig.Map[string, Sibling]

	// swarm is the member set publishSwarm last emitted events for.
	swarm memberSet

	// swarmState is SwarmState, the set of signed entries the swarm shares.
	swarmState *swarmstate.Store
	// reactors runs the reactors attached with AddSwarmReactor over swarmState.
	reactors *swarmReactors

	// policy persists the admission delegates; an unset value selects the
	// policies.* config value, whose code default is reject_all.
	// GetSwarmJoinPolicy, GetSwarmInvitePolicy and GetContractAcceptPolicy read
	// it on every decision.
	policy policyConfig

	// mu makes the claim check and the claim one transition; see claim.
	mu sync.Mutex
	// linkerMu makes the sibling linker's check, schedule and register one step; see runSiblingLinker.
	linkerMu sync.Mutex
	// carryMu makes the lookup and the filing of a join request one step; see carryJoin.
	carryMu sync.Mutex
	// expelRequestMu makes the lookup and the filing of an expel request one
	// step; see openExpelRequest.
	expelRequestMu sync.Mutex

	// syncGate runs one sync per sibling at a time after a partial link close.
	syncGate syncGate
	// swarmGate runs one SwarmState sync per node at a time; see swarmChanged.
	swarmGate syncGate
	// swarmPuller copies the entries of peers into swarmState; see followPeer.
	swarmPuller *swarmsync.Puller
	// linkedPeers maps each peer with a link to its identity; see
	// followLinkedPeers.
	// why kept here: nodes.Module lists no linked peers.
	linkedPeers sig.Map[string, *astral.Identity]

	// dials limits the nearby contact attempts per node; see onPeerSeen.
	dials *dialMap
	// readPeerContract reads a nearby peer's contract; see contactPeer.
	readPeerContract peerContractReader
	// now is the clock of the nearby contact policy and of the member expiry timer.
	now func() time.Time
	// after is the clock of the periodic sibling sync, the swarm state follow
	// backoff and the swarm state rescan poll.
	after func(time.Duration) <-chan time.Time

	// joinTarget is the node a running user.join is joining; nil while no join
	// runs. See recognizeJoinTarget.
	joinTarget atomic.Pointer[astral.Identity]

	// bans holds the bans in SwarmState; nil until Run loads SwarmState, which
	// isExpelled reads as a ban. See refreshBans.
	bans atomic.Pointer[banSet]
	// bansMu orders the rebuilds of bans; see refreshBans.
	bansMu sync.Mutex
	// banAnswers holds the banned subjects that answered their own ban pushed
	// from this node; see AdmitLink.
	banAnswers sig.Set[string]
	// expulsionPushes holds the subjects this node pushed their own ban to;
	// see pushOwnExpulsion.
	expulsionPushes sig.Set[string]
}

func (mod *Module) Run(ctx *astral.Context) error {
	mod.ctx = ctx.IncludeZone(astral.ZoneNetwork)
	// why: SwarmState lives in the node's own VFS, and no other path creates it.
	if err := mod.VFS.CreateVFS(mod.node.Identity()); err != nil {
		mod.log.Error("create the vfs of the node: %v", err)
	}
	<-mod.Scheduler.Ready()

	// why before Follow: the first value of Follow adds the active contract to
	// a store that holds the entries on disk, so the add finds a stored copy.
	mod.loadSwarmState()
	activeContractFollow := mod.config.ActiveContract.Follow(ctx)
	mod.onActiveContractChanged(<-activeContractFollow)
	mod.recordSwarm()
	close(mod.ready)
	go mod.runReconcile(mod.ctx)
	go mod.runPeriodicSiblingSync(mod.ctx)
	go mod.runSwarmReactors(mod.ctx)
	// why: the poll only catches files written outside Add; a peer's entries
	// arrive over its follow stream.
	go swarmsync.Poll(mod.ctx, mod.after, func() []*astral.Identity {
		return []*astral.Identity{mod.node.Identity()}
	}, mod.swarmChanged)
	go func() {
		for contract := range activeContractFollow {
			mod.onActiveContractChanged(contract)
		}
	}()

	<-ctx.Done()

	mod.swarm.mu.Lock()
	defer mod.swarm.mu.Unlock()
	mod.stopExpiry()

	return nil
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

// Ready returns a channel that is closed once Run has applied the initial active contract and is fully initialized.
func (mod *Module) Ready() <-chan struct{} {
	return mod.ready
}

func (mod *Module) String() string {
	return user.ModuleName
}

// runSiblingLinker starts a link task for every swarm member that has none and
// stops the link task of every sibling that is no longer a swarm member.
//
// why linkerMu: PeerSeen events, pushed contracts and contract changes run the
// linker at once, and two unserialized runs each start a task for one member.
// why the early return: a failed contract query reads as an empty swarm, and
// pruning on it would stop every sibling's link task.
func (mod *Module) runSiblingLinker() {
	mod.linkerMu.Lock()
	defer mod.linkerMu.Unlock()

	swarm, err := mod.localSwarm()
	if err != nil {
		return
	}
	mod.pruneSiblings(swarm)

	for _, node := range swarm {
		if node.IsEqual(mod.node.Identity()) {
			continue
		}

		_, ok := mod.sibs.Get(node.String())
		if ok {
			continue
		}

		maintainLinkAction := mod.Nodes.NewMaintainLinkTask(node)
		scheduledAction, err := mod.Scheduler.Schedule(maintainLinkAction)
		if err != nil {
			mod.log.Error("error scheduling maintain link action: %v for node %v", err, node)
			continue
		}

		mod.addSibling(node, scheduledAction.Cancel, maintainLinkAction.Wake)
	}
}
