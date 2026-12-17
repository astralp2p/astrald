package kcp

import (
	"bytes"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"

	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/api/kcp"
)

var _ exonetmod.Unpacker = &Module{}

func (mod *Module) Unpack(network string, data []byte) (exonetapi.Endpoint, error) {
	switch network {
	case "kcp":
	default:
		return nil, exonetmod.ErrUnsupportedNetwork
	}
	return Unpack(data)
}

func Unpack(buf []byte) (e *kcp.Endpoint, err error) {
	e = &kcp.Endpoint{}
	_, err = e.ReadFrom(bytes.NewReader(buf))
	return
}
