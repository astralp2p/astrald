package provider

import (
	"fmt"

	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/objects"
	objectscli "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
)

// ServeObjects is the action every object-provider registration answers to.
const ServeObjects = "mod.auth.serve_objects_action"

// The three roles a provider registers for.
var Roles = []astral.String8{auth.RoleFinder, auth.RoleDescriber, auth.RoleSearcher}

// ServeObjectsPermit is a ServeObjects permit limited to roles; no roles is
// the unconstrained permit, which covers every role.
func ServeObjectsPermit(roles ...astral.String8) (*auth.Permit, error) {
	p := &auth.Permit{Action: ServeObjects}
	if len(roles) == 0 {
		return p, nil
	}
	cs := astral.NewBundle()
	for _, r := range roles {
		if err := cs.Append(astral.NewString8(string(r))); err != nil {
			return nil, err
		}
	}
	p.Constraints = cs
	return p, nil
}

// DiscoveryPermit is a ServiceDiscovery permit for names on any node.
//
// why scoped: an unconstrained discovery permit covers nothing, and
// apphost.request_contract refuses it.
func DiscoveryPermit(names ...string) *auth.Permit {
	return DiscoveryPermitOn(nil, names...)
}

// DiscoveryPermitOn is a ServiceDiscovery permit for names on nodes alone; no
// node is every node.
func DiscoveryPermitOn(nodes []*astral.Identity, names ...string) *auth.Permit {
	rule := &services.DiscoveryRule{Nodes: nodes}
	for _, name := range names {
		rule.Services = append(rule.Services, astral.String8(name))
	}
	cs := astral.NewBundle()
	// why panic: Append into an empty bundle fails only on an object that
	// cannot encode, and a DiscoveryScope always encodes.
	if err := cs.Append(&services.DiscoveryScope{Rules: []*services.DiscoveryRule{rule}}); err != nil {
		panic(err)
	}
	return &auth.Permit{Action: astral.String8(services.ServiceDiscoveryAction{}.ObjectType()), Constraints: cs}
}

// StoreObjectsPermit is an unconstrained StoreObjects permit.
func StoreObjectsPermit() *auth.Permit {
	return &auth.Permit{Action: astral.String8(auth.StoreObjectsAction{}.ObjectType())}
}

// App is a registered app identity with a client of its own on the node at
// Endpoint. The node dials the app's handler at HostIP.
type App struct {
	ID       *astral.Identity
	Token    string
	Endpoint string
	HostIP   string
	Client   *astrald.Client
}

// Register mints a fresh app on node n through registrar, a client that may
// register apps there. When permits are named, the app then asks its host for
// them with apphost.request_contract, and registrar, which must hold the
// User's power, answers the request (RequestPermits). The node hosts every app
// it registers, with ServeApps and UseBlueprints, without a permit.
func Register(ctx *astral.Context, registrar *astrald.Client, n Node, permits ...*auth.Permit) (*App, error) {
	tok, err := apphostcli.New(nil, registrar).Register(ctx)
	if err != nil {
		return nil, fmt.Errorf("apphost.register: %w", err)
	}
	app := &App{
		ID:       tok.Identity,
		Token:    string(tok.Token),
		Endpoint: n.Endpoint,
		HostIP:   n.HostIP,
		Client:   Connect(n.Endpoint, string(tok.Token)),
	}
	if len(permits) > 0 {
		if err = RequestPermits(ctx, app.Client, registrar, permits...); err != nil {
			return nil, err
		}
	}
	return app, nil
}

// RegisterAs calls objects.register_finder, register_describer or
// register_searcher, by role, with the app's own token on its node.
func (a *App) RegisterAs(ctx *astral.Context, role astral.String8, lease astral.Duration) (*objects.RegistrationLease, error) {
	return RegisterRole(ctx, objectscli.New(nil, a.Client), role, lease)
}

// RegisterRole calls the register op of role through cli.
func RegisterRole(ctx *astral.Context, cli *objectscli.Client, role astral.String8, lease astral.Duration) (*objects.RegistrationLease, error) {
	switch role {
	case auth.RoleFinder:
		return cli.RegisterFinder(ctx, lease)
	case auth.RoleDescriber:
		return cli.RegisterDescriber(ctx, lease)
	case auth.RoleSearcher:
		return cli.RegisterSearcher(ctx, lease)
	}
	return nil, fmt.Errorf("no register op for role %q", role)
}
