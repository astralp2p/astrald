package kcp

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

// connectOps is the Connect surface in mod/kcp: the ops the NAT link strategy
// of a sibling calls on this node as itself.
func connectOps() []adminNetworkOp {
	return []adminNetworkOp{
		{"kcp.new_ephemeral_listener", func(m *Module) any { return m.OpNewEphemeralListener }, "?port=40000"},
		{"kcp.close_ephemeral_listener", func(m *Module) any { return m.OpCloseEphemeralListener }, "?port=40000"},
		{"kcp.set_endpoint_local_port", func(m *Module) any { return m.OpSetEndpointLocalPort }, "?endpoint=192.0.2.1:40000&local_port=40001"},
		{"kcp.remove_endpoint_local_port", func(m *Module) any { return m.OpRemoveEndpointLocalPort }, "?endpoint=192.0.2.1:40000"},
	}
}

// TestConnectRefusesCallerWithoutPermits pins the action each sibling op
// checks: it asks Connect before it acts and rejects when the answer is no.
//
// note: the module is a bare struct. An op that reached past its check would
// accept the query, open a UDP socket, or change a port mapping.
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

			if n := len(mod.GetEndpointsMappings()); n != 0 {
				t.Fatalf("left %d endpoint mappings behind; want none", n)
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
