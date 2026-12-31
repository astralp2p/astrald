package auth

import (
	"context"

	"github.com/astralp2p/astral-go/astral"
)

// queryOriginKey is the context key of the query origin mark.
type queryOriginKey struct{}

// WithQueryOrigin returns a copy of ctx marked with origin, the origin of the
// query an op serves (routing.IncomingQuery.Origin). An authorizer reads the
// mark with IsLocalQuery.
//
// note: the mark is a context value of the node process. It is never sent on
// the wire, so an app or another node cannot set it.
// note: ctx.Detach() drops the mark, because it rebuilds the context from
// identity, filters and zone. An op marks the context it was handed, which
// routing.Op has detached already.
func WithQueryOrigin(ctx *astral.Context, origin string) *astral.Context {
	marked := ctx.WithFilters(ctx.Filters()...)
	marked.Context = context.WithValue(marked.Context, queryOriginKey{}, origin)
	return marked
}

// IsLocalQuery reports whether ctx carries the mark of a query that originates
// on this node: an empty origin or astral.OriginLocal. An unmarked context is
// not a local query.
//
// why an unmarked context is refused: a caller that marks no origin, such as
// an internal caller, must not pass a rule that a local query passes.
func IsLocalQuery(ctx *astral.Context) bool {
	origin, marked := ctx.Value(queryOriginKey{}).(string)
	return marked && (origin == "" || origin == astral.OriginLocal)
}

type hopsBelowKey struct{}

// WithHopsBelow returns a copy of ctx that carries the chain links between the actor a handler is asked about and the
// caller.
func WithHopsBelow(ctx *astral.Context, hops int) *astral.Context {
	marked := ctx.WithFilters(ctx.Filters()...)
	marked.Context = context.WithValue(marked.Context, hopsBelowKey{}, hops)
	return marked
}

// HopsBelow returns the chain links between the actor a handler is asked about and the caller; 0 is the caller.
func HopsBelow(ctx *astral.Context) int {
	hops, _ := ctx.Value(hopsBelowKey{}).(int)
	return hops
}

type withoutExternalKey struct{}

// WithoutExternal returns a copy of ctx under which no external authority is asked, neither by the walk it is passed to
// nor by a walk a handler of that one starts.
func WithoutExternal(ctx *astral.Context) *astral.Context {
	marked := ctx.WithFilters(ctx.Filters()...)
	marked.Context = context.WithValue(marked.Context, withoutExternalKey{}, true)
	return marked
}

// AsksExternal reports whether a walk under ctx may ask an external authority.
func AsksExternal(ctx *astral.Context) bool {
	return ctx.Value(withoutExternalKey{}) == nil
}
