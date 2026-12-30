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
	node   astral.Node
	log    *log.Logger
	assets assets.Assets
	db     *DB
	router routing.OpRouter

	ready chan struct{}

	sibs sig.Map[string, Sibling]

	// swarm is the member set publishSwarm last emitted events for.
	swarm memberSet

	// kinds is the kind table of swarmState and AnswerAs; see newSwarmKinds.
	kinds *swarmKinds
	// swarmState is SwarmState, the set of signed entries the swarm shares.
	swarmState *swarmstate.Store
	// watchSwarmFiles is the Watch of the files of swarmState; see
	// watchSwarmState.
	watchSwarmFiles func(ctx *astral.Context, changed func()) error
	// prepareSwarmFiles readies the files of swarmState before each load; see
	// carryOverSwarmFiles.
	prepareSwarmFiles func(ctx *astral.Context) error
	// reactors runs the reactors attached with AddSwarmReactor over swarmState.
	reactors *swarmReactors

	// mu makes the claim check and the claim one transition; see claim.
	mu sync.Mutex
	// linkerMu makes the sibling linker's check, schedule and register one step; see runSiblingLinker.
	linkerMu sync.Mutex
	// carryMu makes the lookup and the filing of a join request one step; see carryJoin.
	carryMu sync.Mutex
	// expelRequestMu makes the lookup and the filing of an expel request one
	// step; see openExpelRequest.
	expelRequestMu sync.Mutex
	// answerMu makes the lookup, the signing and the adding of an answer one
	// step; see answerRequest.
	// note: a reactor answers outside it, so a reactor's answer that races
	// user.answer_request can still sign twice, and both entries stay valid.
	answerMu sync.Mutex

	// swarmFilesChanged wakes rescanSwarmState; see swarmChanged.
	swarmFilesChanged chan struct{}
	// swarmGate runs one SwarmState sync per peer at a time; see swarmChanged.
	swarmGate syncGate
	// swarmPuller copies the entries of peers into swarmState; see followPeer.
	swarmPuller *swarmsync.Puller
	// linkedPeers maps each peer with a link to its identity; see
	// followLinkedPeers.
	// why kept here: nodes.Module lists no linked peers.
	linkedPeers sig.Map[string, *astral.Identity]

	// now is the clock of the member expiry timer, of the swarm state puller
	// and of the backoff reset of the follow and of the watch.
	now func() time.Time
	// after is the clock of the swarm state follow, load, watch and rescan
	// backoff and of the alias pull backoff.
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
	// expulsionPushes holds the target and subject pairs of the bans this
	// node is pushing, or pushed and got an answer to; see pushExpulsion.
	expulsionPushes sig.Set[string]

	// pulls runs the endpoint and alias pulls of the members the swarm gains;
	// see ReceiveObject.
	pulls pullGroup
}

func (mod *Module) Run(ctx *astral.Context) error {
	mod.ctx = ctx.IncludeZone(astral.ZoneNetwork)
	<-mod.Scheduler.Ready()

	// why before Follow: the first value of Follow adds the active contract to
	// a store that holds the entries on disk, so the add finds a stored copy.
	mod.loadSwarmState()
	activeContractFollow := mod.config.ActiveContract.Follow(ctx)
	mod.onActiveContractChanged(<-activeContractFollow)
	mod.recordSwarm()
	close(mod.ready)
	go mod.runSwarmReactors(mod.ctx)
	go mod.rescanSwarmState(mod.ctx)
	go mod.watchSwarmState(mod.ctx)
	go func() {
		for contract := range activeContractFollow {
			mod.onActiveContractChanged(contract)
		}
	}()

	<-ctx.Done()
	mod.stop()
	return nil
}

// stop ends the module once its context has ended.
//
// why the pulls first, before the swarm lock: a member pull reads LocalSwarm
// and writes the database, so it ends before the module stops.
func (mod *Module) stop() {
	mod.pulls.stop()

	mod.swarm.mu.Lock()
	defer mod.swarm.mu.Unlock()
	mod.stopExpiry()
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
// why linkerMu: PeerSeen events and contract changes run the linker at once,
// and two unserialized runs each start a task for one member.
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
