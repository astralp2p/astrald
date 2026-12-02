package mcp

import (
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
)

// note: activityReportDownNode refuses every query routed to it, as a node whose
// route to the target is down does, and counts the queries.
type activityReportDownNode struct {
	stubNode
	routed atomic.Uint64
}

func (n *activityReportDownNode) RouteQuery(*astral.Context, *astral.InFlightQuery, io.WriteCloser) (io.WriteCloser, error) {
	n.routed.Add(1)
	return nil, errors.New("down")
}

// note: activityReportModule is the module as the reporter sees it: an activity
// target and path, a directory that knows only the alias "telepathy", and node.
func activityReportModule(node astral.Node, target string) *Module {
	mod := &Module{
		ctx:    astral.NewContext(nil).WithIdentity(astral.GenerateIdentity()).IncludeZone(astral.ZoneNetwork),
		node:   node,
		log:    testLogger(),
		config: defaultConfig,
	}
	mod.Dir = &stubDir{aliases: map[string]*astral.Identity{"telepathy": astral.GenerateIdentity()}}
	mod.activityTarget = target
	mod.activityPath = "agents.seen"
	return mod
}

// note: activityReportInFlight answers whether the reporter holds a report in flight
// for id.
func activityReportInFlight(r *activityReporter, id *astral.Identity) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inFlight[id.String()]
}

// note: a target the directory cannot resolve routes nothing, and the claim on the
// identity is released.
func TestActivityReporterReportUnknownTargetReleasesTheClaim(t *testing.T) {
	node := newActivityNode(false)
	r := newActivityReporter(activityReportModule(node, "ghost"))
	id := astral.GenerateIdentity()

	if !r.due(id) {
		t.Fatal("a first report was not due")
	}
	r.report(id)

	if got := node.count(); got != 0 {
		t.Fatalf("%v reports routed to an unknown target, want 0", got)
	}
	if activityReportInFlight(r, id) {
		t.Fatal("the report is still in flight after it returned")
	}
}

// note: a route that fails ends the report without a retry: the claim is released,
// the interval still holds the identity back, and the identity is due again
// once the interval has passed.
func TestActivityReporterReportRouteFailureReleasesTheClaim(t *testing.T) {
	node := &activityReportDownNode{}
	r := newActivityReporter(activityReportModule(node, "telepathy"))
	clock := &testClock{at: time.Now()}
	r.now = clock.now
	id := astral.GenerateIdentity()

	if !r.due(id) {
		t.Fatal("a first report was not due")
	}
	r.report(id)

	if got := node.routed.Load(); got != 1 {
		t.Fatalf("%v queries routed, want 1", got)
	}
	if activityReportInFlight(r, id) {
		t.Fatal("the report is still in flight after it returned")
	}
	if r.due(id) {
		t.Fatal("a failed report was due again within the interval")
	}

	clock.advance(defaultConfig.ActivityInterval)
	if !r.due(id) {
		t.Fatal("the identity was not due once the interval had passed")
	}
}
