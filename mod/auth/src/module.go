package auth

import (
	"sync"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astral-go/sig"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/resources"
)

var _ authmod.Module = &Module{}

type Module struct {
	Deps
	config   Config
	node     astral.Node
	log      *log.Logger
	assets   resources.Resources
	db       *DB
	router   routing.OpRouter
	handlers sig.Map[string, []authmod.Handler]
	indexMu  sync.Mutex

	onIndexedMu sync.Mutex
	onIndexed   []func(*authapi.SignedContract)
	admittersMu sync.Mutex
	admitters   []func(*authapi.SignedContract) error
	vetoesMu    sync.Mutex
	vetoes      []func(*astral.Identity) bool

	// note: handlersMu serializes the read-modify-write of handlers in Add, so no registration is lost.
	handlersMu sync.RWMutex

	// note: the external authorizers of an action type and actor, keyed by externalKey. externalMu serializes the
	// read-modify-write of a list; a stored list never changes.
	external   sig.Map[string, []*ExternalAuthorizer]
	externalMu sync.Mutex

	// note: authorizers persists the assignments at /mod/auth/authorizers and feeds external. saved is the set as this
	// module last wrote or restored it, guarded by authorizersMu; a stored list never changes.
	// why not read back through authorizers: the tree reports a write to its value later, so the value can still hold an
	// older set when the next one is built from it.
	authorizers   tree.Value[*authmod.AuthorizerAssignments]
	saved         []*authapi.AuthorizerAssignment
	authorizersMu sync.Mutex

	// note: configured holds the auth.yaml assignments, written to the tree on every start.
	configured []*authapi.AuthorizerAssignment
}

func (mod *Module) Router() astral.Router {
	return &mod.router
}

func (mod *Module) String() string {
	return authmod.ModuleName
}

func (mod *Module) Run(ctx *astral.Context) error {
	go mod.indexer(ctx)
	<-ctx.Done()
	return nil
}

func (mod *Module) Add(handlers ...authmod.TypedHandler) {
	mod.handlersMu.Lock()
	defer mod.handlersMu.Unlock()

	for _, h := range handlers {
		if b, ok := h.(interface{ Bind(authmod.Module) }); ok {
			b.Bind(mod)
		}
		t := h.ActionType()
		old, _ := mod.handlers.Get(t)
		mod.handlers.Replace(t, append(old, h))
	}
}

// why: a ByRole handler re-enters Authorize, so callers run the handlers without holding the lock.
func (mod *Module) get(actionType string) []authmod.Handler {
	mod.handlersMu.RLock()
	defer mod.handlersMu.RUnlock()

	h, _ := mod.handlers.Get(actionType)
	return h
}
