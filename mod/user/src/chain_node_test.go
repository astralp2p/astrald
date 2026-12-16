package user_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// seeObjects is the action the chain tests ask for: the right to read the
// objects of a node, which is the service the apps reach on another node.
//
// note: ServiceDiscovery is not asked for, since no node approves a request
// for it (TestPrivilegedNodeAnswersChainableActionsOnly).
var seeObjects = auth.SeeObjectsAction{}.ObjectType()

// TestAppOnMemberReachesServiceThroughChain: the app of Member host b is
// refused SeeObjects on c, a third Member, until it calls
// apphost.request_contract on b and the user approves the request on
// Privileged node a. The call returns the contract from b to the app, and the
// chain holds on c: a → b carries the permit one hop, b → app carries it at
// delegation 0, both name the request, and no contract from a or the user
// names the app.
//
// why c, and not a or b: a roots the chain in its own node clause, and b holds
// the link it signed itself. c holds the chain through the swarm state alone.
func TestAppOnMemberReachesServiceThroughChain(t *testing.T) {
	a, b, c := runChainTrio(t)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	if authOf(c).Authorize(ctx, seeObjectsBy(app)) {
		t.Fatal("c allows the app SeeObjects before it asked for it")
	}

	requestID := requestSeeObjects(t, b, a, app)
	awaitAppLink(t, requestID, app, swarmStoreOf(t, a), swarmStoreOf(t, b), swarmStoreOf(t, c))
	nodetest.WaitFor(t, "c allows the app SeeObjects through a → b → app", func() bool {
		return authOf(c).Authorize(ctx, seeObjectsBy(app))
	})

	hostLink, appLink := chainOf(t, swarmStoreOf(t, c), requestID, a.Identity(), b.Identity(), app)
	if len(hostLink.Permits) != 1 || hostLink.Permits[0].Delegation != 1 || len(appLink.Permits) != 1 || appLink.Permits[0].Delegation != 0 {
		t.Errorf("the host link permits %v, the app link %v; want one permit at delegation 1 and 0", hostLink.Permits, appLink.Permits)
	}
	for name, store := range map[string]*swarmstate.Store{"a": swarmStoreOf(t, a), "b": swarmStoreOf(t, b), "c": swarmStoreOf(t, c)} {
		if from := issuersTo(store, app); len(from) != 1 || !from[0].IsEqual(b.Identity()) {
			t.Errorf("%v holds contracts to the app from %v; want b alone", name, from)
		}
	}
}

