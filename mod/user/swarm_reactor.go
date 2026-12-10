package user

import (
	"errors"

	"github.com/astralp2p/astral-go/astral"
)

// SwarmView is the read side of SwarmState that a SwarmReactor reads.
//
// why Expelled: an entry whose actor is expelled stays in the set and is not
// acted on, and a reactor outside mod/user checks that through the view.
type SwarmView interface {
	// Each calls fn for every entry in insertion order until fn returns false.
	Each(fn func(id *astral.ObjectID, obj astral.Object) bool)
	// Get returns the entry with the ID if the set holds it.
	Get(id *astral.ObjectID) (astral.Object, bool)
	// Expelled reports whether the set holds an expulsion of id that the
	// swarm's user issued. On a node with no user, it reports every id.
	Expelled(id *astral.Identity) bool
}

// SwarmReactor is one rule that writes to SwarmState on its own. React reads
// the view and returns the entries this node should add; the module adds
// them, and adds the entries returned with an error too. React runs at start,
// after every change and at the FiledAt of a request filed in the future, so
// it reads the whole view and never relies on the change that woke it.
//
// note: React never writes to the set, and a side effect beyond the returned
// entries is keyed by request ID, so a repeated pass does nothing.
type SwarmReactor interface {
	React(ctx *astral.Context, v SwarmView) ([]astral.Object, error)
}

// ReactOn returns a SwarmReactor that calls fn once for each entry of type T
// in the view, in insertion order. It returns the entries of every call and
// the errors of the calls joined; an error stops no other call.
func ReactOn[T astral.Object](fn func(ctx *astral.Context, v SwarmView, entry T) ([]astral.Object, error)) SwarmReactor {
	return entryReactor[T](fn)
}

type entryReactor[T astral.Object] func(ctx *astral.Context, v SwarmView, entry T) ([]astral.Object, error)

func (fn entryReactor[T]) React(ctx *astral.Context, v SwarmView) ([]astral.Object, error) {
	var out []astral.Object
	var errs []error
	v.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		entry, ok := obj.(T)
		if !ok {
			return true
		}
		objs, err := fn(ctx, v, entry)
		out = append(out, objs...)
		if err != nil {
			errs = append(errs, err)
		}
		return true
	})
	return out, errors.Join(errs...)
}
