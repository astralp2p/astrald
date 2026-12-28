package sys

import (
	"context"
	"sync"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	"github.com/astralp2p/astrald/mod/services"
	"github.com/astralp2p/astrald/mod/sys"
	"github.com/astralp2p/astrald/mod/sys/src/device"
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

	// device offers the device facts; nil in a node without the services module.
	device *device.Provider
}

var _ sys.Module = &Module{}

// Prepare offers the device facts as the service sys.
func (mod *Module) Prepare(context.Context) (err error) {
	if mod.Services == nil {
		mod.log.Logv(1, "no services module; the device facts are not advertised")
		return nil
	}
	mod.device, err = device.Register(mod.Services)
	return err
}

// Run keeps the offered device facts up to date.
func (mod *Module) Run(ctx *astral.Context) error {
	if mod.device != nil {
		mod.device.Run(ctx)
	}
	return nil
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

func (mod *Module) String() string {
	return sys.ModuleName
}
