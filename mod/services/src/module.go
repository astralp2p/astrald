package services

import (
	"sync"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/services"
	"github.com/astralp2p/astrald/mod/services/src/coordinator"
)

const ModuleName = "services"

// writeTimeout bounds one write to a discovery consumer.
// note: provisional value; the design sets it:
// https://wiki.satforge.dev/doc/services-api-implementation-plan-zah9USQT2q
const writeTimeout = 10 * time.Second

// manageSwarmAction is the wire name of the ManageSwarmAction management
// permit, which mod/user Holds reads.
var manageSwarmAction = user.ManageSwarmAction{}.ObjectType()

type Module struct {
	Deps

	node   astral.Node
	log    *log.Logger
	router routing.OpRouter
	coord  *coordinator.Coordinator
	links  linkWaiters

	// authority holds the open follows and bindings that authority changes
	// re-check.
	authority authorityWatch

	// membersMu makes reading the member set and handing it to the
	// coordinator one step, so a stale read never replaces a newer set.
	membersMu sync.Mutex
	// seedOnce runs the first refreshMembers (seedMembers).
	seedOnce sync.Once

	visibility visibilityConfig
}

var _ services.Module = &Module{}

// Run seeds the swarm member set (seedMembers), starts re-checking open
// follows and bindings on authority changes, then applies every change of the
// private list until ctx ends. Member changes arrive through ReceiveObject.
func (mod *Module) Run(ctx *astral.Context) error {
	if err := mod.seedMembers(ctx); err != nil {
		return nil
	}
	mod.watchAuthority()
	go mod.runRechecks(ctx)
	for list := range mod.visibility.Private.Follow(ctx) {
		mod.coord.SetPrivate(list)
	}
	return nil
}

// seedMembers hands the member set to the coordinator the first time it is
// called, once the user module is ready, and returns nil, or the error of ctx
// when ctx ends first. After the seed only the member events change the set
// (ReceiveObject).
//
// why Run and a swarm discovery both call it: a swarm discovery admitted
// before Run seeds the coordinator still carries.
// why after ready: the user module reports no member before it is ready, and
// a set seeded empty would stay so until the next member event.
func (mod *Module) seedMembers(ctx *astral.Context) error {
	select {
	case <-mod.User.Ready():
	case <-ctx.Done():
		return ctx.Err()
	}
	mod.seedOnce.Do(func() { mod.refreshMembers() })
	return nil
}

// refreshMembers reads the current swarm member set, hands it to the
// coordinator and returns it.
func (mod *Module) refreshMembers() []*astral.Identity {
	mod.membersMu.Lock()
	defer mod.membersMu.Unlock()
	members := mod.swarmMembers()
	mod.coord.SetMembers(members)
	return members
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

func (mod *Module) String() string {
	return ModuleName
}