// TestAppCallRefusedWithoutHostLink: with b's link to its app in c's auth
// index and no link from a to b in c's set, c refuses the app SeeObjects, and
// refuses b itself too, so no Member-wide right stands in for the chain. Once
// the user approves a request of the app on a, the same call is allowed.
//
// why b is asked as itself: the Member-wide SeeObjects row is gone, so the
// refusal of the app is the chain's and not an old row's.
func TestAppCallRefusedWithoutHostLink(t *testing.T) {
	a, b, c := runChainTrio(t)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	app := provisionApp(t, b)
	alone := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    b.Identity(),
		Subject:   app,
		Permits:   []*auth.Permit{{Action: astral.String8(seeObjects)}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	if err := authOf(b).SignContract(ctx, alone); err != nil {
		t.Fatalf("sign the app link as b and the app: %v", err)
	}
	if err := authOf(c).IndexContract(ctx, alone); err != nil {
		t.Fatalf("index the app link on c: %v", err)
	}

	if from := subjectsFrom(swarmStoreOf(t, c), a.Identity()); len(from) != 0 {
		t.Fatalf("c holds contracts %v from a before any request; want none", from)
	}
	if authOf(c).Authorize(ctx, seeObjectsBy(b.Identity())) {
		t.Fatal("c allows the Member b SeeObjects as itself; want the member-wide row gone")
	}
	if authOf(c).Authorize(ctx, seeObjectsBy(app)) {
		t.Fatal("c allows the app SeeObjects through b's link alone; want a refusal")
	}

	requestID := requestSeeObjects(t, b, a, app)
	awaitAppLink(t, requestID, app, swarmStoreOf(t, a), swarmStoreOf(t, b), swarmStoreOf(t, c))
	nodetest.WaitFor(t, "c allows the app SeeObjects once a → b is in the set", func() bool {
		return authOf(c).Authorize(ctx, seeObjectsBy(app))
	})
}

// TestMovedAppRegainsAccess: an app that reaches c through host b has no
// access as a new app on host c. The moved app is a new identity, since the
// key stays with its old host. It reaches b once c files a fresh request for
// it and the user approves it on a: the host link of the new chain is a → c,
// no contract from b names the new app, and the chain of the old app stays in
// the set.
//
// why b is asked: b is a node the new chain's links leave out, so b holds
// them only through the swarm state, and b's own links to the old app reach
// the new app nowhere.
func TestMovedAppRegainsAccess(t *testing.T) {
	a, b, c := runChainTrio(t)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	stores := []*swarmstate.Store{swarmStoreOf(t, a), swarmStoreOf(t, b), swarmStoreOf(t, c)}

	old := provisionApp(t, b)
	first := requestSeeObjects(t, b, a, old)
	awaitAppLink(t, first, old, stores...)
	nodetest.WaitFor(t, "c allows the old app SeeObjects", func() bool {
		return authOf(c).Authorize(ctx, seeObjectsBy(old))
	})

	moved := provisionApp(t, c)
	if authOf(b).Authorize(ctx, seeObjectsBy(moved)) {
		t.Fatal("b allows the moved app SeeObjects before its request; want the old chain left behind")
	}
	second := requestSeeObjects(t, c, a, moved)
	awaitAppLink(t, second, moved, stores...)
	nodetest.WaitFor(t, "b allows the moved app SeeObjects through a → c → app", func() bool {
		return authOf(b).Authorize(ctx, seeObjectsBy(moved))
	})

	chainOf(t, swarmStoreOf(t, b), second, a.Identity(), c.Identity(), moved)
	if from := issuersTo(swarmStoreOf(t, b), moved); len(from) != 1 || !from[0].IsEqual(c.Identity()) {
		t.Errorf("b holds contracts to the moved app from %v; want its new host c alone", from)
	}
	chainOf(t, swarmStoreOf(t, b), first, a.Identity(), b.Identity(), old)
}

// runChainTrio runs the owner a, a Privileged node, and the Members b and c
// that join through it, and returns once their sets hold the same memberships.
func runChainTrio(t *testing.T) (a, b, c *nodetest.Node) {
	t.Helper()
	a = runClaimed(t, "")
	b = runJoiner(t, a)
	c = runJoiner(t, a)
	settleJoins(t, a, b, c)
	return a, b, c
}

// requestSeeObjects has app call apphost.request_contract on its host for
// SeeObjects, approves the request as the user on keyNode once the call names
// it, and returns the ID of the request, once the host has signed its link to
// the app.
func requestSeeObjects(t *testing.T, host, keyNode *nodetest.Node, app *astral.Identity) *astral.ObjectID {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	answered := false
	answer := func(obj astral.Object) {
		if id, ok := obj.(*astral.ObjectID); ok && !answered {
			answered = true
			answerAsUser(t, keyNode, id)
		}
	}
	client := apphostclient.New(host.Identity(), core.NewClientAs(host.Node, app))
	link, err := client.RequestContract(ctx, []*auth.Permit{{Action: astral.String8(seeObjects)}}, answer)
	if err != nil {
		t.Fatalf("apphost.request_contract of %v on %v: %v", app, host.Identity(), err)
	}
	if link.IsNil() || link.RequestID == nil || !link.Issuer.IsEqual(host.Identity()) || !link.Subject.IsEqual(app) {
		t.Fatalf("apphost.request_contract answered %v; want a contract from %v to %v that names the request", link, host.Identity(), app)
	}
	return link.RequestID
}

// seeObjectsBy is the SeeObjects action of actor.
func seeObjectsBy(actor *astral.Identity) *auth.SeeObjectsAction {
	return &auth.SeeObjectsAction{Action: auth.NewAction(actor)}
}

// chainOf returns the host link and the app link of the request requestID in
// store: the contract from issuer to host and the contract from host to app.
// It fails the test when store holds no such link, a second one, or another
// contract that names the request.
func chainOf(t *testing.T, store *swarmstate.Store, requestID *astral.ObjectID, issuer, host, app *astral.Identity) (hostLink, appLink *auth.SignedContract) {
	t.Helper()
	var hosts, apps int
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if !ok || sc.IsNil() || sc.RequestID == nil || !sc.RequestID.IsEqual(requestID) {
			return true
		}
		switch {
		case sc.Issuer.IsEqual(issuer) && sc.Subject.IsEqual(host):
			hostLink, hosts = sc, hosts+1
		case sc.Issuer.IsEqual(host) && sc.Subject.IsEqual(app):
			appLink, apps = sc, apps+1
		default:
			t.Errorf("a contract %v → %v names the request %v; want the host link and the app link alone", sc.Issuer, sc.Subject, requestID)
		}
		return true
	})
	if hosts != 1 || apps != 1 {
		t.Fatalf("the set holds %d host links and %d app links of %v; want one each", hosts, apps, requestID)
	}
	return hostLink, appLink
}

// issuersTo returns the distinct issuers of the contracts in store whose
// subject is subject.
func issuersTo(store *swarmstate.Store, subject *astral.Identity) []*astral.Identity {
	seen := map[string]*astral.Identity{}
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if sc, ok := obj.(*auth.SignedContract); ok && !sc.IsNil() && sc.Subject.IsEqual(subject) {
			seen[sc.Issuer.String()] = sc.Issuer
		}
		return true
	})
	return slices.Collect(maps.Values(seen))
}

// subjectsFrom returns the subjects of the contracts in store that issuer
// issued, one per contract, memberships excluded.
func subjectsFrom(store *swarmstate.Store, issuer *astral.Identity) (subjects []*astral.Identity) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		if sc, ok := obj.(*auth.SignedContract); ok && !sc.IsNil() && sc.Issuer.IsEqual(issuer) && !user.IsMembership(sc.Contract) {
			subjects = append(subjects, sc.Subject)
		}
		return true
	})
	return subjects
}
