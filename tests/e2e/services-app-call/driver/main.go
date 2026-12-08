// Command driver checks that an app discovered on another swarm node can be
// called by its app identity, with no relink, once apphost.register has pushed
// its relay contract to the sibling.
//
//	driver drive  <session.json>   prints facts as JSON
//	driver verify <session.json>   the same round trip with fresh identities
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/apphost"
	"github.com/astralp2p/astral-go/lib/apps"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

type node struct {
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
	Identity string `json:"identity"`
	HostIP   string `json:"host_ip"`
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: driver drive|verify <session.json>")
		os.Exit(2)
	}
	facts, err := run(os.Args[2])
	if os.Args[1] == "drive" {
		out, _ := json.Marshal(map[string]any{"services_app_call": facts})
		fmt.Println(string(out))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

func connect(ep, token string) *astrald.Client { return astrald.New(apphost.NewRouter(ep, token)) }

func run(path string) (map[string]bool, error) {
	facts := map[string]bool{}
	raw, err := os.ReadFile(path)
	if err != nil {
		return facts, err
	}
	var s struct {
		Nodes map[string]node `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return facts, err
	}
	n1, n2 := s.Nodes["node1"], s.Nodes["node2"]
	ctx := astral.NewContext(nil)
	admin1 := connect(n1.Endpoint, n1.Token)

	// the provider app on node2, serving one stand-in player op
	provider, err := apphostcli.New(nil, connect(n2.Endpoint, n2.Token)).Register(ctx, &auth.Permit{Action: "mod.auth.serve_apps_action"})
	if err != nil {
		return facts, err
	}
	stop, err := serveProvider(ctx, n2, string(provider.Token))
	if err != nil {
		return facts, err
	}
	defer stop()

	// the front-end app on node1, which asks for player discovery on any node
	// in its contract
	front, err := apphostcli.New(nil, admin1).RegisterWith(ctx, &apphostapi.RegisterRequest{
		ContractPermits: []*auth.Permit{discoveryPermit("player")},
	})
	if err != nil {
		return facts, err
	}
	frontCli := connect(n1.Endpoint, string(front.Token))

	found, err := discovered(ctx, frontCli, provider.Identity)
	facts["discovered_on_node2"] = found
	if err != nil || !found {
		return facts, fmt.Errorf("swarm discovery did not show the provider: %v", err)
	}

	// note: the provider registered after the link came up, so only the push
	// apphost.register makes carries its relay contract to node1.
	var seen string
	deadline := time.Now().Add(15 * time.Second)
	for {
		seen, err = call(ctx, frontCli, provider.Identity, 10*time.Second)
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Second)
	}
	facts["called_without_relink"] = err == nil
	if err != nil {
		return facts, fmt.Errorf("calling the provider registered after the link: %w", err)
	}
	facts["provider_saw_the_app"] = seen == front.Identity.String()
	if seen != front.Identity.String() {
		return facts, fmt.Errorf("the provider saw caller %v; want the app %v", seen, front.Identity)
	}

	// note: the call routed, so node1 holds the provider's relay contract.
	hosts, err := hostsOf(ctx, admin1, provider.Identity)
	facts["hosts_names_node2"] = err == nil && len(hosts) == 1 && hosts[0].String() == n2.Identity
	if !facts["hosts_names_node2"] {
		return facts, fmt.Errorf("apphost.hosts on node1 named %v (err %v); want node2 %v alone", hosts, err, n2.Identity)
	}
	fmt.Fprintln(os.Stderr, "ok: provider app on node2 called by its identity from an app on node1")
	return facts, nil
}

// hostsOf asks apphost.hosts on the admin's node for the nodes that host app.
func hostsOf(ctx *astral.Context, admin *astrald.Client, app *astral.Identity) ([]*astral.Identity, error) {
	ch, err := admin.QueryChannel(ctx, "apphost.hosts", query.Args{"app": app.String()})
	if err != nil {
		return nil, err
	}
	defer ch.Close()

	var hosts []*astral.Identity
	err = ch.Switch(
		func(id *astral.Identity) error {
			hosts = append(hosts, id)
			return nil
		},
		channel.BreakOnEOS,
		channel.PassErrors,
	)
	return hosts, err
}

// serveProvider runs an app on node2 that advertises player and answers
// player.state with the caller it saw.
func serveProvider(ctx *astral.Context, n2 node, token string) (func(), error) {
	router := apphost.NewRouter(n2.Endpoint, token)
	apphost.SetDefaultRouter(router)
	astrald.SetDefault(astrald.New(router))

	ops := routing.NewOpRouter()
	op, err := routing.NewOp(func(_ *astral.Context, q *routing.IncomingQuery) error {
		ch := q.Accept()
		defer ch.Close()
		return ch.Send(astral.NewString8(q.Caller().String()))
	})
	if err != nil {
		return nil, err
	}
	if err := ops.AddOp("player.state", op); err != nil {
		return nil, err
	}
	p := servicescli.NewProvider(map[string]servicescli.OfferingFunc{
		"player": func(*astral.Context, *astral.Identity) (*services.Update, error) {
			return &services.Update{Available: true}, nil
		},
	})
	// why host_ip: the node dials the handler's registered endpoint for every
	// query, and only an address at the node's host_ip reaches the test host
	// from the node's machine
	at := apps.WithHandlerAddress("tcp:" + net.JoinHostPort(n2.HostIP, "0"))
	sctx, cancel := ctx.WithCancel()
	go apps.Serve(sctx, ops, at, apps.WithServices(p))
	return cancel, nil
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

// discovered waits until a swarm discovery from the front-end shows provider.
func discovered(ctx *astral.Context, front *astrald.Client, provider *astral.Identity) (bool, error) {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		events, err := servicescli.New(nil, front).DiscoverIn(ctx, services.ReachSwarm, []string{"player"}, false)
		if err != nil {
			return false, err
		}
		for ev := range events {
			if ev.Update != nil && ev.Update.ProviderID.IsEqual(provider) {
				return true, nil
			}
		}
		time.Sleep(time.Second)
	}
	return false, nil
}

// call queries provider:player.state as the front-end and returns the caller
// the provider reported.
func call(ctx *astral.Context, front *astrald.Client, provider *astral.Identity, timeout time.Duration) (string, error) {
	cctx, cancel := ctx.IncludeZone(astral.ZoneNetwork).WithTimeout(timeout)
	defer cancel()
	ch, err := front.WithTarget(provider).QueryChannel(cctx, "player.state", nil)
	if err != nil {
		return "", err
	}
	defer ch.Close()
	var seen *astral.String8
	if err := ch.Switch(channel.Expect(&seen), channel.PassErrors, channel.WithContext(cctx), channel.FailOnEOF()); err != nil {
		return "", err
	}
	return seen.String(), nil
}
