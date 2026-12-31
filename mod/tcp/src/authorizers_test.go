package tcp

import (
	"slices"
	"strings"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	tcpapi "github.com/astralp2p/astral-go/api/tcp"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// identityNode is an astral.Node that only answers Identity.
type identityNode struct {
	astral.Node
	id *astral.Identity
}

func (n *identityNode) Identity() *astral.Identity { return n.id }

type opRow struct {
	name   string
	op     func(*Module) any
	args   string
	action authapi.Authorizable
}

var opRows = []opRow{
	{"tcp.new_ephemeral_listener", func(m *Module) any { return m.OpNewEphemeralListener }, "?port=40000", &tcpapi.ManageListenerAction{}},
	{"tcp.close_ephemeral_listener", func(m *Module) any { return m.OpCloseEphemeralListener }, "?port=40000", &tcpapi.ManageListenerAction{}},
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
			if n := mod.ephemeralListeners.Len(); n != 0 {
				t.Fatalf("left %d ephemeral listeners open; want none", n)
			}
			requireAsked(t, authority, caller, row.action)
		})
	}
}

func TestOpAdmitsAuthorizedCaller(t *testing.T) {
	caller := astral.GenerateIdentity()
	authority := &recordingAuth{verdict: true}
	mod := &Module{Deps: Deps{Auth: authority}}
	w := newRecordingWriter()

	if err := route(t, mod.OpCloseEphemeralListener, caller, "tcp.close_ephemeral_listener?port=40000", w); err != nil {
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
	requireAsked(t, authority, caller, &tcpapi.ManageListenerAction{})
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
	{"manage_listener", func(a *astral.Identity) authapi.Authorizable {
		return &tcpapi.ManageListenerAction{Check: authapi.NewCheck(a)}
	}, byNode},
}

// TestAuthorizersPassTheRolesTheTableNames holds that a member reaches only the connectivity actions, a manager adds the
// reads, the node passes all, and a stranger and the anonymous caller pass none.
func TestAuthorizersPassTheRolesTheTableNames(t *testing.T) {
	node, manager, member := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	roles := &swarmRoles{members: []*astral.Identity{node, member}, managers: []*astral.Identity{manager}}
	mod := &Module{node: &identityNode{id: node}}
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
