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
