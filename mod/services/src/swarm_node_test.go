package services_test

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/services"
	servicescli "github.com/astralp2p/astral-go/api/services/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// TestUserSwarmDiscoverySeesMemberPrivateProvider: a and b are two nodes of one user, and b
// hosts two providers of player, one private and one open. The user's reach=swarm discovery on
// a lists both: a asks b for itself, which b admits by the nodes self rule, and a shows the user
// the private one. An app hosted on a runs the same discovery and lists the open provider alone:
// b answers its carry too, and a hides the private provider from the app.
func TestUserSwarmDiscoverySeesMemberPrivateProvider(t *testing.T) {
	s := siblings(t)
	a, b := s.a, s.b
	private, open := advertiseOn(t, b, false), advertiseOn(t, b, true)
	// why: no node discovers on a sibling as itself until the Privileged clause (authorizers
	// phase 3), so a contract the user signs grants a the discovery of player on b.
	indexSigned(t, discoveryContract(s.user, a.Identity(), b.Identity()), b, a, b)

	if got := discoverOn(t, a, s.user); !sameIDs(got, private, open) {
		t.Fatalf("the user's swarm discovery on a lists %v; want b's private %v and open %v", got, private, open)
	}

	app := provisionApp(t, a)
	// why: b answers a carry in the app's name once it holds the app's relay contract, which
	// reaches b through the swarm state.
	nodetest.WaitFor(t, "b holds the app's relay contract", func() bool {
		return holdsHostedAppContract(b, a.Identity(), app)
	})
	if got := discoverOn(t, a, app); !sameIDs(got, open) {
		t.Fatalf("the app's swarm discovery on a lists %v; want b's open %v alone", got, open)
	}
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
		if _, err := holder.Modules().Find("user").(usermod.Module).SwarmAdd(ctx, info.Contract); err != nil {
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
	token, err := n.Modules().Find("apphost").(apphostmod.Module).ProvisionApp(ctx, nil, false)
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

// discoveryContract is a contract from issuer to subject for the discovery of player on node.
func discoveryContract(issuer, subject, node *astral.Identity) *auth.Contract {
	scope := astral.NewBundle()
	rule := &services.DiscoveryRule{Services: []astral.String8{"player"}, Nodes: []*astral.Identity{node}}
	// why panic: Append into an empty bundle fails only on an object that cannot encode.
	if err := scope.Append(&services.DiscoveryScope{Rules: []*services.DiscoveryRule{rule}}); err != nil {
		panic(err)
	}
	return &auth.Contract{
		Issuer:  issuer,
		Subject: subject,
		Permits: []*auth.Permit{{
			Action:      astral.String8(services.ServiceDiscoveryAction{}.ObjectType()),
			Constraints: scope,
		}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}
}

// indexSigned has issuer sign c as its issuer and subject as its subject, and target index it.
func indexSigned(t *testing.T, c *auth.Contract, issuer, subject, target *nodetest.Node) {
	t.Helper()

	ctx := astral.NewContext(nil)
	sc := &auth.SignedContract{Contract: c}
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

// holdsHostedAppContract reports whether n indexed the contract that makes host
// the host of app.
// todo: the relay-for contract, Issuer app and Subject host, until child 10
// makes it the hosted_app contract, Issuer host and Subject app.
func holdsHostedAppContract(n *nodetest.Node, host, app *astral.Identity) bool {
	contracts, err := authOf(n).SignedContracts().
		WithIssuer(app).
		WithSubject(host).
		WithAction(&nodes.RelayForAction{}).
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
