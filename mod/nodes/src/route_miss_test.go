package nodes

import (
	"testing"

	"github.com/astralp2p/astral-go/astral"
)

// A query whose q.Extra lists no relay, to a target with no link: a link is
// retrieved to the target once and, when that fails, the query answers at
// once and nothing reaches the linked sibling. An app this node holds no relay
// contract for is a missing route; a node identity this node holds an
// endpoint for is unavailable, since a later attempt may link to it.
func TestRouteMissWithoutRelayFailsFast(t *testing.T) {
	for _, tc := range []struct {
		name     string
		endpoint bool
		assert   func(t *testing.T, err error)
	}{
		{"an app without a relay contract", false, assertRouteNotFound},
		{"a node with a stored endpoint", true, func(t *testing.T, err error) {
			assertRejectedWith(t, err, astral.CodeUnavailable)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRoutingFixture(t)
			target, sibling := astral.GenerateIdentity(), astral.GenerateIdentity()
			if tc.endpoint {
				if err := f.mod.db.AddEndpoint(target, "tcp", "203.0.113.7:1791", nil); err != nil {
					t.Fatalf("add endpoint: %v", err)
				}
			}
			router := &hostRouter{}
			f.link(t, sibling, router)
			retrieval := f.probe(0)

			ctx, cancel := f.callerCtx()
			defer cancel()
			r := f.routeVia(ctx, target)

			tc.assert(t, r.err)
			if r.took >= relaysFirstBudget {
				t.Fatalf("the miss took %v; want under %v", r.took, relaysFirstBudget)
			}
			if got := retrieval.retrieved(); len(got) != 1 || !got[0].IsEqual(target) {
				t.Fatalf("links were retrieved to %v; want the target once", got)
			}
			if got := router.received(); len(got) != 0 {
				t.Fatalf("the linked sibling routed %v; want nothing", got)
			}
		})
	}
}
