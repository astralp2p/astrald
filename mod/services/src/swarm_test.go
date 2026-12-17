package services

import (
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/services"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	alog "github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/services/src/coordinator"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// Two in-process nodes: node A's queries to node B reach B's discover op as
// link-origin queries from A, the way a link delivers them.

type swarmNode struct {
	id   *astral.Identity
	peer *Module
	op   any // replaces the peer's OpDiscover when set
	down atomic.Bool

	mu  sync.Mutex
	ops []string // the op of every query routed, in order
}

func (n *swarmNode) Identity() *astral.Identity { return n.id }

// routedOps returns the op of every query the node routed so far.
func (n *swarmNode) routedOps() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.ops)
}

func (n *swarmNode) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	name, _ := query.Parse(q.QueryString.String())
	n.mu.Lock()
	n.ops = append(n.ops, name)
	n.mu.Unlock()

	if n.down.Load() || n.peer == nil || !q.Target.IsEqual(n.peer.node.Identity()) {
		return query.RouteNotFound()
	}
	var fn any = n.peer.OpDiscover
	if n.op != nil {
		fn = n.op
	}
	op, err := routing.NewOp(fn)
	if err != nil {
		return nil, err
	}
	q.Extra.Set("origin", astral.OriginNetwork)
	return op.RouteQuery(ctx, q, w)
}

// The management permits a test gives a node.
var (
	manageSwarmAction    = userapi.ManageSwarmAction{}.ObjectType()
	manageUserDataAction = userapi.ManageUserDataAction{}.ObjectType()
)

type swarmUser struct {
	usermod.Module
	mu    sync.Mutex
	swarm []*astral.Identity
	user  *astral.Identity // nil: the node has no user
}

// powerAuth is the part of an auth fake that answers the management actions:
// the walk allows a node the ones the test gave it, and nobody else.
type powerAuth struct {
	powerMu sync.Mutex
	powers  map[string][]string // node identity → the management permits the test set
}

// setPowers gives node the management permits powers in the swarm, in place
// of those it held.
func (p *powerAuth) setPowers(node *astral.Identity, powers ...string) {
	p.powerMu.Lock()
	defer p.powerMu.Unlock()
	if p.powers == nil {
		p.powers = map[string][]string{}
	}
	p.powers[node.String()] = powers
}

// answers reports whether the walk allows action, when it is a management
// action; ok is false for any other action.
func (p *powerAuth) answers(action authapi.ActionObject) (allowed, ok bool) {
	if !slices.Contains(userapi.ManagementActions, action.ObjectType()) {
		return false, false
	}
	p.powerMu.Lock()
	defer p.powerMu.Unlock()
	return slices.Contains(p.powers[action.Actor().String()], action.ObjectType()), true
}

// swarmApps is an apphost module whose swarm apps a test sets.
type swarmApps struct {
	apphostmod.Module
	mu   sync.Mutex
	apps []*astral.Identity
}

func (a *swarmApps) IsSwarmApp(_ *astral.Context, app *astral.Identity) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(a.apps, app.IsEqual)
}

func (a *swarmApps) setApps(apps ...*astral.Identity) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.apps = apps
}

func (u *swarmUser) LocalSwarm() []*astral.Identity {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.swarm
}

func (u *swarmUser) Identity() *astral.Identity {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.user
}

// set replaces the swarm and the user.
func (u *swarmUser) set(swarm []*astral.Identity, userID *astral.Identity) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.swarm, u.user = swarm, userID
}

// Ready reports the user module ready at once.
func (u *swarmUser) Ready() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

// swarmAuth answers Authorize per action type.
type swarmAuth struct {
	authmod.Module
	powerAuth
	refuse map[string]bool // action type → refused
}

// SignedContracts finds a hosted_app contract unless refuse names its type.
func (a *swarmAuth) SignedContracts() authmod.ContractQueryBuilder {
	return hostedQuery{refused: a.refuse[apphostapi.HostedAppAction{}.ObjectType()]}
}

