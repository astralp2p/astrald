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

// Func authorizes T with p, a predicate over T or over any Authorizable. For an action it answers only for the caller.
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
	if !ok {
		return false
	}
	if _, role := any(*new(T)).(auth.Role); !role && HopsBelow(ctx) > 0 {
		return false
	}
	return f(ctx, t)
}

func (typedFunc[T]) ActionType() string {
	t := reflect.TypeOf((*T)(nil)).Elem()
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return reflect.New(t).Interface().(auth.Authorizable).ObjectType()
}

// Delegable authorizes T with p for the caller and for the issuer of a contract, at any hop.
// note: every actor p accepts can lend T by contract, and T counts as its own when it approves a request.
func Delegable[T auth.Authorizable](p func(*astral.Context, auth.Authorizable) bool) TypedHandler {
	return delegableFunc[T](p)
}

type delegableFunc[T auth.Authorizable] func(*astral.Context, auth.Authorizable) bool

func (f delegableFunc[T]) Authorize(ctx *astral.Context, action auth.Authorizable) bool {
	t, ok := action.(T)
	return ok && f(ctx, t)
}

func (delegableFunc[T]) ActionType() string { return typedFunc[T](nil).ActionType() }
