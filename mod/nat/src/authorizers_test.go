package nat

import (
	"slices"
	"strings"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	natapi "github.com/astralp2p/astral-go/api/nat"
	"github.com/astralp2p/astral-go/api/tree"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opRow struct {
	name   string
	op     func(*Module) any
	args   string
	action authapi.Authorizable
}

var opRows = []opRow{
	{"nat.list_holes", func(m *Module) any { return m.OpListHoles }, "", &natapi.SeeHolesAction{}},
	{"nat.punch", func(m *Module) any { return m.OpPunch }, "?identity=anything", &natapi.PunchAction{}},
	{"nat.set_enabled", func(m *Module) any { return m.OpSetEnabled }, "?arg=true", &natapi.ConfigureNatAction{}},
	{"nat.node_punch", func(m *Module) any { return m.OpNodePunch }, "", &natapi.TraverseAction{}},
	{"nat.reflect_udp", func(m *Module) any { return m.OpReflectUDP }, "", &natapi.TraverseAction{}},
	{"nat.node_consume_hole/initiator", func(m *Module) any { return m.OpNodeConsumeHole }, "?pair=7c1a93b50f2e4d18&identity=anything", &natapi.PunchAction{}},
	{"nat.node_consume_hole/responder", func(m *Module) any { return m.OpNodeConsumeHole }, "?pair=7c1a93b50f2e4d18", &natapi.TraverseAction{}},
}

func TestOpsAskTheirActionAndRefuse(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, row := range opRows {
		t.Run(row.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority}}
			w := newRecordingWriter()
			opName, _, _ := strings.Cut(row.name, "/")

			if err := route(t, row.op(mod), caller, opName+row.args, w); err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), authapi.ErrNotPermitted.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}
			requireAsked(t, authority, caller, row.action)
		})
	}
}

func TestOpAdmitsAuthorizedCaller(t *testing.T) {
	caller := astral.GenerateIdentity()
	authority := &recordingAuth{verdict: true}
	mod := &Module{Deps: Deps{Auth: authority}}
	mod.settings.Enabled = &tree.Value[*astral.Bool]{}
	w := newRecordingWriter()

	if err := route(t, mod.OpSetEnabled, caller, "nat.set_enabled?arg=true", w); err != nil {
		t.Fatalf("refused an authorized caller: %v", err)
	}
	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the caller's connection")
	}
	if w.written() == 0 {
		t.Fatal("wrote nothing to an authorized caller")
	}
	if v := mod.settings.Enabled.Get(); v == nil || !bool(*v) {
		t.Fatalf("stored %v; want the enabled setting true", v)
	}
	requireAsked(t, authority, caller, &natapi.ConfigureNatAction{})
}

func requireAsked(t *testing.T, authority *recordingAuth, caller *astral.Identity, want authapi.Authorizable) {
	t.Helper()

	actions := authority.recorded()
	if len(actions) != 1 {
		t.Fatalf("made %d authorization calls; want exactly 1", len(actions))
	}
	if actions[0].ObjectType() != want.ObjectType() {
		t.Fatalf("asked %q; want %q", actions[0].ObjectType(), want.ObjectType())
	}
	if !actions[0].Actor().IsEqual(caller) {
		t.Fatalf("named actor %v; want the caller %v", actions[0].Actor(), caller)
	}
}

// swarmRoles answers the swarm roles from fixed sets, as mod/user does on a claimed node: a manager is also a member.
type swarmRoles struct {
	authmod.Module
	members, managers []*astral.Identity
}

func (s *swarmRoles) Authorize(_ *astral.Context, object astral.Object) bool {
	a, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	switch a.(type) {
	case *user.SwarmManagerRole:
		return slices.ContainsFunc(s.managers, a.Actor().IsEqual)
	case *user.SwarmMemberRole:
		return slices.ContainsFunc(s.members, a.Actor().IsEqual) || slices.ContainsFunc(s.managers, a.Actor().IsEqual)
	}
	return false
}

const (
	byNode = 1 << iota
	byManager
	byMember
)

type authorizerRow struct {
	name string
	of   func(actor *astral.Identity) authapi.Authorizable
	by   int
}

