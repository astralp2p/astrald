package indexing

import (
	"context"
	treemod "github.com/astralp2p/astrald/mod/tree"
	"sync"

	treeapi "github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/indexing"
	"github.com/astralp2p/astrald/mod/objects"
	"github.com/astralp2p/astrald/resources"
)

var _ indexing.Module = &Module{}

type Deps struct {
	Auth    auth.Module
	Objects objects.Module
	Tree    treemod.Module
}

type Module struct {
	Deps
	config   Config
	node     astral.Node
	log      *log.Logger
	assets   resources.Resources
	router   routing.OpRouter
	db       *DB
	ctx      *astral.Context
	repos    treeapi.Node
	indexers treeapi.Node

	syncing sig.Map[string, context.CancelFunc]

	notifyMu sync.Mutex
	notify   chan struct{}
}

func (mod *Module) Run(ctx *astral.Context) error {
	mod.ctx = ctx

	sub, err := mod.repos.Sub(ctx)
	if err != nil {
		return err
	}

	for repoName := range sub {
		err = mod.startRepoSync(repoName)
		if err != nil {
			mod.log.Logv(1, "error starting repo sync: %v", err)
		}
	}

	<-ctx.Done()
	return nil
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

func (mod *Module) String() string {
	return indexing.ModuleName
}
