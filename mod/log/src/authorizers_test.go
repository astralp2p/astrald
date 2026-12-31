package log

import (
	"slices"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	logapi "github.com/astralp2p/astral-go/api/log"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type fakeNode struct {
	astral.Node
	id *astral.Identity
}

func (n fakeNode) Identity() *astral.Identity { return n.id }

// roleAuthority answers Authorize from handlers, with the manager role held by manager alone.
type roleAuthority struct {
	authmod.Module
	handlers []authmod.TypedHandler
}

func newRoleAuthority(manager *astral.Identity, handlers ...authmod.TypedHandler) *roleAuthority {
	a := &roleAuthority{handlers: append(handlers, authmod.Func[*user.SwarmManagerRole](
		func(_ *astral.Context, r *user.SwarmManagerRole) bool { return r.Actor().IsEqual(manager) },
	))}
	for _, h := range a.handlers {
		if b, ok := h.(interface{ Bind(authmod.Module) }); ok {
			b.Bind(a)
		}
	}
	return a
}

func (a *roleAuthority) Authorize(ctx *astral.Context, object astral.Object) bool {
	x, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	return slices.ContainsFunc(a.handlers, func(h authmod.TypedHandler) bool {
		return h.ActionType() == x.ObjectType() && h.Authorize(ctx, x)
	})
}

func TestAuthorizersAreTheLogRows(t *testing.T) {
	var got []string
	for _, h := range (&Module{}).Authorizers() {
		got = append(got, h.ActionType())
	}
	listen := logapi.ListenAction{}.ObjectType()
	if want := []string{listen, listen}; !slices.Equal(got, want) {
		t.Fatalf("Authorizers asks %q; want %q", got, want)
	}
}

func TestNodeAndManagerListenToTheLog(t *testing.T) {
	node, manager, stranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := &Module{node: fakeNode{id: node}}
	authority := newRoleAuthority(manager, mod.Authorizers()...)

	for actor, want := range map[*astral.Identity]bool{node: true, manager: true, stranger: false, astral.Anyone: false} {
		if got := authority.Authorize(astral.NewContext(nil), &logapi.ListenAction{Check: authapi.NewCheck(actor)}); got != want {
			t.Errorf("log.listen for %v = %v; want %v", actor, got, want)
		}
	}
}
