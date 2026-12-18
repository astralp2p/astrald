package services

import (
	"io"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/services"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/services/src/coordinator"
)

// testNode is an astral.Node that only answers Identity.
type testNode struct {
	astral.Node
	id *astral.Identity
}

func (n *testNode) Identity() *astral.Identity { return n.id }

// advertiseModule holds the auth dependency and the two fields the advertise op
// reaches past its guard: the node's identity and the coordinator. Every other
// field stays the zero value.
func advertiseModule(authority *recordingAuth) *Module {
	return &Module{
		Deps:  Deps{Auth: authority, Apphost: &swarmApps{}, User: &swarmUser{}},
		node:  &testNode{id: astral.GenerateIdentity()},
		coord: coordinator.New(coordinator.DefaultConfig()),
	}
}

// nopTransport is a transport that delivers nothing.
type nopTransport struct{}

func (nopTransport) Send(*services.Ask) error { return nil }
func (nopTransport) Close()                   {}

// owned reports whether a live binding holds (id, name): a registration of the
// same pair is refused exactly then.
func owned(mod *Module, id *astral.Identity, name string) bool {
	src, err := mod.coord.Register(id, []string{name}, true, nopTransport{})
	if err != nil {
		return true
	}
	src.Close()
	return false
}

// advertiseOp is one row of the AdvertiseServiceAction surface in mod/services: the op, a
// query that binds its arguments, and whether it bound the caller.
type advertiseOp struct {
	name      string
	op        func(*Module) any
	args      string
	installed func(*Module, *astral.Identity) bool
}

func advertiseOps() []advertiseOp {
	return []advertiseOp{
		{
			name:      "services.advertise",
			op:        func(m *Module) any { return m.OpAdvertise },
			args:      "?services=contacts",
			installed: func(m *Module, id *astral.Identity) bool { return owned(m, id, "contacts") },
		},
	}
}

// routeFromNetwork is route for a query that arrived over a link.
func routeFromNetwork(t *testing.T, fn any, caller *astral.Identity, queryString string, w io.WriteCloser) error {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	q := astral.Launch(query.New(caller, caller, queryString, nil))
	q.Extra.Set("origin", astral.OriginNetwork)

	_, err = op.RouteQuery(ctx, q, w)
	return err
}

// TestAdvertiseRefusesCallerWithoutClauses: every hosting op asks the action for each named service before it
// acts, and rejects when the answer is no.
func TestAdvertiseRefusesCallerWithoutClauses(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range advertiseOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := advertiseModule(authority)
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			actions := authority.recorded()
			if len(actions) != 1 {
				t.Fatalf("%s made %d authorization calls; want exactly 1", op.name, len(actions))
			}

			action, ok := actions[0].(*services.AdvertiseServiceAction)
			if !ok {
				t.Fatalf("%s named %q; want %q", op.name, actions[0].ObjectType(), services.AdvertiseServiceAction{}.ObjectType())
			}

			if !action.Actor().IsEqual(caller) || action.Service != "contacts" {
				t.Fatalf("%s named actor %v for %q; want the caller %v for contacts", op.name, action.Actor(), action.Service, caller)
			}

			if op.installed(mod, caller) {
				t.Fatalf("%s bound a refused caller", op.name)
			}
		})
	}
}

// TestAdvertiseKeepsTheNetworkOriginRefusal: a network caller is rejected before any authorization is asked,
// so no grant or contract lets a remote identity advertise on this node.
func TestAdvertiseKeepsTheNetworkOriginRefusal(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range advertiseOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: true}
			mod := advertiseModule(authority)
			w := newRecordingWriter()

			err := routeFromNetwork(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			if n := len(authority.recorded()); n != 0 {
				t.Fatalf("%s made %d authorization calls for a network caller; want none", op.name, n)
			}

			if op.installed(mod, caller) {
				t.Fatalf("%s bound a network caller", op.name)
			}
		})
	}
}

// TestAdvertisementStandsUntilTheSessionCloses covers the granted
// path: the binding names the caller as its provider, and closing the caller's
// end of the channel releases it.
func TestAdvertisementStandsUntilTheSessionCloses(t *testing.T) {
	authority := &recordingAuth{verdict: true}
	mod := advertiseModule(authority)
	caller := astral.GenerateIdentity()
	w := newRecordingWriter()

	op, err := routing.NewOp(mod.OpAdvertise)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	conn, err := op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, "services.advertise?services=contacts", nil)), w)
	if err != nil {
		t.Fatalf("services.advertise refused an authorized caller: %v", err)
	}

	for w.written() == 0 {
		if ctx.Err() != nil {
			t.Fatal("services.advertise sent no ack to an authorized caller")
		}
		time.Sleep(time.Millisecond)
	}

	if !owned(mod, caller, "contacts") {
		t.Fatal("services.advertise acked without binding the caller as the provider")
	}

	if err := conn.Close(); err != nil {
		t.Fatalf("close the caller's end: %v", err)
	}

	// why: the caller's end closing precedes the op's deferred release of the
	// binding; wait for the release itself.
	for owned(mod, caller, "contacts") {
		if ctx.Err() != nil {
			t.Fatal("closing the session left the binding standing")
		}
		time.Sleep(time.Millisecond)
	}
}
