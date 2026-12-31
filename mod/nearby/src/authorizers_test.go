package nearby

import (
	"slices"
	"strings"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	nearbyapi "github.com/astralp2p/astral-go/api/nearby"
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
	{"nearby.list", func(m *Module) any { return m.OpList }, "", &nearbyapi.SeeNearbyAction{}},
	{"nearby.broadcast", func(m *Module) any { return m.OpBroadcast }, "", &nearbyapi.BroadcastAction{}},
	{"nearby.scan", func(m *Module) any { return m.OpScan }, "", &nearbyapi.BroadcastAction{}},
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
	mod := &Module{Deps: Deps{Auth: authority}, now: time.Now}
	w := newRecordingWriter()

	if err := route(t, mod.OpList, caller, "nearby.list", w); err != nil {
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
	requireAsked(t, authority, caller, &nearbyapi.SeeNearbyAction{})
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
	{"see_nearby", func(a *astral.Identity) authapi.Authorizable {
		return &nearbyapi.SeeNearbyAction{Check: authapi.NewCheck(a)}
	}, byNode | byManager},
	{"broadcast", func(a *astral.Identity) authapi.Authorizable {
		return &nearbyapi.BroadcastAction{Check: authapi.NewCheck(a)}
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

// TestAuthorizedScanSendsOneScanOnEverySubnet holds that nearby.scan, asked as BroadcastAction, answers ack after one scan.
func TestAuthorizedScanSendsOneScanOnEverySubnet(t *testing.T) {
	caller := astral.GenerateIdentity()
	authority := &recordingAuth{verdict: true}
	h := newHarness(t, nil)
	h.mod.Auth = authority
	w := newRecordingWriter()

	if err := route(t, h.mod.OpScan, caller, "nearby.scan", w); err != nil {
		t.Fatalf("refused an authorized caller: %v", err)
	}
	if got := w.answers(t); len(got) != 1 || got[0].ObjectType() != (&astral.Ack{}).ObjectType() {
		t.Fatalf("answered %v; want ack", got)
	}

	pushed, subnetted := h.ether.recorded()
	if len(pushed) != 1 || len(subnetted) != 0 {
		t.Fatalf("sent %d broadcasts and %d subnet broadcasts; want one scan", len(pushed), len(subnetted))
	}
	if _, ok := pushed[0].(*nearbyapi.ScanMessage); !ok {
		t.Fatalf("sent %v; want a scan", pushed[0].ObjectType())
	}

	requireAsked(t, authority, caller, &nearbyapi.BroadcastAction{})
}
