package services_test

import (
	"reflect"
	"slices"
	"testing"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	servicesmod "github.com/astralp2p/astrald/mod/services"
	"github.com/astralp2p/astrald/mod/user"
)

// TestUserSwarmDiscoverySeesMemberPrivateProvider: a and b are two nodes of one user, and b
// hosts two providers of player, one private and one open. The user's reach=swarm discovery on
// a lists both: a asks b for itself, which b admits (hostsApp), and a shows the user
// the private one. An app hosted on a runs the same discovery and lists the open provider alone:
// b answers its carry too, and a hides the private provider from the app.
func TestUserSwarmDiscoverySeesMemberPrivateProvider(t *testing.T) {
	s := siblings(t)
	a, b := s.a, s.b
	private, open := advertiseOn(t, b, false), advertiseOn(t, b, true)
	if got := discoverOn(t, a, s.user); !sameIDs(got, private, open) {
		t.Fatalf("the user's swarm discovery on a lists %v; want b's private %v and open %v", got, private, open)
	}

	app := provisionApp(t, a)
	// why: b answers a carry in the app's name once it holds a's hosting contract to the
	// app, which reaches b through the swarm state.
	nodetest.WaitFor(t, "b holds the app's hosting contract", func() bool {
		return holdsHostedApp(b, a.Identity(), app)
	})
	if got := discoverOn(t, a, app); !sameIDs(got, open) {
		t.Fatalf("the app's swarm discovery on a lists %v; want b's open %v alone", got, open)
	}
}

// TestSwarmDiscoveryKeepsAnOfferingWithAnUnknownInfoType: b offers three services, and the Info
// of radio holds an object of a type a has no blueprint for. a's reach=swarm discovery lists all
// three. A binary consumer gets the unknown object as raw bytes, and a JSON consumer gets radio
// without it.
func TestSwarmDiscoveryKeepsAnOfferingWithAnUnknownInfoType(t *testing.T) {
	s := siblings(t)
	unknown := astral.NewUnparsedObject("example.status", []byte{1, 2, 3})
	radio := []astral.Object{&services.OperationsList{Operations: []astral.String8{"radio.play"}}, unknown}
	names := []string{"player", "radio", "sensor"}
	native, err := s.b.Modules().Find("services").(servicesmod.Module).RegisterNative(names, infoEvaluator{"radio": radio})
	if err != nil {
		t.Fatalf("register on b: %v", err)
	}
	t.Cleanup(native.Close)

	for _, format := range []string{channel.Binary, channel.JSON} {
		offered := discoverInfo(t, s.a, s.user, names, format)
		if len(offered) != len(names) {
			t.Fatalf("%s: a lists %v; want %v", format, offered, names)
		}
		info := offered["radio"]
		if len(info) == 0 || info[0].ObjectType() != radio[0].ObjectType() {
			t.Fatalf("%s: radio's Info is %v; want the operations list first", format, info)
		}
		if format == channel.JSON {
			if len(info) != 1 {
				t.Fatalf("json: radio's Info is %v; want the operations list alone", info)
			}
			continue
		}
		if len(info) != 2 || !reflect.DeepEqual(info[1], astral.Object(unknown)) {
			t.Fatalf("binary: radio's Info is %v; want the unknown object as raw bytes", info)
		}
	}
}

// infoEvaluator offers every service to every caller, with the Info listed under its name.
type infoEvaluator map[string][]astral.Object

func (e infoEvaluator) Evaluate(_ *astral.Identity, service string) *services.Update {
	info := astral.NewBundle()
	if err := info.Append(e[service]...); err != nil {
		return nil
	}
	return &services.Update{Available: true, Info: info}
}

// discoverInfo runs a one-shot reach=swarm discovery of names on n as caller, answered in
// format, and returns the Info objects of each service it lists.
func discoverInfo(t *testing.T, n *nodetest.Node, caller *astral.Identity, names []string, format string) map[string][]astral.Object {
	t.Helper()

	ctx, cancel := netContext()
	defer cancel()
	offered := map[string][]astral.Object{}
	client := core.NewClientAs(n.Node, caller).WithTarget(n.Identity())
	if format == channel.Binary {
		events, err := servicescli.New(n.Identity(), client).DiscoverIn(ctx, services.ReachSwarm, names, false)
		if err != nil {
			t.Fatalf("discover: %v", err)
		}
		for ev := range events {
			if ev.Err != nil {
				t.Fatalf("binary discovery: %v", ev.Err)
			}
			if ev.Update != nil {
				offered[string(ev.Update.Name)] = infoOf(ev.Update)
			}
		}
		return offered
	}

	args := query.Args{"services": services.JoinNames(names), "reach": string(services.ReachSwarm), "out": format}
	ch, err := client.QueryChannel(ctx, services.MethodDiscover, args, channel.WithInputFormat(format))
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	defer ch.Close()
	for {
		obj, err := ch.Receive()
		if err != nil {
			t.Fatalf("%s discovery: %v", format, err)
		}
		switch o := obj.(type) {
		case *services.Update:
			offered[string(o.Name)] = infoOf(o)
		case *astral.EOS:
			return offered
		default:
			t.Fatalf("%s discovery received %s", format, obj.ObjectType())
		}
	}
}

// infoOf returns the Info objects of u. JSON carries an empty Info as null.
func infoOf(u *services.Update) []astral.Object {
	if u.Info == nil {
		return nil
	}
	return u.Info.Objects()
}

// swarmPair is two nodes of one user that count each other as swarm members.
type swarmPair struct {
	a, b *nodetest.Node
	user *astral.Identity
}

