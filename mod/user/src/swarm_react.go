package user

import (
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/sig"
	"github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// addEntryFunc adds an entry to SwarmState; swarmstate.Store.Add in a node.
type addEntryFunc func(ctx *astral.Context, obj astral.Object) (*astral.ObjectID, error)

// windowFunc returns the FiledAt and the Timeout of the request obj, and
// false when obj is not a request; swarmstate.Store.Window in a node.
type windowFunc func(obj astral.Object) (filedAt, timeout time.Time, ok bool)

// swarmReactors runs the attached reactors in one goroutine: one pass at
// start, one after each poke, and one at the FiledAt of a request that was
// in the future at the last pass.
//
// why level-triggered: a reactor reads the whole view on every pass, so a
// lost, repeated or early poke does no harm and a restart finishes from the
// set alone.
// why the pass at FiledAt: AnswerAs refuses a request filed in the future,
// as one from a filer whose clock runs ahead is, and no add marks the time
// it becomes answerable.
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
// waits for a poke or the next FiledAt in view that window reads, until ctx
// ends.
func (r *swarmReactors) run(ctx *astral.Context, view user.SwarmView, window windowFunc, add addEntryFunc) {
	for {
		r.pass(ctx, view, add)
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-nextFiledAt(view, window, time.Now()):
		}
	}
}

// nextFiledAt returns a channel that receives at the earliest FiledAt after
// now of a request in view, as window reads it, or nil, which never receives,
// when view holds none.
//
// note: the timer of a wait that a poke ends is never stopped; since Go 1.23
// an unreferenced timer is collected before it fires.
func nextFiledAt(view user.SwarmView, window windowFunc, now time.Time) <-chan time.Time {
	var next time.Time
	view.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		filedAt, _, ok := window(obj)
		if ok && filedAt.After(now) && (next.IsZero() || filedAt.Before(next)) {
			next = filedAt
		}
		return true
	})
	if next.IsZero() {
		return nil
	}
	return time.After(next.Sub(now))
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
//
// why swarmUser is a func: a claim changes the user while the reactor loop
// keeps its view.
type swarmView struct {
	swarmstate.View
	swarmUser func() *astral.Identity
}

// Expelled reports whether the swarm's user expelled id. With no user, it
// reports every id.
//
// why every id: a node with no user is in no swarm, and nobody is in it.
// note: leaveSwarm leaves an expelled node with no user, and a reactor such
// as MintApp acts locally, with no admission step to stop it.
func (v swarmView) Expelled(id *astral.Identity) bool {
	swarmUser := v.swarmUser()
	if swarmUser.IsZero() {
		return true
	}
	return swarmstate.Expelled(v.View, swarmUser, id)
}

// AddSwarmReactor attaches r under name to the reactor loop.
func (mod *Module) AddSwarmReactor(name string, r user.SwarmReactor) {
	mod.reactors.attach(name, r)
}

// runSwarmReactors runs the reactor loop over SwarmState until ctx ends. Its
// first pass covers the entries loaded from disk.
//
// why the hook here: an entry added before the hook is in the first pass.
// why the members reactor here: it emits member events against the set Run
// recorded, so it attaches after the record.
func (mod *Module) runSwarmReactors(ctx *astral.Context) {
	mod.reactors.attach("members", membersReactor{mod})
	mod.swarmState.OnAdded(func(*astral.ObjectID, astral.Object) { mod.reactors.poke() })
	mod.reactors.run(ctx, swarmView{mod.swarmState, mod.Identity}, mod.swarmState.Window, mod.swarmState.Add)
}
