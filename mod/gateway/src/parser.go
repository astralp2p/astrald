package gateway

import (
	"errors"
	"fmt"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	"strings"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/api/gateway"
)

var _ exonetmod.Parser = &Module{}

// Parse decodes a "gatewayID:targetID" address string into a gateway Endpoint.
// Returns an error if either identity is unresolvable, resolves to the zero identity, or if gatewayID equals targetID.
func (mod *Module) Parse(network string, address string) (exonetapi.Endpoint, error) {
	if network != NetworkName {
		return nil, exonetmod.ErrUnsupportedNetwork
	}

	var ids = strings.SplitN(address, ":", 2)
	if len(ids) != 2 {
		return nil, fmt.Errorf("invalid endpoint: %s", address)
	}

	var err error
	var endpoint gateway.Endpoint

	endpoint.GatewayID, err = mod.Dir.ResolveIdentity(ids[0])
	if err != nil {
		return nil, err
	}
	endpoint.TargetID, err = mod.Dir.ResolveIdentity(ids[1])
	if err != nil {
		return nil, err
	}

	// why: "" and "anyone" resolve to the zero identity (mod/dir/src/module.go:58),
	// which names no node — both gateway ops refuse it for this same value
	// (op_node_connect.go:35, op_node_route.go:24).
	if endpoint.GatewayID.IsZero() || endpoint.TargetID.IsZero() {
		return nil, errors.New("invalid endpoint")
	}

	if endpoint.GatewayID.IsEqual(endpoint.TargetID) {
		return nil, errors.New("invalid endpoint")
	}

	return &endpoint, nil
}
