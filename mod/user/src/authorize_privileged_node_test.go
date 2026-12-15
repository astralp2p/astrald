package user_test

import (
	"errors"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	dirClient "github.com/astralp2p/astral-go/api/dir/client"
	"github.com/astralp2p/astral-go/api/nodes"
	objectsClient "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
)

// aliasMapOn asks target's dir.alias_map, an op that checks SeeNodeState, as from itself,
// through from's links.
func aliasMapOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	_, err := dirClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity())).AliasMap(ctx)
	return err
}

// blueprintsOn asks target's objects.blueprints, an op that checks UseBlueprints, as from
// itself, through from's links.
func blueprintsOn(from, target *nodetest.Node) error {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	_, err := objectsClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity())).Blueprints(ctx)
	return err
}

// repositoriesOn asks target's objects.repositories, an op that checks SeeObjects, as from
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
		func(*vfsapi.Entry) error { return channel.ErrBreak },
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
	action := &services.ServiceDiscoveryAction{
		Action:  auth.NewAction(from.Identity()),
		Service: probeService,
		NodeID:  target.Identity(),
	}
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

// privilegedProbes holds one op per action of the Privileged row that
// TestPrivilegedLinkRootsAChainBetweenRealNodes pins. A Member that calls them as itself is
// refused each but user.info, the one op it passes, since every member reads the swarm as itself.
var privilegedProbes = map[string]func(from, target *nodetest.Node) error{
	"nodes.links":          linksOn,
	"dir.alias_map":        aliasMapOn,
	"objects.blueprints":   blueprintsOn,
	"objects.repositories": repositoriesOn,
	"vfs.stat": func(from, target *nodetest.Node) error {
		return vfsOn(from, target, vfsapi.MethodStat, "/")
	},
	"vfs.mkdir": func(from, target *nodetest.Node) error {
		return vfsOn(from, target, vfsapi.MethodMkdir, "/probe")
	},
	"services.discover": discoverOn,
	"user.info":         infoOn,
}

// privilegedLink is a contract from issuer to subject that permits AdminNetwork,
// SeeNodeState, UseBlueprints and SeeObjects, VFS read and write of the VFS of vfsID, the
// discovery of probeService, and SeeSwarm, each delegable delegation hops further.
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
		auth.AdminNetworkAction{}.ObjectType():         nil,
		auth.SeeNodeStateAction{}.ObjectType():         nil,
		auth.UseBlueprintsAction{}.ObjectType():        nil,
		auth.SeeObjectsAction{}.ObjectType():           nil,
		vfsapi.ReadAction{}.ObjectType():               vfses,
		vfsapi.WriteAction{}.ObjectType():              vfses,
		services.ServiceDiscoveryAction{}.ObjectType(): scope,
		user.SeeSwarmAction{}.ObjectType():             nil,
	} {
		c.Permits = append(c.Permits, &auth.Permit{
			Action:      astral.String8(action),
			Constraints: constraints,
			Delegation:  astral.Uint8(delegation),
		})
	}
	return c
}

