package nat

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

// connectOps is the Connect surface in mod/nat: the ops a sibling calls on
// this node as itself.
//
// note: nat.node_consume_hole checks Connect on its responder path only (no
// identity); the initiator path stays in adminNetworkOps.
func connectOps() []adminNetworkOp {
	return []adminNetworkOp{
		{"nat.node_punch", func(m *Module) any { return m.OpNodePunch }, ""},
		{"nat.node_consume_hole", func(m *Module) any { return m.OpNodeConsumeHole }, "?pair=7c1a93b50f2e4d18"},
		{"nat.reflect_udp", func(m *Module) any { return m.OpReflectUDP }, ""},
	}
}

// TestConnectRefusesCallerWithoutPermits pins the action each sibling op
// checks: it asks Connect before it acts and rejects when the answer is no.
//
// note: the module is a bare struct with no hole pool, directory, or settings.
// An op that reached past its check would panic on a nil field.
func TestConnectRefusesCallerWithoutPermits(t *testing.T) {
	caller := astral.GenerateIdentity()

	for _, op := range connectOps() {
		t.Run(op.name, func(t *testing.T) {
			authority := &recordingAuth{verdict: false}
			mod := &Module{Deps: Deps{Auth: authority}}
			w := newRecordingWriter()

			err := route(t, op.op(mod), caller, op.name+op.args, w)

			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}

			requireConnectAsked(t, authority, caller)
		})
	}
}

// requireConnectAsked asserts exactly one Connect question, naming the caller
// as the actor.
func requireConnectAsked(t *testing.T, authority *recordingAuth, caller *astral.Identity) {
	t.Helper()

	actions := authority.recorded()
	if len(actions) != 1 {
		t.Fatalf("made %d authorization calls; want exactly 1", len(actions))
	}

	action, ok := actions[0].(*nodes.ConnectAction)
	if !ok {
		t.Fatalf("named %q; want %q", actions[0].ObjectType(), (&nodes.ConnectAction{}).ObjectType())
	}

	if !action.Actor().IsEqual(caller) {
		t.Fatalf("named actor %v; want the caller %v", action.Actor(), caller)
	}
}
