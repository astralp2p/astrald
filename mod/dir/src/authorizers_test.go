package dir

import (
	"slices"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	dirapi "github.com/astralp2p/astral-go/api/dir"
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

func TestAuthorizersAreTheDirRows(t *testing.T) {
	var got []string
	for _, h := range (&Module{}).Authorizers() {
		got = append(got, h.ActionType())
	}
	list, filters, set := dirapi.ListAliasesAction{}.ObjectType(), dirapi.ApplyFiltersAction{}.ObjectType(), dirapi.SetAliasAction{}.ObjectType()
	if want := []string{list, list, filters, filters, set}; !slices.Equal(got, want) {
		t.Fatalf("Authorizers asks %q; want %q", got, want)
	}
}

func TestManagerReadsAliasesAndFiltersButSetsNoAlias(t *testing.T) {
	node, manager, stranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := &Module{node: fakeNode{id: node}}
	authority := newRoleAuthority(manager, mod.Authorizers()...)
	ctx := astral.NewContext(nil)

	for _, c := range []struct {
		name                   string
		actor                  *astral.Identity
		aliases, filters, sets bool
	}{
		{"node", node, true, true, true},
		{"manager", manager, true, true, false},
		{"stranger", stranger, false, false, false},
		{"anyone", astral.Anyone, false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			check := authapi.NewCheck(c.actor)
			if got := authority.Authorize(ctx, &dirapi.ListAliasesAction{Check: check}); got != c.aliases {
				t.Errorf("dir.list_aliases = %v; want %v", got, c.aliases)
			}
			if got := authority.Authorize(ctx, &dirapi.ApplyFiltersAction{Check: check}); got != c.filters {
				t.Errorf("dir.apply_filters = %v; want %v", got, c.filters)
			}
			if got := authority.Authorize(ctx, &dirapi.SetAliasAction{Check: check}); got != c.sets {
				t.Errorf("dir.set_alias = %v; want %v", got, c.sets)
			}
		})
	}
}
