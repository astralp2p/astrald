package apphost

import (
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// hostRelays is the host_relays reactor: once per user, the first pass at
// which this node is a member of that user's swarm, it returns the hosted_app
// contracts in force this node issued that the view lacks. A pass at start
// and the pass a claim pokes are such passes.
//
// why the auth index: it is the only registry of the contracts this node
// issued to its apps and mailboxes; they reach SwarmState only through Add
// (operator, 2026-12-14).
// why once per user: an app registered on a node that is a member is added at
// once (addToSwarm); this pass covers the apps registered before the claim
// and an add a crash or a refusal missed.
// why only once this node is a member: a hosted_app contract rests on its
// issuer as a member, so before the claim's Membership is in the set every
// add answers NotYet.
// note: React runs on the reactor loop alone, so doneFor needs no lock.
type hostRelays struct {
	mod *Module
	// doneFor is the user the last pass that read the index ran for.
	doneFor *astral.Identity
}

func (r *hostRelays) React(ctx *astral.Context, v usermod.SwarmView) ([]astral.Object, error) {
	mod := r.mod
	self := mod.node.Identity()
	if mod.unclaimed() {
		return nil, nil
	}
	swarmUser := mod.User.Identity()
	if swarmUser.IsEqual(r.doneFor) || !mod.User.IsSwarmMember(self) {
		return nil, nil
	}

	// why ZoneNetwork excluded: the pass reads only this node's index.
	contracts, err := mod.Auth.SignedContracts().
		WithIssuer(self).
		WithAction(&apphost.HostedAppAction{}).
		Find(ctx.ExcludeZone(astral.ZoneNetwork))
	if err != nil {
		return nil, err
	}

	var out []astral.Object
	now := time.Now()
	for _, sc := range contracts {
		if !sc.Issuer.IsEqual(self) || !now.Before(sc.ExpiresAt.Time()) {
			continue
		}
		id, err := astral.ResolveObjectID(sc)
		if err != nil {
			continue
		}
		if _, ok := v.Get(id); !ok {
			out = append(out, sc)
		}
	}
	r.doneFor = swarmUser
	return out, nil
}
