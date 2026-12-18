package user_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	dirClient "github.com/astralp2p/astral-go/api/dir/client"
	"github.com/astralp2p/astral-go/api/objects"
	objectsClient "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
)

// aliasMapOn asks target's dir.alias_map, an op that asks ListAliasesAction, as from itself,
// through from's links.
func aliasMapOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	_, err := dirClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity())).AliasMap(ctx)
	return err
}

// blueprintsOn asks target's objects.blueprints, an op that asks ReadBlueprintAction, as from
// itself, through from's links.
func blueprintsOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	_, err := objectsClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity())).Blueprints(ctx)
	return err
}

// repositoriesOn asks target's objects.repositories, an op that asks ListRepositoriesAction, as from
// itself, through from's links.
func repositoriesOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	_, err := objectsClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity())).Repositories(ctx)
	return err
}

// vfsOn asks target's op, a vfs op that takes a path and answers an entry or an ack, on
// target's own VFS at path, as from itself, through from's links. It returns the error the op
// sends, or nil.
func vfsOn(from, target *nodetest.Node, op, path string) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := core.NewClientAs(from.Node, from.Identity()).WithTarget(target.Identity())
	ch, err := client.QueryChannel(ctx, op, query.Args{"vfs": target.Identity(), "path": path})
	if err != nil {
		return err
	}
	defer ch.Close()
	return ch.Switch(
		func(*vfs.Entry) error { return channel.ErrBreak },
		channel.ExpectAck,
		channel.PassErrors,
		channel.FailOnEOF(),
		channel.WithContext(ctx),
	)
}

// probeService is the service discoverOn asks about.
const probeService = "probe"

// discoverOn asks target's auth module what services.discover asks for from's discovery of
// probeService on target. It returns auth.ErrNotPermitted on a refusal, as the probes that call
// an op do.
//
// note: nodetest runs no services module, so no node answers services.discover.
func discoverOn(from, target *nodetest.Node) error {
	action := &services.DiscoverServiceAction{Check: auth.NewCheck(from.Identity()), Service: probeService, NodeID: target.Identity()}
	if !authOf(target).Authorize(astral.NewContext(nil), action) {
		return auth.ErrNotPermitted
	}
	return nil
}

// readObjectOn asks target's auth module whether from reads an object it holds no other right to.
func readObjectOn(from, target *nodetest.Node) error {
	action := &objects.ReadObjectAction{Check: auth.NewCheck(from.Identity()), ObjectID: &astral.ObjectID{Size: 1}}
	if !authOf(target).Authorize(astral.NewContext(nil), action) {
		return auth.ErrNotPermitted
	}
	return nil
}

// infoOn asks target's user.info, an op that checks SeeSwarm on a claimed node, as from itself,
// through from's links.
func infoOn(from, target *nodetest.Node) error {
	ctx, cancel := netContext()
	defer cancel()
	_, err := userOn(from, target, from.Identity()).Info(ctx)
	return err
}

// chainProbes asks one op or action per action of privilegedLink that a chain-root role backs.
var chainProbes = map[string]func(from, target *nodetest.Node) error{
	"vfs.stat": func(from, target *nodetest.Node) error {
		return vfsOn(from, target, vfs.MethodStat, "/")
	},
	"objects.read": readObjectOn,
}

// roleProbes asks one op per action a role backs for the caller alone, and the answer of a manager
// and a member as themselves. services.discover is one: the manager role is no chain root.
var roleProbes = map[string]struct {
	probe           func(from, target *nodetest.Node) error
	manager, member bool
}{
	"nodes.links":          {linksOn, true, false},
	"dir.alias_map":        {aliasMapOn, true, false},
	"objects.blueprints":   {blueprintsOn, true, true},
	"objects.repositories": {repositoriesOn, false, false},
	"user.info":            {infoOn, true, true},
	"services.discover":    {discoverOn, true, false},
}

// privilegedLink is a contract from issuer to subject for VFS read of the VFS of vfsID, object
// reads and searches, and the discovery of probeService, each delegable delegation hops further.
//
// why it panics: its callers pass it to indexSigned with no error at hand; an error is a
// broken fixture.
func privilegedLink(issuer, subject, vfsID *astral.Identity, delegation uint8) *auth.Contract {
	vfses, scope := astral.NewBundle(), astral.NewBundle()
	if err := vfses.Append(vfsID); err != nil {
		panic(err)
	}
	rule := &services.DiscoveryRule{Services: []astral.String8{probeService}}
	if err := scope.Append(&services.DiscoveryScope{Rules: []*services.DiscoveryRule{rule}}); err != nil {
		panic(err)
	}
	c := &auth.Contract{Issuer: issuer, Subject: subject, ExpiresAt: astral.Time(time.Now().Add(time.Hour))}
	for action, constraints := range map[string]*astral.Bundle{
		vfs.ReadAction{}.ObjectType():                 vfses,
		objects.ReadObjectAction{}.ObjectType():       nil,
		objects.SearchObjectAction{}.ObjectType():     nil,
		services.DiscoverServiceAction{}.ObjectType(): scope,
	} {
		c.Clauses = append(c.Clauses, &auth.Clause{
			Type:        astral.String8(action),
			Constraints: constraints,
			Delegation:  astral.Uint8(delegation),
		})
	}
	return c
}

