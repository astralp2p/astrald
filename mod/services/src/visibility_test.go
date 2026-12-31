package services

import (
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// clauseAuth grants every action except service discovery, which it grants to
// the swarm's nodes, as a discovery contract the user signs for them would, and
// to the (actor, service, node) clauses it holds, and the action types it
// refuses. With block set, every Authorize waits for it to
// close.
type clauseAuth struct {
	authmod.Module
	powerAuth

	mu        sync.Mutex
	nodes     []*astral.Identity
	clauses   map[string]bool
	refused   map[string]bool // action type → refused
	block     chan struct{}
	onIndexed []func(*authapi.SignedContract)
}

func (a *clauseAuth) revoke(actor *astral.Identity, service string, node *astral.Identity) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.clauses, clauseKeyOf(actor, service, node))
}

// setDiscoverers replaces the nodes that may discover every service.
func (a *clauseAuth) setDiscoverers(nodes ...*astral.Identity) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nodes = nodes
}

func (a *clauseAuth) refuse(actionType string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.refused == nil {
		a.refused = map[string]bool{}
	}
	a.refused[actionType] = true
}

func (a *clauseAuth) setBlock(ch chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.block = ch
}

// SignedContracts finds a hosting contract unless refuse named its type.
func (a *clauseAuth) SignedContracts() authmod.ContractQueryBuilder {
	a.mu.Lock()
	defer a.mu.Unlock()
	return hostedQuery{refused: a.refused[apphost.HostedIdentityRole{}.ObjectType()]}
}

// hostedQuery answers a lookup of a hosting contract with one contract, or
// with none when refused.
type hostedQuery struct{ refused bool }

func (q hostedQuery) WithIssuer(*astral.Identity) authmod.ContractQueryBuilder  { return q }
func (q hostedQuery) WithSubject(*astral.Identity) authmod.ContractQueryBuilder { return q }
func (q hostedQuery) WithAction(...astral.Object) authmod.ContractQueryBuilder  { return q }
func (q hostedQuery) Find(*astral.Context) ([]*authapi.SignedContract, error) {
	if q.refused {
		return nil, nil
	}
	return []*authapi.SignedContract{{Contract: &authapi.Contract{}}}, nil
}

func (a *clauseAuth) OnContractIndexed(fn func(*authapi.SignedContract)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.onIndexed = append(a.onIndexed, fn)
}

// indexed runs the callbacks as auth does after indexing sc.
func (a *clauseAuth) indexed(sc *authapi.SignedContract) {
	a.mu.Lock()
	callbacks := slices.Clone(a.onIndexed)
	a.mu.Unlock()
	for _, fn := range callbacks {
		fn(sc)
	}
}

func clauseKeyOf(actor *astral.Identity, service string, node *astral.Identity) string {
	return actor.String() + "|" + service + "|" + node.String()
}

func (a *clauseAuth) grant(actor *astral.Identity, service string, node *astral.Identity) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.clauses[clauseKeyOf(actor, service, node)] = true
}

