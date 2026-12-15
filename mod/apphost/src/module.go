package apphost

import (
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	"net"
	"sync"

	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/debug"
	"github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/dir"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/mod/sys"
	"github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/vfs"
)

var _ apphostmod.Module = &Module{}

// manageSwarmAction is the wire name of the ManageSwarmAction management
// permit, which mod/user Holds reads.
var manageSwarmAction = userapi.ManageSwarmAction{}.ObjectType()

type Deps struct {
	Auth    auth.Module
	Crypto  crypto.Module
	Dir     dir.Module
	Objects objects.Module
	Sys     sys.Module
	VFS     vfs.Module
}

type OptionalDeps struct {
	User user.Module
}

type Module struct {
	Deps
	OptionalDeps
	ctx    *astral.Context
	config Config
	node   astral.Node
	log    *log.Logger
	db     *DB
	router routing.OpRouter

	listeners             []net.Listener
	conns                 <-chan net.Conn
	ipcHandlers           sig.Set[*IPCHandler]
	serviceHandlers       sig.Set[*ServiceHandler]
	bindSessions          bindRegistry
	sessionEnds           endSpacer
	enRoute               sig.Map[astral.Nonce, *queryEnRoute]
	pendingInboundQueries sig.Map[astral.Nonce, *pendingInboundQuery]

	// mu serializes the steps of a registration that read or write the
	// requests this node filed: apphost.register finding or filing its
	// request, and the MintApp reactor minting an app.
	mu sync.Mutex

	// deliveries calls apps back with the outcomes of their app requests; nil
	// without the user module.
	deliveries *deliveries
}

func (mod *Module) Run(ctx *astral.Context) error {
	mod.ctx = ctx.IncludeZone(astral.ZoneNetwork)

	var wg sync.WaitGroup
	var workerCount = mod.config.Workers

	mod.conns = mod.listen(ctx)
	if mod.deliveries != nil {
		go mod.deliveries.run(mod.ctx)
	}
	mod.log.Log("gate: tokenless ops %v, fresh ops %v, unclaimed ops %v, claimed ops %v",
		mod.config.Gate.Tokenless, mod.config.Gate.States.Fresh,
		mod.config.Gate.States.Unclaimed, mod.config.Gate.States.Claimed)

	// spawn workers
	mod.log.Logv(2, "spawning %v workers", workerCount)
	wg.Add(workerCount)
	for i := 0; i < workerCount; i++ {
		go func(i int) {
			defer debug.SaveLog(debug.SigInt)

			defer wg.Done()
			if err := mod.worker(ctx); err != nil {
				mod.log.Error("[worker:%v] error: %v", i, err)
			}
		}(i)
	}

	// start the object server
	objectServer := NewHTTPServer(mod)
	objectServer.Run(ctx)

	wg.Wait()

	return nil
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

// EnRouteQueryExtras returns a copy of the Extra map of a guest query that is
// still en route (launched but not yet accepted or rejected). Once the query
// resolves the entry is gone and the result is nil.
func (mod *Module) EnRouteQueryExtras(nonce astral.Nonce) map[string]any {
	er, ok := mod.enRoute.Get(nonce)
	if !ok {
		return nil
	}
	return er.query.Extra.Clone()
}

func (mod *Module) String() string {
	return apphostmod.ModuleName
}

func (mod *Module) RoutingPriority() int {
	return astral.RoutingPriorityHigh
}
