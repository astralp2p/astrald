package gateway

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// note: node_connect answers an error_message for a target it cannot reserve,
// and reserves nothing.
func TestOpNodeConnectRefusesUnusableTargets(t *testing.T) {
	unregistered := astral.GenerateIdentity()

	tests := []struct {
		name     string
		identity string
		want     string
	}{
		{"unknown name", "nobody", "unknown identity: nobody"},
		{"zero identity", "anyone", "missing identity"},
		{"unregistered target", unregistered.String(), "target not reachable"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newUseGatewayFixture(t, true, &recordingAuth{verdict: true})
			w := newRecordingWriter()

			if err := route(t, f.mod.OpNodeConnect, astral.GenerateIdentity(), "gateway.node_connect?identity="+tt.identity, w); err != nil {
				t.Fatalf("gateway.node_connect refused an authorized caller: %v", err)
			}
			if got := w.refusal(t); got != tt.want {
				t.Fatalf("gateway.node_connect answered %q; want %q", got, tt.want)
			}
			if n := len(f.mod.connectors.Clone()); n != 0 {
				t.Fatalf("gateway.node_connect allocated %d connectors; want none", n)
			}
			if f.claimed() {
				t.Fatal("gateway.node_connect reserved the registered node's idle conn")
			}
		})
	}
}