// TestPrivilegedLinkRootsAChainBetweenRealNodes: on a, a sibling p that the user made a manager
// passes every chain probe as itself, and a sibling m that the user made a Member passes none.
// A node app that holds a contract from m for those actions is refused them on a, a third node to
// that link. Once p signs m a delegable contract for the same actions, app passes them through
// the chain p→m→app, rooted in the trusted member role the manager role answers for. The
// role-backed ops answer p and m as themselves by their roles alone, and app never, since their
// roles root no chain.
//
// note: the VFS ops act on a's own VFS, which mod/user creates at start.
func TestPrivilegedLinkRootsAChainBetweenRealNodes(t *testing.T) {
	a := nodetest.Run(t, connectConfig)
	p, m, app := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	// why the swarm state: a indexes a contract p or m issued only once that
	// sibling's membership is in a's set.
	for sibling, powers := range map[*nodetest.Node][]string{p: {managerRole}, m: nil} {
		sibling.AddEndpoint(a)
		membership, err := user.NewMembership(userID, sibling.Identity(), nil, astral.Time(time.Now().Add(time.Hour)), powers...)
		if err != nil {
			t.Fatalf("new membership: %v", err)
		}
		storeSigned(t, membership, a, sibling, a)
	}
	app.AddEndpoint(a)

	for op, probe := range chainProbes {
		if err := probe(p, a); err != nil {
			t.Errorf("%v for the manager p on a: %v; want an answer", op, err)
		}
		if err := probe(m, a); !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("%v for the Member m on a: %v; want %v", op, err, auth.ErrNotPermitted)
		}
	}
	for op, c := range roleProbes {
		for who, holder := range map[*nodetest.Node]bool{p: c.manager, m: c.member} {
			if err := c.probe(who, a); (err == nil) != holder {
				t.Errorf("%v for %v on a: %v; want an answer %v", op, who.Identity(), err, holder)
			}
		}
	}

	indexSigned(t, privilegedLink(m.Identity(), app.Identity(), a.Identity(), 0), m, app, a)
	for op, probe := range chainProbes {
		if err := probe(app, a); !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("%v for app with m's contract alone on a: %v; want %v", op, err, auth.ErrNotPermitted)
		}
	}

	indexSigned(t, privilegedLink(p.Identity(), m.Identity(), a.Identity(), 1), p, m, a)
	for op, probe := range chainProbes {
		if err := probe(app, a); err != nil {
			t.Errorf("%v for app through p→m→app on a: %v; want an answer", op, err)
		}
	}
	for op, c := range roleProbes {
		if err := c.probe(app, a); !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("%v for app through p→m→app on a: %v; want %v", op, err, auth.ErrNotPermitted)
		}
	}
}

// chainRootedActions holds the actions a manager hands on along a contract chain through the
// trusted member role and a Member does not, each asked of actor on node as the ops on node ask it.
func chainRootedActions(actor, node *astral.Identity) []auth.Authorizable {
	return []auth.Authorizable{
		&vfs.ReadAction{Check: auth.NewCheck(actor), VFSID: node},
		&objects.ReadObjectAction{Check: auth.NewCheck(actor), ObjectID: &astral.ObjectID{Size: 1}},
		&objects.SearchObjectAction{Check: auth.NewCheck(actor), ObjectID: &astral.ObjectID{Size: 1}},
	}
}

// TestManagerPromotionRootsTheChainRootedActions is the completeness check of chainRootedActions:
// on a, the subject s of a contract from a sibling p is refused each action while p is a Member,
// and holds each once a U→p promotion contract makes p a manager. Discovery, which the manager
// role backs for p alone, s never holds.
func TestManagerPromotionRootsTheChainRootedActions(t *testing.T) {
	a, p, s := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	ctx := astral.NewContext(nil)

	membership, err := user.NewMembership(userID, p.Identity(), nil, astral.Time(time.Now().Add(time.Hour)))
	if err != nil {
		t.Fatalf("new membership: %v", err)
	}
	storeSigned(t, membership, a, p, a)
	// why after the membership: a indexes a contract p issued only once p's membership is in
	// a's swarm state.
	indexSigned(t, privilegedLink(p.Identity(), s.Identity(), a.Identity(), 0), p, s, a)
	discover := &services.DiscoverServiceAction{Check: auth.NewCheck(s.Identity()), Service: probeService, NodeID: a.Identity()}
	for _, power := range []bool{false, true} {
		if power {
			// why a second contract: the user gives p the power after its Membership.
			promotion := &auth.Contract{
				Issuer:    userID,
				Subject:   p.Identity(),
				Clauses:   []*auth.Clause{{Type: astral.String8(managerRole)}},
				ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
			}
			storeSigned(t, promotion, a, p, a)
		}
		for _, action := range chainRootedActions(s.Identity(), a.Identity()) {
			if got := authOf(a).Authorize(ctx, action); got != power {
				t.Errorf("%v for s through a contract of p on a, p holding the manager role %v: authorized %v; want %v", action.ObjectType(), power, got, power)
			}
		}
		if authOf(a).Authorize(ctx, discover) {
			t.Errorf("discovery for s through a contract of p on a, p holding the manager role %v", power)
		}
	}
}
