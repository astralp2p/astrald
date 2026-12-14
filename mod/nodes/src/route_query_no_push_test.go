package nodes

import (
	"sync/atomic"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
)

// countingObjects is the objects module of a node: it counts the pushes.
type countingObjects struct {
	objectsmod.Module
	pushes atomic.Int32
}

func (o *countingObjects) Push(*astral.Context, *astral.Identity, astral.Object) error {
	o.pushes.Add(1)
	return nil
}

// A query of a local app, whose caller is not the node, goes out over a link to
// the target and through a linked relay, and the node pushes no object first:
// the host holds the app's hosted_app contract through SwarmState or refuses the
// query.
func TestAnAppQueryRoutesWithNoPush(t *testing.T) {
	for _, tc := range []struct {
		name   string
		relays bool
	}{
		{"over a link to the target", false},
		{"through a relay", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRoutingFixture(t)
			objects := &countingObjects{}
			f.mod.Objects = objects
			app, target, relay := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
			host, relays := target, []*astral.Identity(nil)
			if tc.relays {
				host, relays = relay, []*astral.Identity{relay}
			}
			router := &hostRouter{reply: "hello"}
			f.link(t, host, router).mod.Auth = &recordingAuth{verdict: true}

			ctx, cancel := f.callerCtx()
			defer cancel()
			r := f.routeFrom(ctx, app, target, relays...)

			if r.err != nil || r.answer != "hello" {
				t.Fatalf("the query answered (%q, %v); want the host's answer", r.answer, r.err)
			}
			if routed := router.received(); len(routed) != 1 || !routed[0].caller.IsEqual(app) {
				t.Fatalf("the host routed %v; want one query of the app", routed)
			}
			if n := objects.pushes.Load(); n != 0 {
				t.Fatalf("the node pushed %d objects; want none", n)
			}
		})
	}
}
