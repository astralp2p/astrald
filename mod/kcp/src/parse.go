package kcp

import (
	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/api/kcp"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
)

func (mod *Module) Parse(network string, address string) (exonetapi.Endpoint, error) {
	switch network {
	case "kcp":
	default:
		return nil, exonetmod.ErrUnsupportedNetwork
	}

	return kcp.ParseEndpoint(address)
}
