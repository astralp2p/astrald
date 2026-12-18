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

// The roles an app registers for, each with its own register op.
const (
	Finder    = astral.String8("finder")
	Describer = astral.String8("describer")
	Searcher  = astral.String8("searcher")
)

// Roles are the three roles a provider registers for.
var Roles = []astral.String8{Finder, Describer, Searcher}

// DiscoveryClause is a DiscoverService clause for names on any node.
//
// note: no answer grants it to an app: DiscoverServiceAction roots in no
// ChainRoot role, so a contract carries it to nobody, and the request ends
// "no power". The User and a swarm manager hold it by themselves.
//
// why scoped: an unconstrained discovery clause covers nothing, and
// apphost.request_contract refuses it.
func DiscoveryClause(names ...string) *auth.Clause {
	return DiscoveryClauseOn(nil, names...)
}

// DiscoveryClauseOn is a DiscoverService clause for names on nodes alone; no
// node is every node.
func DiscoveryClauseOn(nodes []*astral.Identity, names ...string) *auth.Clause {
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
	return &auth.Clause{Type: astral.String8(services.DiscoverServiceAction{}.ObjectType()), Constraints: cs}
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
// register apps there. When clauses are named, the app then asks its host for
// them with apphost.request_contract, and registrar, which must hold the
// User's power, answers the request (RequestClauses). The node hosts every app
// it registers, and a hosted app registers as a finder, describer, searcher or
// indexer by its hosted identity role, without a contract.
func Register(ctx *astral.Context, registrar *astrald.Client, n Node, clauses ...*auth.Clause) (*App, error) {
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
	if len(clauses) > 0 {
		if err = RequestClauses(ctx, app.Client, registrar, clauses...); err != nil {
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
	case Finder:
		return cli.RegisterFinder(ctx, lease)
	case Describer:
		return cli.RegisterDescriber(ctx, lease)
	case Searcher:
		return cli.RegisterSearcher(ctx, lease)
	}
	return nil, fmt.Errorf("no register op for role %q", role)
}
