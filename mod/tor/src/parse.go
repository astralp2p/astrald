package tor

import (
	"encoding/base32"
	"errors"
	"fmt"
	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/api/tor"
	"github.com/astralp2p/astral-go/astral"
	exonetmod "github.com/astralp2p/astrald/mod/exonet"
	"strconv"
	"strings"
)

const onionSuffix = ".ONION"

var _ exonetmod.Parser = &Module{}

func (mod *Module) Parse(network string, address string) (exonetapi.Endpoint, error) {
	return Parse(address)
}

// Parse parses a string representation of a Tor address (both v2 and v3 are supported)
func Parse(s string) (*tor.Endpoint, error) {
	var (
		err      error
		port     = defaultListenPort
		hostPort = strings.SplitN(s, ":", 2)
	)

	if len(hostPort) > 1 {
		port, err = strconv.Atoi(hostPort[1])
		if err != nil {
			return nil, fmt.Errorf("invalid address: %w", err)
		}
		if port < 0 || port > 65535 {
			return nil, fmt.Errorf("invalid address: port %d out of range", port)
		}
	}

	var b32data = strings.TrimSuffix(strings.ToUpper(hostPort[0]), onionSuffix)

	bytes, err := base32.StdEncoding.DecodeString(b32data)
	if err != nil {
		return nil, fmt.Errorf("invalid address: %w", err)
	}

	if len(bytes) != tor.DigestSize {
		return nil, errors.New("invalid length")
	}

	e := &tor.Endpoint{
		Digest: bytes,
		Port:   astral.Uint16(port),
	}

	return e, nil
}