func (a *clauseAuth) Authorize(_ *astral.Context, object astral.Object) bool {
	action, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	if allowed, ok := a.answers(action); ok {
		return allowed
	}
	a.mu.Lock()
	block, refused := a.block, a.refused[action.ObjectType()]
	a.mu.Unlock()
	if block != nil {
		<-block
	}
	if refused {
		return false
	}
	d, ok := action.(*services.DiscoverServiceAction)
	if !ok {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if slices.ContainsFunc(a.nodes, d.Actor().IsEqual) {
		return true
	}
	return a.clauses[clauseKeyOf(d.Actor(), string(d.Service), d.NodeID)]
}

// visibilitySwarm is two nodes, A and B, with one swarm app and the clauses
// the test grants.
type visibilitySwarm struct {
	*swarm
	auth *clauseAuth
	app  *astral.Identity
}

func newVisibilitySwarm() *visibilitySwarm {
	s := newSwarm()
	pa := &clauseAuth{nodes: []*astral.Identity{s.a.node.Identity(), s.b.node.Identity()}, clauses: map[string]bool{}}
	s.a.Auth, s.b.Auth = pa, pa
	app := astral.GenerateIdentity()
	s.apps.apps = []*astral.Identity{app}
	return &visibilitySwarm{swarm: s, auth: pa, app: app}
}

// collect reads updates until eos and returns the names they offer, sorted,
// and the services not granted.
func collect(t *testing.T, c *peer) (offered, notGranted []string) {
	t.Helper()
	for {
		obj, err := recv(t, c)
		if err != nil {
			t.Fatalf("receive: %v", err)
		}
		switch o := obj.(type) {
		case *services.NotGranted:
			if offered != nil {
				t.Fatal("services.not_granted after an update")
			}
			for _, s := range o.Services {
				notGranted = append(notGranted, string(s))
			}
		case *services.Update:
			offered = append(offered, string(o.Name))
		case *astral.EOS:
			sort.Strings(offered)
			return offered, notGranted
		default:
			t.Fatalf("received %s %v", obj.ObjectType(), obj)
		}
	}
}

func equal(got []string, want ...string) bool { return slices.Equal(got, want) }

// A swarm app finds an open provider without a grant, and does not find a
// private one.
func TestSwarmAppFindsAnOpenProviderWithoutAGrant(t *testing.T) {
	v := newVisibilitySwarm()
	advertise(t, v.a, "player", available)
	advertise(t, v.a, "bitcoin-wallet&open=false", available)

	c := open(t, v.a.OpDiscover, v.app, "services.discover?services=player,bitcoin-wallet", false)
	offered, ng := collect(t, c)
	if !equal(offered, "player") || !equal(ng, "bitcoin-wallet", "player") {
		t.Fatalf("offered %v, not granted %v; want player, and both not granted", offered, ng)
	}
}

// A private provider reaches only a caller holding a clause for it on its
// node, on this node and on a swarm member.
func TestPrivateProviderNeedsAClause(t *testing.T) {
	for _, where := range []string{"local", "member"} {
		t.Run(where, func(t *testing.T) {
			v := newVisibilitySwarm()
			host := v.a
			if where == "member" {
				host = v.b
			}
			advertise(t, host, "bitcoin-wallet&open=false", available)
			query := "services.discover?services=bitcoin-wallet&reach=swarm"

			offered, _ := collect(t, open(t, v.a.OpDiscover, v.app, query, false))
			if len(offered) != 0 {
				t.Fatalf("offered %v without a permit", offered)
			}

			v.auth.grant(v.app, "bitcoin-wallet", host.node.Identity())
			offered, ng := collect(t, open(t, v.a.OpDiscover, v.app, query, false))
			if !equal(offered, "bitcoin-wallet") {
				t.Fatalf("offered %v with a permit; want the wallet", offered)
			}
			if !equal(ng, "bitcoin-wallet") {
				t.Fatalf("not granted %v; want the wallet, whose other node has no permit", ng)
			}
		})
	}
}

// A discovery without names returns exactly what the caller may see: open
// providers for a swarm app, plus the private ones it holds clauses for.
//
// note: A is a manager in B's swarm, because only a manager receives private
// offerings in a discovery without names (TestCarryWithoutNamesReadsTheRole).
// B sends A every offering, and A filters them for its caller.
func TestDiscoverWithoutNamesShowsWhatTheCallerMaySee(t *testing.T) {
	v := newVisibilitySwarm()
	v.auth.setPowers(v.a.node.Identity(), managerRole)
	advertise(t, v.a, "player", available)
	advertise(t, v.a, "wallet&open=false", available)
	advertise(t, v.a, "secret&open=false", available)
	advertise(t, v.b, "radio", available)
	advertise(t, v.b, "vault&open=false", available)
	v.auth.grant(v.app, "wallet", v.a.node.Identity())
	v.auth.grant(v.app, "vault", v.b.node.Identity())

	offered, ng := collect(t, open(t, v.a.OpDiscover, v.app, "services.discover?reach=swarm", false))
	if !equal(offered, "player", "radio", "vault", "wallet") || ng != nil {
		t.Fatalf("offered %v, not granted %v; want player, radio, vault, wallet and no report", offered, ng)
	}

	friend := astral.GenerateIdentity()
	v.auth.grant(friend, "secret", v.a.node.Identity())
	offered, _ = collect(t, open(t, v.a.OpDiscover, friend, "services.discover?reach=swarm", false))
	if !equal(offered, "secret") {
		t.Fatalf("a caller outside the swarm was offered %v; want only its permitted secret", offered)
	}
}

// A linked identity outside the swarm finds nothing without a clause, open
// providers included.
func TestLinkedIdentityOutsideTheSwarmSeesNothing(t *testing.T) {
	v := newVisibilitySwarm()
	advertise(t, v.a, "player", available)
	friend := astral.GenerateIdentity()

	offered, ng := collect(t, open(t, v.a.OpDiscover, friend, "services.discover?services=player", true))
	if len(offered) != 0 || !equal(ng, "player") {
		t.Fatalf("offered %v, not granted %v; want nothing and player", offered, ng)
	}

	v.auth.grant(friend, "player", v.a.node.Identity())
	if offered, _ := collect(t, open(t, v.a.OpDiscover, friend, "services.discover?services=player", true)); !equal(offered, "player") {
		t.Fatalf("offered %v with a permit; want player", offered)
	}
}

// A private list entry hides an open provider from swarm apps without a
// clause; nothing in the list makes an open:false provider visible.
func TestPrivateListOnlyHides(t *testing.T) {
	v := newVisibilitySwarm()
	_, player := advertise(t, v.a, "player", available)
	advertise(t, v.a, "bitcoin-wallet&open=false", available)
	v.a.coord.SetPrivate(&services.PrivateList{Entries: []*services.PrivateEntry{
		{Service: "player", ProviderID: player},
		{Service: "radio"},
	}})

	offered, _ := collect(t, open(t, v.a.OpDiscover, v.app, "services.discover", false))
	if len(offered) != 0 {
		t.Fatalf("offered %v; want the listed player and the private wallet hidden", offered)
	}

	v.auth.grant(v.app, "player", v.a.node.Identity())
	if offered, _ := collect(t, open(t, v.a.OpDiscover, v.app, "services.discover", false)); !equal(offered, "player") {
		t.Fatalf("offered %v; a permit shows a listed provider", offered)
	}
}

// A follow loses an offering whose provider the list makes private, and sees
// it again when the entry goes.
func TestPrivateListChangeReachesAFollow(t *testing.T) {
	v := newVisibilitySwarm()
	_, player := advertise(t, v.a, "player", available)

	c := open(t, v.a.OpDiscover, v.app, "services.discover?services=player&follow=true", false)
	expect[*services.NotGranted](t, c)
	expect[*services.Update](t, c)
	expect[*astral.EOS](t, c)

	v.a.coord.SetPrivate(&services.PrivateList{Entries: []*services.PrivateEntry{{Service: "player"}}})
	r := expect[*services.Removed](t, c)
	if len(r.Offerings) != 1 || !r.Offerings[0].ProviderID.IsEqual(player) {
		t.Fatalf("removed %v; want the player", r.Offerings)
	}

	v.a.coord.SetPrivate(nil)
	if u := expect[*services.Update](t, c); !u.ProviderID.IsEqual(player) {
		t.Fatalf("got %v; want the player back", u.ProviderID)
	}
}

// A follow without names is refused before any work.
func TestFollowWithoutNamesIsRefused(t *testing.T) {
	v := newVisibilitySwarm()
	c := open(t, v.a.OpDiscover, v.app, "services.discover?follow=true", false)
	expect[*astral.ErrorMessage](t, c)
	expectEnd(t, c)
}

// A member asked with tagged sends each offering with its visibility.
func TestMemberTagsEachOffering(t *testing.T) {
	v := newVisibilitySwarm()
	advertise(t, v.b, "player", available)
	advertise(t, v.b, "bitcoin-wallet&open=false", available)

	q := "services.discover?services=bitcoin-wallet,player&tagged=true&for=" + v.app.String()
	c := open(t, v.b.OpDiscover, v.a.node.Identity(), q, true)
	tags := map[string]bool{}
	for range 2 {
		u := expect[*services.TaggedUpdate](t, c)
		tags[string(u.Update.Name)] = bool(u.Open)
	}
	expect[*astral.EOS](t, c)
	if !tags["player"] || tags["bitcoin-wallet"] {
		t.Fatalf("tags %v; want player open and the wallet private", tags)
	}
}

// A member's tagged follow re-sends a shown offering with its new tag when
// the member's private list changes, and the host then removes it from a
// caller that may no longer see it.
func TestPrivateListChangeOnAMemberRetagsItsFollow(t *testing.T) {
	v := newVisibilitySwarm()
	advertise(t, v.b, "player", available)

	q := "services.discover?services=player&follow=true&tagged=true&for=" + v.app.String()
	member := open(t, v.b.OpDiscover, v.a.node.Identity(), q, true)
	if u := expect[*services.TaggedUpdate](t, member); !bool(u.Open) {
		t.Fatal("the open player is tagged private")
	}
	expect[*astral.EOS](t, member)

	host := open(t, v.a.OpDiscover, v.app, "services.discover?services=player&follow=true&reach=swarm", false)
	expect[*services.NotGranted](t, host)
	expect[*services.Update](t, host)
	expect[*astral.EOS](t, host)

	v.b.coord.SetPrivate(&services.PrivateList{Entries: []*services.PrivateEntry{{Service: "player"}}})
	// note: the host's carry asked the same provider for the same caller, so
	// the member's follow can first receive that answer, tagged before the change.
	for i := 0; ; i++ {
		if u := expect[*services.TaggedUpdate](t, member); !bool(u.Open) {
			break
		}
		if i == 2 {
			t.Fatal("the listed player stays tagged open")
		}
	}
	if r := expect[*services.Removed](t, host); len(r.Offerings) != 1 {
		t.Fatalf("removed %v; want the player", r.Offerings)
	}
}

// Who sees open offerings: a swarm app and the user; never a swarm node, a
// manager included, the node itself, the zero identity, or an identity
// outside the swarm.
func TestIsSwarmCaller(t *testing.T) {
	v := newVisibilitySwarm()
	v.auth.setPowers(v.b.node.Identity(), managerRole)
	usr := astral.GenerateIdentity()
	v.a.User.(*swarmUser).user = usr
	ctx := astral.NewContext(nil)
	for _, tc := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"swarm app", v.app, true},
		{"user", usr, true},
		{"manager swarm node", v.b.node.Identity(), false},
		{"this node", v.a.node.Identity(), false},
		{"zero", &astral.Identity{}, false},
		{"nil", nil, false},
		{"stranger", astral.GenerateIdentity(), false},
	} {
		if got := v.a.isSwarmCaller(ctx, tc.id); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	v.a.User.(*swarmUser).user = &astral.Identity{}
	if v.a.isSwarmCaller(ctx, astral.GenerateIdentity()) {
		t.Error("a node without a user makes a stranger a swarm caller")
	}
}

// Run applies every change of the private list in the tree value.
func TestRunAppliesThePrivateList(t *testing.T) {
	v := newVisibilitySwarm()
	_, player := advertise(t, v.a, "player", available)

	// why: a follow, because a one-shot discovery that is open while the list
	// changes can also receive the removal.
	c := open(t, v.a.OpDiscover, v.app, "services.discover?services=player&follow=true", false)
	expect[*services.NotGranted](t, c)
	expect[*services.Update](t, c)
	expect[*astral.EOS](t, c)

	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()
	ran := make(chan error, 1)
	go func() { ran <- v.a.Run(ctx) }()

	if err := v.a.visibility.Private.Set(ctx, &services.PrivateList{Entries: []*services.PrivateEntry{{Service: "player"}}}); err != nil {
		t.Fatal(err)
	}
	expectRemoved(t, c, player, services.CauseHidden)

	cancel()
	select {
	case err := <-ran:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(testWait):
		t.Fatal("Run outlived its context")
	}
}