// siblings runs two nodes claimed from the same words, links b to a and waits until each counts
// the other as a swarm member.
func siblings(t *testing.T) swarmPair {
	t.Helper()

	config := nodetest.Config{"user": "", "apphost": ""}
	a, b := nodetest.Run(t, config), nodetest.Run(t, config)
	claim := a.Bootstrap("")
	b.Bootstrap(string(claim.Mnemonic))

	ctx, cancel := netContext()
	defer cancel()
	// why: nodes claimed apart learn each other's membership only through SwarmState, and a
	// peer admits a node by the membership it holds, so each is given the other's active
	// contract before the link. Both are claimed from the same words, so the user key anchors
	// the entry each adds.
	for _, pair := range [][2]*nodetest.Node{{a, b}, {b, a}} {
		holder, held := pair[0], pair[1]
		info, err := held.User(held.Identity()).Info(ctx)
		if err != nil {
			t.Fatalf("user.info of %v: %v", held.Identity(), err)
		}
		if _, err := holder.Modules().Find("user").(user.Module).SwarmAdd(ctx, info.Contract); err != nil {
			t.Fatalf("%v adds the active contract of %v: %v", holder.Identity(), held.Identity(), err)
		}
	}
	a.AddEndpoint(b)
	b.AddEndpoint(a)
	nodetest.WaitFor(t, "a and b count each other as swarm members", func() bool {
		return a.InSwarm(b.Identity()) && b.InSwarm(a.Identity())
	})
	return swarmPair{a: a, b: b, user: claim.Identity}
}

// netContext returns a context that reaches other nodes, bounded by nodetest.Timeout.
func netContext() (*astral.Context, func()) {
	return astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
}

func authOf(n *nodetest.Node) authmod.Module {
	return n.Modules().Find("auth").(authmod.Module)
}

// provisionApp registers a new app on n and returns its identity.
func provisionApp(t *testing.T, n *nodetest.Node) *astral.Identity {
	t.Helper()

	ctx, cancel := netContext()
	defer cancel()
	token, err := n.Modules().Find("apphost").(apphostmod.Module).ProvisionApp(ctx, nil)
	if err != nil {
		t.Fatalf("provision an app on %v: %v", n.Identity(), err)
	}
	return token.Identity
}

// advertiseOn provisions an app on n that provides player, open or private, until the test
// ends, and returns the app's identity.
func advertiseOn(t *testing.T, n *nodetest.Node, open bool) *astral.Identity {
	t.Helper()

	app := provisionApp(t, n)
	ctx, cancel := astral.NewContext(nil).WithCancel()
	t.Cleanup(cancel)
	client := servicescli.New(n.Identity(), core.NewClientAs(n.Node, app))
	available := func(*astral.Context, *astral.Identity, string) (*services.Update, error) {
		return &services.Update{Available: true}, nil
	}
	if _, err := client.AdvertiseOpen(ctx, []string{"player"}, open, available); err != nil {
		t.Fatalf("advertise player on %v: %v", n.Identity(), err)
	}
	return app
}

// indexSigned has issuer sign c as its issuer and subject as its subject, and target index it.
func indexSigned(t *testing.T, c *authapi.Contract, issuer, subject, target *nodetest.Node) {
	t.Helper()

	ctx := astral.NewContext(nil)
	sc := &authapi.SignedContract{Contract: c}
	if _, err := authOf(issuer).SignIssuer(ctx, sc); err != nil {
		t.Fatalf("%v signs as the issuer: %v", issuer.Identity(), err)
	}
	if _, err := authOf(subject).SignSubject(ctx, sc); err != nil {
		t.Fatalf("%v signs as the subject: %v", subject.Identity(), err)
	}
	if err := authOf(target).IndexContract(ctx, sc); err != nil {
		t.Fatalf("%v indexes the contract: %v", target.Identity(), err)
	}
}

// holdsHostedApp reports whether n indexed the contract that gives app HostedIdentityRole from host.
func holdsHostedApp(n *nodetest.Node, host, app *astral.Identity) bool {
	contracts, err := authOf(n).SignedContracts().
		WithIssuer(host).
		WithSubject(app).
		WithAction(&apphostapi.HostedIdentityRole{}).
		Find(astral.NewContext(nil))
	return err == nil && len(contracts) > 0
}

// discoverOn runs a one-shot reach=swarm discovery of player on n as caller and returns the
// providers it lists. An incomplete outcome fails the test.
func discoverOn(t *testing.T, n *nodetest.Node, caller *astral.Identity) []*astral.Identity {
	t.Helper()

	ctx, cancel := netContext()
	defer cancel()
	client := servicescli.New(n.Identity(), core.NewClientAs(n.Node, caller))
	events, err := client.DiscoverIn(ctx, services.ReachSwarm, []string{"player"}, false)
	if err != nil {
		t.Fatalf("discover on %v as %v: %v", n.Identity(), caller, err)
	}
	var providers []*astral.Identity
	for ev := range events {
		switch {
		case ev.Update != nil:
			providers = append(providers, ev.Update.ProviderID)
		case ev.Initial != nil && !ev.Initial.Complete:
			t.Fatalf("discover on %v as %v: incomplete %v", n.Identity(), caller, ev.Initial.Incomplete)
		case ev.Err != nil:
			t.Fatalf("discover on %v as %v: %v", n.Identity(), caller, ev.Err)
		}
	}
	return providers
}

// sameIDs reports whether got holds exactly the identities of want, in any order.
func sameIDs(got []*astral.Identity, want ...*astral.Identity) bool {
	if len(got) != len(want) {
		return false
	}
	for _, id := range want {
		if !slices.ContainsFunc(got, id.IsEqual) {
			return false
		}
	}
	return true
}
