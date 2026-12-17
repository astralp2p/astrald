package tor

import (
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	"time"

	nodesapi "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/sig"
)

var _ nodesmod.EndpointResolver = &Module{}

// ResolveEndpoints returns the local node's onion endpoint with a ~90-day TTL.
// Returns an empty channel for any identity other than the local node, or when listening is disabled or the onion service is not registered.
func (mod *Module) ResolveEndpoints(ctx *astral.Context, nodeID *astral.Identity) (out <-chan *nodesapi.EndpointWithTTL, err error) {
	out = sig.ArrayToChan([]*nodesapi.EndpointWithTTL{})

	listen := mod.settings.Listen.Get()
	if listen != nil && !*listen {
		return sig.ArrayToChan([]*nodesapi.EndpointWithTTL{}), nil
	}

	switch {
	case !nodeID.IsEqual(mod.node.Identity()):
		return
	case mod.torServer == nil:
		return
	}

	endpoint := mod.torServer.Endpoint()
	if endpoint == nil || endpoint.IsZero() {
		return
	}

	return sig.ArrayToChan([]*nodesapi.EndpointWithTTL{
		nodesapi.NewEndpointWithTTL(endpoint, 3*30*24*time.Hour),
	}), nil
}