func (a *swarmAuth) Authorize(_ *astral.Context, action authapi.ActionObject) bool {
	if allowed, ok := a.answers(action); ok {
		return allowed
	}
	return !a.refuse[action.ObjectType()]
}

type swarm struct {
	a, b  *Module
	nodeA *swarmNode
	authA *swarmAuth
	authB *swarmAuth
	apps  *swarmApps
}

func newSwarm() *swarm {
	cfg := coordinator.DefaultConfig()
	cfg.InitialBudget = time.Second
	s := &swarm{
		nodeA: &swarmNode{id: astral.GenerateIdentity()},
		authA: &swarmAuth{refuse: map[string]bool{}},
		authB: &swarmAuth{refuse: map[string]bool{}},
	}
	nodeB := &swarmNode{id: astral.GenerateIdentity()}
	members := &swarmUser{swarm: []*astral.Identity{s.nodeA.id, nodeB.id}}
	s.apps = &swarmApps{}
	s.a = &Module{Deps: Deps{Auth: s.authA, Apphost: s.apps, User: members}, node: s.nodeA, log: alog.New(s.nodeA.id), coord: coordinator.New(cfg)}
	s.b = &Module{Deps: Deps{Auth: s.authB, Apphost: s.apps, User: members}, node: nodeB, log: alog.New(nodeB.id), coord: coordinator.New(cfg)}
	s.nodeA.peer = s.b
	s.a.coord.SetMembers(s.a.swarmMembers())
	s.b.coord.SetMembers(s.b.swarmMembers())
	return s
}

// An app on A discovering with reach=swarm sees A's and B's providers; B's
// provider evaluates the app, not node A.
func TestSwarmDiscoveryCarriesTheAppToAMember(t *testing.T) {
	s := newSwarm()
	_, localP := advertise(t, s.a, "player", available)
	asked := make(chan *astral.Identity, 4)
	_, remoteP := advertise(t, s.b, "player", func(a *services.Ask) *services.Update {
		asked <- a.CallerID
		return &services.Update{Available: true}
	})
	app := astral.GenerateIdentity()

	c := open(t, s.a.OpDiscover, app, "services.discover?services=player&reach=swarm", false)
	seen := map[string]bool{}
	for range 2 {
		seen[expect[*services.Update](t, c).ProviderID.String()] = true
	}
	expect[*astral.EOS](t, c)
	expectEnd(t, c)

	if !seen[localP.String()] || !seen[remoteP.String()] {
		t.Fatalf("saw %v; want the local and the member's provider", seen)
	}
	if caller := <-asked; !caller.IsEqual(app) {
		t.Fatalf("the member's provider evaluated %v; want the app %v", caller, app)
	}
}

// TestServicesSwarmPushesNothing: node A carries an app's swarm discovery to a
// member with the discovery alone, and pushes the member no hosted_app contract
// first; the member learns the contract through the swarm state.
func TestServicesSwarmPushesNothing(t *testing.T) {
	s := newSwarm()
	_, remoteP := advertise(t, s.b, "player", available)

	c := open(t, s.a.OpDiscover, astral.GenerateIdentity(), "services.discover?services=player&reach=swarm", false)
	if u := expect[*services.Update](t, c); !u.ProviderID.IsEqual(remoteP) {
		t.Fatalf("got %v; want the member's provider", u.ProviderID)
	}
	expect[*astral.EOS](t, c)

	if ops := s.nodeA.routedOps(); !slices.Equal(ops, []string{services.MethodDiscover}) {
		t.Fatalf("node A routed %q to the member; want the discovery alone", ops)
	}
}

