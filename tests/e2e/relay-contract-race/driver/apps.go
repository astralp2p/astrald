package main

import (
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/apps"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

var serveApps = &auth.Permit{Action: astral.String8(auth.ServeAppsAction{}.ObjectType())}

// app is a registered app identity with a client of its own.
type app struct {
	id     *astral.Identity
	client *astrald.Client
	n      node
}

// register mints a fresh app identity on n through the node's admin token,
// asking for permits in its contract.
//
// note: skip_sibling_push holds on every node of this world, so no push
// carries the app's relay contract to the other nodes; sync does.
func register(ctx *astral.Context, n node, permits ...*auth.Permit) (*app, error) {
	return registerWith(ctx, n, &apphostapi.RegisterRequest{GrantPermits: permits})
}

// registerWith mints a fresh app identity on n through the node's admin token,
// with the whole registration req.
func registerWith(ctx *astral.Context, n node, req *apphostapi.RegisterRequest) (*app, error) {
	tok, err := apphostcli.New(nil, admin(n)).RegisterWith(ctx, req)
	if err != nil {
		return nil, err
	}
	return &app{id: tok.Identity, client: connect(n.Endpoint, string(tok.Token)), n: n}, nil
}

// discoveryPermit is a ServiceDiscoveryAction permit scoped to names.
func discoveryPermit(names ...string) *auth.Permit {
	rule := &services.DiscoveryRule{}
	for _, name := range names {
		rule.Services = append(rule.Services, astral.String8(name))
	}
	scope := astral.NewBundle()
	// why panic: Append into an empty bundle fails only on an object that
	// cannot encode, and a DiscoveryScope always encodes.
	if err := scope.Append(&services.DiscoveryScope{Rules: []*services.DiscoveryRule{rule}}); err != nil {
		panic(err)
	}
	return &auth.Permit{Action: astral.String8(services.ServiceDiscoveryAction{}.ObjectType()), Constraints: scope}
}

// echoApp is a running provider app: it advertises one service and serves
// the echo op, which answers msg back and records who asked.
type echoApp struct {
	*app
	stop func()

	mu      sync.Mutex
	callers []string
}

// startEcho serves a as an echo provider of service, through apps.ServeWith
// with a's own client, and returns once the node holds the handler and the
// advertisement.
func startEcho(ctx *astral.Context, a *app, service string) (*echoApp, error) {
	e := &echoApp{app: a}
	ops, err := e.ops()
	if err != nil {
		return nil, err
	}

	p := servicescli.NewProvider(map[string]servicescli.OfferingFunc{
		service: func(*astral.Context, *astral.Identity) (*services.Update, error) {
			return &services.Update{Available: true}, nil
		},
	})
	advertised := make(chan struct{})
	var once sync.Once
	advertise := func(hctx *astral.Context) error {
		if err := p.Serve(hctx, servicescli.New(nil, a.client)); err != nil {
			return err
		}
		once.Do(func() { close(advertised) })
		return nil
	}

	sctx, cancel := ctx.WithCancel()
	reg := apps.NewAppRegistrar(sctx, apps.WithClient(apphostcli.New(nil, a.client)))
	// why host_ip: the node dials the handler's registered endpoint for every
	// query, and only an address at the node's host_ip reaches the test host
	// from the node's machine
	at := apps.WithHandlerAddress("tcp:" + net.JoinHostPort(a.n.HostIP, "0"))
	served := make(chan error, 1)
	go func() { served <- apps.ServeWith(sctx, ops, reg, at, apps.WithRegistrationHook(advertise)) }()
	e.stop = sync.OnceFunc(func() {
		cancel()
		_ = p.Close()
		<-served
	})

	select {
	case <-advertised:
		return e, nil
	case err := <-served:
		cancel()
		return nil, fmt.Errorf("serving %v: %v", a.id, err)
	case <-time.After(converge):
		e.stop()
		return nil, fmt.Errorf("serving %v: not advertised within %v", a.id, converge)
	}
}

// ops returns the app's API: the echo op alone.
func (e *echoApp) ops() (*routing.OpRouter, error) {
	ops := routing.NewOpRouter()
	op, err := routing.NewOp(e.echo)
	if err != nil {
		return nil, err
	}
	if err := ops.AddOp("echo", op); err != nil {
		return nil, err
	}
	return ops, nil
}

type echoArgs struct {
	Msg string
}

func (e *echoApp) echo(_ *astral.Context, q *routing.IncomingQuery, args echoArgs) error {
	e.mu.Lock()
	e.callers = append(e.callers, q.Caller().String())
	e.mu.Unlock()
	ch := q.Accept()
	defer ch.Close()
	return ch.Send(astral.NewString8(args.Msg))
}

// served lists the callers of every echo call this app answered.
func (e *echoApp) served() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.callers...)
}

// echo queries provider:echo once as caller with msg and returns the answer.
func echo(ctx *astral.Context, caller *app, provider *astral.Identity, msg string) (string, error) {
	cctx, cancel := ctx.IncludeZone(astral.ZoneNetwork).WithTimeout(15 * time.Second)
	defer cancel()
	ch, err := caller.client.WithTarget(provider).QueryChannel(cctx, "echo", query.Args{"msg": msg})
	if err != nil {
		return "", err
	}
	defer ch.Close()
	var answer *astral.String8
	if err := ch.Switch(channel.Expect(&answer), channel.PassErrors, channel.WithContext(cctx), channel.FailOnEOF()); err != nil {
		return "", err
	}
	return answer.String(), nil
}

// waitHost polls apphost.hosts on c's node until it names host for app, at
// most converge, and reports whether it did.
func waitHost(ctx *astral.Context, c *astrald.Client, app *astral.Identity, host string) bool {
	deadline := time.Now().Add(converge)
	for {
		hosts, err := hostsOf(ctx, c, app.String())
		if err == nil && slices.Contains(hosts, host) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// hostsOf asks apphost.hosts on c's node for the nodes that host app.
func hostsOf(ctx *astral.Context, c *astrald.Client, app string) ([]string, error) {
	out, errp := apphostcli.New(nil, c).Hosts(ctx, app)
	var hosts []string
	for h := range out {
		hosts = append(hosts, h.String())
	}
	return hosts, *errp
}