var authorizerRows = []authorizerRow{
	{"traverse", func(a *astral.Identity) authapi.Authorizable {
		return &natapi.TraverseAction{Check: authapi.NewCheck(a)}
	}, byNode | byManager | byMember},
	{"punch", func(a *astral.Identity) authapi.Authorizable {
		return &natapi.PunchAction{Check: authapi.NewCheck(a)}
	}, byNode},
	{"see_holes", func(a *astral.Identity) authapi.Authorizable {
		return &natapi.SeeHolesAction{Check: authapi.NewCheck(a)}
	}, byNode | byManager},
	{"configure_nat", func(a *astral.Identity) authapi.Authorizable {
		return &natapi.ConfigureNatAction{Check: authapi.NewCheck(a)}
	}, byNode},
}

// TestAuthorizersPassTheRolesTheTableNames holds that a member reaches only the connectivity actions, a manager adds the
// reads, the node passes all, and a stranger and the anonymous caller pass none.
func TestAuthorizersPassTheRolesTheTableNames(t *testing.T) {
	node, manager, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	roles := &swarmRoles{members: []*astral.Identity{node, member}, managers: []*astral.Identity{manager}}
	mod := &Module{Deps: Deps{Auth: roles}, node: &identityNode{id: node}}
	handlers := mod.Authorizers()
	for _, h := range handlers {
		if b, ok := h.(interface{ Bind(authmod.Module) }); ok {
			b.Bind(roles)
		}
	}
	holds := func(a authapi.Authorizable) bool {
		return slices.ContainsFunc(handlers, func(h authmod.TypedHandler) bool {
			return h.ActionType() == a.ObjectType() && h.Authorize(astral.NewContext(nil), a)
		})
	}
	actors := map[int]*astral.Identity{byNode: node, byManager: manager, byMember: member, 0: astral.GenerateIdentity()}

	for _, row := range authorizerRows {
		t.Run(row.name, func(t *testing.T) {
			for by, actor := range actors {
				if got, want := holds(row.of(actor)), row.by&by != 0 && by != 0; got != want {
					t.Errorf("actor class %b: passes %v; want %v", by, got, want)
				}
			}
			if holds(row.of(astral.Anyone)) {
				t.Error("the anonymous caller passes")
			}
		})
	}
}

// TestMemberRowsAnswerOnlyForARoleHolder holds that the member row asks the swarm member role once, for the actor, and passes only a holder.
func TestMemberRowsAnswerOnlyForARoleHolder(t *testing.T) {
	member, stranger := astral.GenerateIdentity(), astral.GenerateIdentity()
	roles := &asked{swarmRoles: swarmRoles{members: []*astral.Identity{member}}}
	mod := &Module{Deps: Deps{Auth: roles}, node: &identityNode{id: astral.GenerateIdentity()}}
	of := func(a *astral.Identity) authapi.Authorizable {
		return &natapi.TraverseAction{Check: authapi.NewCheck(a)}
	}

	var handlers []authmod.TypedHandler
	for _, h := range mod.Authorizers() {
		if h.ActionType() == of(member).ObjectType() {
			handlers = append(handlers, h)
		}
	}
	if len(handlers) != 1 {
		t.Fatalf("%s: %d handlers registered; want exactly one", of(member).ObjectType(), len(handlers))
	}
	handler := handlers[0]
	handler.(interface{ Bind(authmod.Module) }).Bind(roles)
	ctx := astral.NewContext(nil)

	for actor, want := range map[*astral.Identity]bool{member: true, stranger: false, astral.Anyone: false} {
		roles.roles = nil
		if got := handler.Authorize(ctx, of(actor)); got != want {
			t.Errorf("actor %v passes %v; want %v", actor, got, want)
		}
		if len(roles.roles) != 1 || !roles.roles[0].IsEqual(actor) {
			t.Errorf("asked the roles of %v; want exactly the actor %v", roles.roles, actor)
		}
	}
}

// asked records the actors whose swarm member role the handler asked for.
type asked struct {
	swarmRoles
	roles []*astral.Identity
}

func (s *asked) Authorize(ctx *astral.Context, object astral.Object) bool {
	a, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	if _, ok := a.(*user.SwarmMemberRole); ok {
		s.roles = append(s.roles, a.Actor())
	}
	return s.swarmRoles.Authorize(ctx, a)
}