// TestUserCarryAsksMemberAsThisNode: node A carries the user's swarm discovery
// to a member naming itself in for, since no node relays as the user, and an
// app's naming the app. The member's provider evaluates the identity named in
// for, and both callers see it.
func TestUserCarryAsksMemberAsThisNode(t *testing.T) {
	s := newSwarm()
	userID, app := astral.GenerateIdentity(), astral.GenerateIdentity()
	members := s.a.User.(*swarmUser)
	members.set(members.LocalSwarm(), userID)
	evaluated := make(chan *astral.Identity, 4)
	_, remoteP := advertise(t, s.b, "player", func(a *services.Ask) *services.Update {
		evaluated <- a.CallerID
		return &services.Update{Available: true}
	})
	asked := make(chan string, 4)
	s.nodeA.op = func(ctx *astral.Context, q *routing.IncomingQuery, args opDiscoverArgs) error {
		asked <- args.For
		return s.b.OpDiscover(ctx, q, args)
	}

	for _, tc := range []struct {
		name         string
		caller, want *astral.Identity
	}{
		{"the user", userID, s.nodeA.id},
		{"an app", app, app},
	} {
		c := open(t, s.a.OpDiscover, tc.caller, "services.discover?services=player&reach=swarm", false)
		if u := expect[*services.Update](t, c); !u.ProviderID.IsEqual(remoteP) {
			t.Fatalf("%s: got %v; want the member's provider", tc.name, u.ProviderID)
		}
		expect[*astral.EOS](t, c)
		if got := <-asked; got != tc.want.String() {
			t.Fatalf("%s: node A asked the member for %v; want %v", tc.name, got, tc.want)
		}
		if got := <-evaluated; !got.IsEqual(tc.want) {
			t.Fatalf("%s: the member's provider evaluated %v; want %v", tc.name, got, tc.want)
		}
	}
}

// Losing the member's provider reaches the app's follow as a removal; the
// local offering stays.
func TestSwarmFollowCarriesMemberRemovals(t *testing.T) {
	s := newSwarm()
	advertise(t, s.a, "player", available)
	remote, remoteP := advertise(t, s.b, "player", available)

	c := open(t, s.a.OpDiscover, astral.GenerateIdentity(), "services.discover?services=player&reach=swarm&follow=true", false)
	expect[*services.Update](t, c)
	expect[*services.Update](t, c)
	expect[*astral.EOS](t, c)

	remote.close()
	r := expect[*services.Removed](t, c)
	if len(r.Offerings) != 1 || !r.Offerings[0].ProviderID.IsEqual(remoteP) {
		t.Fatalf("removed %+v; want the member's provider only", r.Offerings)
	}
}

// A member that refuses to act for the app, or cannot be reached, leaves the
// app with an incomplete outcome rather than a false complete one.
func TestSwarmMemberFailureIsIncomplete(t *testing.T) {
	for name, fail := range map[string]func(*swarm){
		"refuses relay": func(s *swarm) { s.authB.refuse[apphostapi.HostedAppAction{}.ObjectType()] = true },
		"unreachable":   func(s *swarm) { s.nodeA.down.Store(true) },
	} {
		t.Run(name, func(t *testing.T) {
			s := newSwarm()
			fail(s)
			c := open(t, s.a.OpDiscover, astral.GenerateIdentity(), "services.discover?services=player&reach=swarm", false)
			in := expect[*services.Incomplete](t, c)
			if len(in.Services) != 1 || in.Services[0] != "player" {
				t.Fatalf("incomplete %+v; want player", in.Services)
			}
			expect[*astral.EOS](t, c)
		})
	}
}

// A member out of reach at first is asked again when a link to it appears.
func TestSwarmRestoresAMemberOnLink(t *testing.T) {
	s := newSwarm()
	_, remoteP := advertise(t, s.b, "player", available)
	s.nodeA.down.Store(true)

	c := open(t, s.a.OpDiscover, astral.GenerateIdentity(), "services.discover?services=player&reach=swarm&follow=true", false)
	expect[*services.Incomplete](t, c)
	expect[*astral.EOS](t, c)

	s.nodeA.down.Store(false)
	s.a.links.notify(s.b.node.Identity())
	if u := expect[*services.Update](t, c); !u.ProviderID.IsEqual(remoteP) {
		t.Fatalf("got %v; want the member's provider after the link", u.ProviderID)
	}
}

