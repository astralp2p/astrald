package auth

import (
	"reflect"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// ByRole authorizes A for an actor that holds role R and every limit accepts; a nil limit refuses. For an action it
// answers above the caller only when R is marked ChainRoot().
func ByRole[R auth.Role, A auth.Authorizable](limits ...func(*astral.Context, A) bool) TypedHandler {
	return &byRole[R, A]{limits: limits}
}

type byRole[R auth.Role, A auth.Authorizable] struct {
	auth   Module
	limits []func(*astral.Context, A) bool
}

// note: the auth module calls Bind when it adds the handler.
func (h *byRole[R, A]) Bind(mod Module) { h.auth = mod }

func (h *byRole[R, A]) ActionType() string { return typedFunc[A](nil).ActionType() }

func (h *byRole[R, A]) Authorize(ctx *astral.Context, x auth.Authorizable) bool {
	a, ok := x.(A)
	if !ok {
		return false
	}
	_, role := any(*new(A)).(auth.Role)
	_, root := any(*new(R)).(interface{ ChainRoot() })
	if !role && !root && HopsBelow(ctx) > 0 {
		return false
	}
	for _, limit := range h.limits {
		if limit == nil || !limit(ctx, a) {
			return false
		}
	}

	r := reflect.New(reflect.TypeFor[R]().Elem()).Interface().(R)
	r.SetActor(a.Actor())
	r.SetFor(a)
	return h.auth.Authorize(ctx, r)
}
