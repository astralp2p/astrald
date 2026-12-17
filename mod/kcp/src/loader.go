package kcp

import (
	"errors"
	"fmt"
	kcpmod "github.com/astralp2p/astrald/mod/kcp"
	"strings"

	kcpapi "github.com/astralp2p/astral-go/api/kcp"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/resources"
)

type Loader struct{}

// Load constructs the Module, merges YAML config over defaults, and registers
// the "Op"-prefixed operation router entries before returning.
func (Loader) Load(node astral.Node, assets assets.Assets, l *log.Logger) (core.Module, error) {
	mod := &Module{
		node:   node,
		log:    l,
		config: defaultConfig(),
	}

	if err := assets.LoadYAML(kcpmod.ModuleName, &mod.config); err != nil && !errors.Is(err, resources.ErrNotFound) {
		return nil, err
	}

	mod.router.AddStructPrefix(mod, "Op")

	for _, addr := range mod.config.Endpoints {
		addr, _ = strings.CutPrefix(addr, fmt.Sprintf("%s:", kcpmod.ModuleName))

		endpoint, err := kcpapi.ParseEndpoint(addr)
		if err != nil {
			mod.log.Errorv(0, "kcp module/Load invalid endpoint: %v", addr)
			continue
		}

		mod.configEndpoints = append(mod.configEndpoints, endpoint)
	}

	return mod, nil
}

func init() {
	if err := core.RegisterModule(kcpmod.ModuleName, Loader{}); err != nil {
		panic(err)
	}
}