// The host carries a discovery for an app without permits and filters what
// the member returns: the member's provider is asked, nothing reaches the app.
func TestSwarmHostFiltersWhatItCarries(t *testing.T) {
	s := newSwarm()
	asked := make(chan struct{}, 1)
	advertise(t, s.b, "player", func(*services.Ask) *services.Update {
		asked <- struct{}{}
		return &services.Update{Available: true}
	})
	s.authA.refuse[services.ServiceDiscoveryAction{}.ObjectType()] = true

	c := open(t, s.a.OpDiscover, astral.GenerateIdentity(), "services.discover?services=player&reach=swarm", false)
	if ng := expect[*services.NotGranted](t, c); len(ng.Services) != 1 || ng.Services[0] != "player" {
		t.Fatalf("not granted %v; want player", ng.Services)
	}
	expect[*astral.EOS](t, c)
	expectEnd(t, c)
	select {
	case <-asked:
	case <-time.After(testWait):
		t.Fatal("the member's provider was not asked")
	}
}

// TestMemberDiscoveryReachSwarmEmpty: an app on node A discovers with
// reach=swarm, and B refuses A the discovery of its services, as it refuses
// every node of its swarm below Privileged. B contributes nothing, with names
// or without, and its providers are never asked; the app still sees A's own
// provider. A asking B directly is no swarm caller there, so B's open provider
// stays hidden from it.
func TestMemberDiscoveryReachSwarmEmpty(t *testing.T) {
	s := newSwarm()
	s.authB.refuse[services.ServiceDiscoveryAction{}.ObjectType()] = true
	_, localP := advertise(t, s.a, "player", available)
	asked := make(chan struct{}, 8)
	offer := func(*services.Ask) *services.Update {
		asked <- struct{}{}
		return &services.Update{Available: true}
	}
	advertise(t, s.b, "player", offer)
	advertise(t, s.b, "radio", offer)
	app := astral.GenerateIdentity()

	for _, query := range []string{
		"services.discover?services=player&reach=swarm",
		"services.discover?reach=swarm",
	} {
		providers, incomplete := discoverUntilEOS(t, open(t, s.a.OpDiscover, app, query, false))
		if len(providers) != 1 || !providers[0].IsEqual(localP) || !incomplete {
			t.Fatalf("%s: offered %v, incomplete %v; want A's provider %v alone, incomplete", query, providers, incomplete, localP)
		}
	}
	select {
	case <-asked:
		t.Fatal("a refused carry asked a provider on B")
	case <-time.After(100 * time.Millisecond):
	}

	c := open(t, s.b.OpDiscover, s.nodeA.id, "services.discover?services=player", true)
	expect[*services.NotGranted](t, c)
	expect[*astral.EOS](t, c)
}

