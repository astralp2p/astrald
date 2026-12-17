package tcp

import (
	"errors"
	"fmt"
	tcpmod "github.com/astralp2p/astrald/mod/tcp"
	"strings"

	tcpapi "github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/resources"
)

type Loader struct{}

func (Loader) Load(node astral.Node, assets assets.Assets, l *log.Logger) (core.Module, error) {
	mod := &Module{
		node:   node,
		log:    l,
		config: defaultConfig(),
	}

	if err := assets.LoadYAML(tcpmod.ModuleName, &mod.config); err != nil && !errors.Is(err, resources.ErrNotFound) {
		return nil, err
	}

	mod.router.AddStructPrefix(mod, "Op")

	for _, addr := range mod.config.Endpoints {
		addr, _ = strings.CutPrefix(addr, fmt.Sprintf("%s:", tcpmod.ModuleName))

		endpoint, err := tcpapi.ParseEndpoint(addr)
		if err != nil {
			mod.log.Errorv(0, "tcp module/Load invalid endpoint: %v", addr)
			continue
		}

		mod.configEndpoints = append(mod.configEndpoints, endpoint)
	}

	return mod, nil
}

func init() {
	if err := core.RegisterModule(tcpmod.ModuleName, Loader{}); err != nil {
		panic(err)
	}
}
