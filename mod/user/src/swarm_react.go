package user

import (
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// addEntryFunc adds an entry to SwarmState; swarmstate.Store.Add in a node.
type addEntryFunc func(ctx *astral.Context, obj astral.Object) (*astral.ObjectID, error)

// swarmReactors runs the attached reactors in one goroutine: one pass at
// start and one after each poke.
//
// why level-triggered: a reactor reads the whole view on every pass, so a
// lost, repeated or early poke does no harm and a restart finishes from the
// set alone.
type swarmReactors struct {
	log  *log.Logger
	wake chan struct{}
	list sig.Map[string, user.SwarmReactor]
}

func newSwarmReactors(l *log.Logger) *swarmReactors {
	return &swarmReactors{log: l, wake: sig.New()}
}

// attach adds sr under name. A name already attached keeps its reactor.
func (r *swarmReactors) attach(name string, sr user.SwarmReactor) {
	if _, ok := r.list.Set(name, sr); !ok {
		r.log.Error("swarm reactor %v is already attached", name)
	}
}

// poke asks for a pass and never blocks. Pokes before the next pass
// coalesce into one.
func (r *swarmReactors) poke() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// run passes every reactor over view, adds their entries with add, and
// waits for a poke, until ctx ends.
func (r *swarmReactors) run(ctx *astral.Context, view user.SwarmView, add addEntryFunc) {
	for {
		r.pass(ctx, view, add)
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
	}
}

// pass runs every reactor once and adds the entries each returns.
//
// note: an added entry pokes the loop again; the next pass returns entries
// the set holds, whose add is a no-op that pokes nothing, and the cycle ends.
func (r *swarmReactors) pass(ctx *astral.Context, view user.SwarmView, add addEntryFunc) {
	for name, sr := range r.list.Clone() {
		r.guard(name, func() {
			out, err := sr.React(ctx, view)
			if err != nil {
				r.log.Error("swarm reactor %v: %v", name, err)
			}
			for _, obj := range out {
				if _, err := add(ctx, obj); err != nil {
					r.log.Error("swarm reactor %v: add an entry: %v", name, err)
				}
			}
		})
	}
}

// guard runs fn and logs a panic in it with the reactor's name.
//
// why the adds run inside: an entry the store cannot encode is the fault of
// the reactor that returned it, and must not stop the loop.
func (r *swarmReactors) guard(name string, fn func()) {
	defer func() {
		if p := recover(); p != nil {
			r.log.Error("swarm reactor %v panicked: %v", name, p)
		}
	}()
	fn()
}

// swarmView is SwarmState as a reactor reads it. It hides the store's Add.
type swarmView struct {
	swarmstate.View
}

func (v swarmView) Expelled(id *astral.Identity) bool {
	return swarmstate.Expelled(v.View, id)
}

// AddSwarmReactor attaches r under name to the reactor loop.
func (mod *Module) AddSwarmReactor(name string, r user.SwarmReactor) {
	mod.reactors.attach(name, r)
}

// runSwarmReactors runs the reactor loop over SwarmState until ctx ends. Its
// first pass covers the entries loaded from disk.
//
// why the hook here: an entry added before the hook is in the first pass.
func (mod *Module) runSwarmReactors(ctx *astral.Context) {
	mod.swarmState.OnAdded(func(*astral.ObjectID, astral.Object) { mod.reactors.poke() })
	mod.reactors.run(ctx, swarmView{mod.swarmState}, mod.swarmState.Add)
}