// TestPrivilegedCarrierDiscoversWithoutNames: an app on node A discovers every
// service with reach=swarm. B refuses the carry while A holds no power, or is a
// Member or Trusted, in B's swarm, though B's auth admits A to the discovery of
// every named service, and admits it once A is Privileged: no service is named
// to authorize, so the carry without names reads the power.
func TestPrivilegedCarrierDiscoversWithoutNames(t *testing.T) {
	s := newSwarm()
	_, localP := advertise(t, s.a, "player", available)
	_, playerP := advertise(t, s.b, "player", available)
	_, radioP := advertise(t, s.b, "radio", available)
	app := astral.GenerateIdentity()
	const query = "services.discover?reach=swarm"

	for _, powers := range [][]string{nil, {manageUserDataAction}} {
		s.authB.setPowers(s.nodeA.id, powers...)
		providers, incomplete := discoverUntilEOS(t, open(t, s.a.OpDiscover, app, query, false))
		if len(providers) != 1 || !providers[0].IsEqual(localP) || !incomplete {
			t.Fatalf("A holding %q: offered %v, incomplete %v; want A's provider %v alone, incomplete", powers, providers, incomplete, localP)
		}
	}

	s.authB.setPowers(s.nodeA.id, manageSwarmAction)

	providers, incomplete := discoverUntilEOS(t, open(t, s.a.OpDiscover, app, query, false))
	for _, want := range []*astral.Identity{localP, playerP, radioP} {
		if !slices.ContainsFunc(providers, want.IsEqual) {
			t.Errorf("A Privileged: offered %v; want %v among them", providers, want)
		}
	}
	if len(providers) != 3 || incomplete {
		t.Fatalf("A Privileged: offered %v, incomplete %v; want three providers, complete", providers, incomplete)
	}
}

// TestThisNodeCarriesNoDiscoveryWithoutNames: a remote HTTP client holding a
// token issued to node B reaches B's discover op with network origin, as B. B
// refuses it a discovery without names for an app, though B is Privileged in
// its own swarm.
func TestThisNodeCarriesNoDiscoveryWithoutNames(t *testing.T) {
	s := newSwarm()
	advertise(t, s.b, "player", available)
	self := s.b.node.Identity()
	s.authB.setPowers(self, manageSwarmAction)

	c := open(t, s.b.OpDiscover, self, "services.discover?for="+astral.GenerateIdentity().String(), true)
	if err := expect[*astral.ErrorMessage](t, c); err.Error() != errCarryWithoutNames.Error() {
		t.Fatalf("B carrying for itself: refused with %q; want %q", err, errCarryWithoutNames)
	}
}

// discoverUntilEOS reads a discovery until its eos, and returns the providers
// of the updates and whether services.incomplete arrived.
func discoverUntilEOS(t *testing.T, c *peer) (providers []*astral.Identity, incomplete bool) {
	t.Helper()
	for {
		obj, err := recv(t, c)
		if err != nil {
			t.Fatalf("receive: %v", err)
		}
		switch o := obj.(type) {
		case *services.Update:
			providers = append(providers, o.ProviderID)
		case *services.Incomplete:
			incomplete = true
		case *services.NotGranted:
		case *astral.EOS:
			return providers, incomplete
		default:
			t.Fatalf("received %s %v", obj.ObjectType(), obj)
		}
	}
}

// Admission rules on reach and for.
func TestDiscoverReachAndForAdmission(t *testing.T) {
	app := astral.GenerateIdentity().String()
	for name, tc := range map[string]struct {
		query   string
		network bool
	}{
		"unknown reach":           {"services.discover?services=player&reach=network", false},
		"for from a local caller": {"services.discover?services=player&for=" + app, false},
		"for carried further":     {"services.discover?services=player&reach=swarm&for=" + app, true},
		"for without services":    {"services.discover?for=" + app, true},
		"swarm reach over a link": {"services.discover?services=player&reach=swarm", true},
		"invalid for":             {"services.discover?services=player&for=nobody", true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSwarm()
			c := open(t, s.a.OpDiscover, astral.GenerateIdentity(), tc.query, tc.network)
			expect[*astral.ErrorMessage](t, c)
		})
	}
}

// Node identity cannot advertise: the query is answered auth.ErrNotPermitted.
func TestAdvertiseRejectsTheNodeIdentity(t *testing.T) {
	mod, _ := wireModule(true)
	op, err := routing.NewOp(mod.OpAdvertise)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(testWait)
	defer cancel()
	nodeID := mod.node.Identity()
	w := newRecordingWriter()
	_, err = op.RouteQuery(ctx, astral.Launch(query.New(nodeID, nodeID, "services.advertise?services=nat", nil)), w)
	if err != nil {
		t.Fatalf("advertise as the node: route: %v", err)
	}
	if got, want := w.refusal(t), authapi.ErrNotPermitted.Error(); got != want {
		t.Fatalf("advertise as the node: answered %q; want %q", got, want)
	}
}