// TestPrivilegedLinkRootsAChainBetweenRealNodes: on a, a sibling p that the user made
// Privileged calls every op of privilegedProbes as itself, and a sibling m that the user made a
// Member is refused each but user.info, since every member reads the swarm as itself. A node app
// that holds a contract from m for the actions of those ops is refused them on a, a third node
// to that link. Once p signs m a delegable contract for the same actions, app calls every op
// through the chain p→m→app, so the right comes from the Privileged link.
//
// note: the VFS ops act on a's own VFS, which mod/user creates at start.
func TestPrivilegedLinkRootsAChainBetweenRealNodes(t *testing.T) {
	a := nodetest.Run(t, connectConfig)
	p, m, app := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	// why the swarm state: a indexes a contract p or m issued only once that
	// sibling's membership is in a's set.
	for sibling, powers := range map[*nodetest.Node][]string{p: {manageSwarmAction}, m: nil} {
		sibling.AddEndpoint(a)
		membership, err := user.NewMembership(userID, sibling.Identity(), nil, astral.Time(time.Now().Add(time.Hour)), powers...)
		if err != nil {
			t.Fatalf("new membership: %v", err)
		}
		storeSigned(t, membership, a, sibling, a)
	}
	app.AddEndpoint(a)

	for op, probe := range privilegedProbes {
		if err := probe(p, a); err != nil {
			t.Errorf("%v for the Privileged p on a: %v; want an answer", op, err)
		}
		err := probe(m, a)
		if op == "user.info" {
			// why: every member reads the swarm as itself (AuthorizeMemberSeeSwarm).
			if err != nil {
				t.Errorf("%v for the Member m on a: %v; want an answer", op, err)
			}
		} else if !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("%v for the Member m on a: %v; want %v", op, err, auth.ErrNotPermitted)
		}
	}

	indexSigned(t, privilegedLink(m.Identity(), app.Identity(), a.Identity(), 0), m, app, a)
	for op, probe := range privilegedProbes {
		if err := probe(app, a); !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("%v for app with m's contract alone on a: %v; want %v", op, err, auth.ErrNotPermitted)
		}
	}

	indexSigned(t, privilegedLink(p.Identity(), m.Identity(), a.Identity(), 1), p, m, a)
	for op, probe := range privilegedProbes {
		if err := probe(app, a); err != nil {
			t.Errorf("%v for app through p→m→app on a: %v; want an answer", op, err)
		}
	}
}

// phase3Actions holds the nine actions that a Privileged node hands on along a contract chain
// once phase 3 of the authorizers ticket is in, each asked of actor on node as the ops on node
// ask it.
//
// note: ConnectAction has no permit of its own in privilegedLink. A caller holds it wherever it
// holds AdminNetwork (AuthorizeConnectAsNetworkAdmin).
func phase3Actions(actor, node *astral.Identity) []auth.ActionObject {
	return []auth.ActionObject{
		&auth.AdminNetworkAction{Action: auth.NewAction(actor)},
		&nodes.ConnectAction{Action: auth.NewAction(actor)},
		&auth.SeeNodeStateAction{Action: auth.NewAction(actor)},
		&auth.UseBlueprintsAction{Action: auth.NewAction(actor)},
		&auth.SeeObjectsAction{Action: auth.NewAction(actor)},
		&vfsapi.ReadAction{Action: auth.NewAction(actor), VFSID: node},
		&vfsapi.WriteAction{Action: auth.NewAction(actor), VFSID: node},
		&services.ServiceDiscoveryAction{Action: auth.NewAction(actor), Service: probeService, NodeID: node},
		&user.SeeSwarmAction{Action: auth.NewAction(actor)},
	}
}

// TestPhase3ActionsHavePrivilegedHandlers is the completeness check of phase 3 of the
// authorizers ticket: for each of its nine actions, a booted node registers a handler that
// admits a Privileged node at a chain link. On a, the subject s of a contract from a sibling p
// is refused each action while p is a Member, and holds each once the user also makes p
// Privileged.
//
// why a booted node: LoadDependencies registers the handlers, so an action whose Privileged
// handler is missing there, or registered NodeLocal, fails here.
func TestPhase3ActionsHavePrivilegedHandlers(t *testing.T) {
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
	for _, power := range []bool{false, true} {
		if power {
			// why a second contract: the user gives p the power after its Membership.
			promotion := &auth.Contract{
				Issuer:    userID,
				Subject:   p.Identity(),
				Permits:   []*auth.Permit{{Action: astral.String8(manageSwarmAction)}},
				ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
			}
			storeSigned(t, promotion, a, p, a)
		}
		for _, action := range phase3Actions(s.Identity(), a.Identity()) {
			if got := authOf(a).Authorize(ctx, action); got != power {
				t.Errorf("%v for s through a contract of p on a, p holding ManageSwarmAction %v: authorized %v; want %v", action.ObjectType(), power, got, power)
			}
		}
	}
}
