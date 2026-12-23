package vfs

import (
	"errors"
	"fmt"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/assets"
	vfsmod "github.com/astralp2p/astrald/mod/vfs"
	"github.com/astralp2p/astrald/resources"
)

type Loader struct{}

// Load reads the config, migrates the tables, registers the Op-prefixed methods of the module as operations,
// makes every VFS whose root ObjectID is cleared pending for the background compute, creates the default VFS of the
// node, and names the node its evaluator (OpAuthorize).
func (Loader) Load(node astral.Node, assets assets.Assets, log *log.Logger) (core.Module, error) {
	mod := &Module{
		config:   defaultConfig,
		node:     node,
		identity: node.Identity(),
		log:      log,
	}

	if err := assets.LoadYAML(vfsmod.ModuleName, &mod.config); err != nil && !errors.Is(err, resources.ErrNotFound) {
		return nil, err
	}

	mod.config.checkDirectoryValues(log)
	mod.config.checkWatchValues(log)

	if err := mod.router.AddStructPrefix(mod, "Op"); err != nil {
		return nil, err
	}

	mod.db = &DB{assets.Database()}

	if err := mod.db.migrate(); err != nil {
		return nil, err
	}

	mod.setupDirectories(systemClock{})

	if err := mod.seedPending(); err != nil {
		return nil, err
	}

	// why in Load: every module loads before any module runs (core/modules.go), so the node's VFS exists when
	// the modules that keep state in it start; mod/user keeps SwarmState there.
	// why a failure stops the load: a node without its own VFS would run its modules against a VFS that is not
	// there.
	if err := mod.CreateVFS(mod.identity, vfsapi.DefaultName); err != nil {
		return nil, fmt.Errorf("create the vfs of the node: %w", err)
	}

	endpoint := evaluatorPrefix + mod.identity.String() + ":" + vfsapi.MethodAuthorize
	if err := mod.SetEvaluator(mod.identity, endpoint); err != nil {
		return nil, fmt.Errorf("set the evaluator of the node: %w", err)
	}

	return mod, nil
}

func init() {
	if err := core.RegisterModule(vfsmod.ModuleName, Loader{}); err != nil {
		panic(err)
	}
}