// countingNode routes like cuttableNode and counts the queries it routes.
type countingNode struct {
	*cuttableNode
	routes atomic.Int32
}

func (n *countingNode) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	n.routes.Add(1)
	return n.cuttableNode.RouteQuery(ctx, q, w)
}

// A member that leaves the swarm, as when its membership contract expires,
// leaves an open swarm follow through this node's SwarmMemberLeft event: its
// offerings are removed and its carry stops, so a cut stream is never retried.
func TestSwarmMemberLeftEventEndsTheMembersCarry(t *testing.T) {
	s := newSwarm()
	node := &countingNode{cuttableNode: newCuttableNode(s.nodeA)}
	s.a.node = node
	advertise(t, s.a, "player", available)
	_, remoteP := advertise(t, s.b, "player", available)

	c := open(t, s.a.OpDiscover, astral.GenerateIdentity(), "services.discover?services=player&reach=swarm&follow=true", false)
	expect[*services.Update](t, c)
	expect[*services.Update](t, c)
	expect[*astral.EOS](t, c)
	node.waitEOS(t)

	s.a.User.(*swarmUser).set([]*astral.Identity{s.nodeA.id}, nil)
	left := &events.Event{Data: &userapi.SwarmMemberLeft{NodeID: s.b.node.Identity()}}
	if err := s.a.ReceiveObject(&linkDrop{sender: s.nodeA.id, obj: left}); err != nil {
		t.Fatal(err)
	}
	r := expect[*services.Removed](t, c)
	if len(r.Offerings) != 1 || !r.Offerings[0].ProviderID.IsEqual(remoteP) {
		t.Fatalf("removed %+v; want the departed member's provider only", r.Offerings)
	}

	routes := node.routes.Load()
	node.cut()
	time.Sleep(carryRetryFirst + carryRetryFirst/2)
	if n := node.routes.Load(); n != routes {
		t.Fatalf("%d queries to the departed member after it left; want none", n-routes)
	}
}

// A carry that ends once the member is out of the local swarm, as when a ban
// closes the link before this node handles SwarmMemberLeft, removes the
// member's offerings with member_left and does not retry the member.
func TestSwarmCarryEndedByABanReportsMemberLeft(t *testing.T) {
	s := newSwarm()
	node := &countingNode{cuttableNode: newCuttableNode(s.nodeA)}
	s.a.node = node
	advertise(t, s.a, "player", available)
	_, remoteP := advertise(t, s.b, "player", available)

	c := open(t, s.a.OpDiscover, astral.GenerateIdentity(), "services.discover?services=player&reach=swarm&follow=true", false)
	expect[*services.Update](t, c)
	expect[*services.Update](t, c)
	expect[*astral.EOS](t, c)
	node.waitEOS(t)

	s.a.User.(*swarmUser).set([]*astral.Identity{s.nodeA.id}, nil)
	routes := node.routes.Load()
	node.cut()
	r := expect[*services.Removed](t, c)
	if len(r.Offerings) != 1 || !r.Offerings[0].ProviderID.IsEqual(remoteP) {
		t.Fatalf("removed %+v; want the expelled member's provider only", r.Offerings)
	}
	if got := services.RemovalCause(r.Cause); got != services.CauseMemberLeft {
		t.Fatalf("removed with cause %v; want member_left", got)
	}

	s.a.links.notify(s.b.node.Identity())
	time.Sleep(carryRetryFirst + carryRetryFirst/2)
	if n := node.routes.Load(); n != routes {
		t.Fatalf("%d queries to the expelled member after its carry ended; want none", n-routes)
	}
}
