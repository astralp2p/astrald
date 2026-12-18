package auth

import (
	"github.com/astralp2p/astral-go/api/auth"
	"reflect"

	"github.com/astralp2p/astral-go/astral"
)

// Handler authorizes a typed action object.
// The action object carries the actor identity — no separate identity argument.
type Handler interface {
	Authorize(*astral.Context, auth.Authorizable) bool
}

// TypedHandler is a Handler that also knows its action ObjectType string.
type TypedHandler interface {
	Handler
	ActionType() string
}

// Func authorizes action T with p, a predicate over T or over any Authorizable.
func Func[T auth.Authorizable, P func(*astral.Context, T) bool | func(*astral.Context, auth.Authorizable) bool](p P) TypedHandler {
	if f, ok := any(p).(func(*astral.Context, T) bool); ok {
		return typedFunc[T](f)
	}
	f := any(p).(func(*astral.Context, auth.Authorizable) bool)
	return typedFunc[T](func(ctx *astral.Context, a T) bool { return f(ctx, a) })
}

type typedFunc[T auth.Authorizable] func(*astral.Context, T) bool

func (f typedFunc[T]) Authorize(ctx *astral.Context, action auth.Authorizable) bool {
	t, ok := action.(T)
	return ok && f(ctx, t)
}

func (typedFunc[T]) ActionType() string {
	t := reflect.TypeOf((*T)(nil)).Elem()
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return reflect.New(t).Interface().(auth.Authorizable).ObjectType()
}

// NodeLocal marks a handler whose authority answers for this node alone, so
// that Authorize consults it for the caller and never for a contract's issuer.
//
// why: a node-local record is not portable evidence — no other node reads it —
// so the identity holding one has nothing to hand on. Reaching such a handler
// from a chain link would let its holder extend the record a hop by issuing a
// contract for the same action.
func NodeLocal(h TypedHandler) TypedHandler {
	return nodeLocal{h}
}

type nodeLocal struct{ TypedHandler }

func (nodeLocal) NodeLocal() {}

// ChainIssuer marks a handler whose authority answers for a contract's issuer
// alone, so that Authorize consults it at a chain link and never for the
// caller. It is the inverse of NodeLocal.
//
// why: an identity can hold authority that is safe to hand on and unsafe to
// use. This node's own identity is one: it issues the node→app contract of a
// registration, and a local caller carrying no identity is promoted to it
// (core/router.go). A clause for this node that also answered for the caller
// would admit every such caller.
func ChainIssuer(h TypedHandler) TypedHandler {
	return chainIssuer{h}
}

type chainIssuer struct{ TypedHandler }

func (chainIssuer) ChainIssuer() {}
