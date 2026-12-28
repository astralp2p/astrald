package sys

import (
	"sync"
	"sync/atomic"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	"github.com/astralp2p/astrald/mod/services"
	"github.com/astralp2p/astrald/mod/sys"
	"github.com/astralp2p/astrald/mod/tree"
	"github.com/astralp2p/astrald/mod/user"
)

type Deps struct {
	Apphost apphostmod.Module
	Tree    tree.Module
}

type OptionalDeps struct {
	User user.Module
}

// ServicesDeps holds the services module, which is optional too.
//
// why its own struct: core.Inject stops at the first module it does not find, so
// a node without user would lose services as well.
type ServicesDeps struct {
	Services services.Module
}

// appProvisioner mints an App identity: a key pair, a signed app contract
// and an access token.
type appProvisioner interface {
	ProvisionApp(ctx *astral.Context, clauses []*authapi.Clause) (*apphostapi.AccessToken, error)
}

type Module struct {
	Deps
	OptionalDeps
	ServicesDeps

	node   astral.Node
	log    *log.Logger
	router routing.OpRouter

	// apps provisions the manager's App identity; Deps.Apphost in a node.
	apps appProvisioner

	// appointment persists the manager sys.register_manager appointed.
	appointment appointmentConfig

	// mu makes the fresh check and the appointment one transition; see
	// OpRegisterManager.
	mu sync.Mutex

	// platform holds the facts the host platform reports.
	platform *sys.Platform
	// detectPower reads the power state of the device.
	detectPower func() power

	// offered is what Evaluate answers; Prepare sets it before it registers.
	offered atomic.Pointer[facts]

	// note: Prepare sets these three, then Run alone uses them.
	registration services.Registration
	detected     facts
	levelAt      time.Time // the last offered change of the battery level
}

var _ sys.Module = &Module{}

func (mod *Module) Run(ctx *astral.Context) error {
	mod.follow(ctx)
	return nil
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

func (mod *Module) String() string {
	return sys.ModuleName
}
