package nodes

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	nodesapi "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

// dbResolverModule returns a module whose exonet parses tcp rows.
func dbResolverModule(t *testing.T) *Module {
	t.Helper()

	mod := moduleAPIModule(t)
	mod.Exonet = &parsingExonet{}
	return mod
}

// drainResolved reads ch until it closes.
func drainResolved(ch <-chan *nodesapi.EndpointWithTTL) (out []*nodesapi.EndpointWithTTL) {
	for e := range ch {
		out = append(out, e)
	}
	return
}

// TestDBResolverAnswersTheLookupError: the underlying sql.DB is closed, so
// ResolveEndpoints answers no channel and the error of the lookup.
func TestDBResolverAnswersTheLookupError(t *testing.T) {
	mod := dbResolverModule(t)
	sqlDB, err := mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close sql.DB: %v", err)
	}

	ch, err := (&DBEndpointResolver{mod: mod}).ResolveEndpoints(mod.ctx, astral.GenerateIdentity())
	if ch != nil || err == nil {
		t.Fatalf("ResolveEndpoints answered (%v, %v); want (nil, an error)", ch, err)
	}
}

// TestDBResolverSkipsRowsTheExonetCannotParse: a tcp row and a kcp row are
// stored and the exonet parses tcp only, so only the tcp endpoint is yielded.
func TestDBResolverSkipsRowsTheExonetCannotParse(t *testing.T) {
	mod := dbResolverModule(t)
	id := astral.GenerateIdentity()
	for _, row := range [][2]string{{"tcp", "192.0.2.1:1"}, {"kcp", "192.0.2.1:2"}} {
		if err := mod.db.AddEndpoint(id, row[0], row[1], nil); err != nil {
			t.Fatalf("seed row: %v", err)
		}
	}

	ch, err := (&DBEndpointResolver{mod: mod}).ResolveEndpoints(mod.ctx, id)
	if err != nil {
		t.Fatalf("ResolveEndpoints: %v", err)
	}

	got := drainResolved(ch)
	if len(got) != 1 || got[0].Endpoint.Network() != "tcp" || got[0].Endpoint.Address() != "192.0.2.1:1" {
		t.Fatalf("yielded %v; want only tcp 192.0.2.1:1", got)
	}
}

// TestDBResolverYieldsNoTTLForARowWithoutExpiry: a row with no expiry is
// yielded with a nil TTL.
func TestDBResolverYieldsNoTTLForARowWithoutExpiry(t *testing.T) {
	mod := dbResolverModule(t)
	id := astral.GenerateIdentity()
	if err := mod.db.AddEndpoint(id, "tcp", "192.0.2.1:1", nil); err != nil {
		t.Fatalf("seed row: %v", err)
	}

	ch, err := (&DBEndpointResolver{mod: mod}).ResolveEndpoints(mod.ctx, id)
	if err != nil {
		t.Fatalf("ResolveEndpoints: %v", err)
	}

	got := drainResolved(ch)
	if len(got) != 1 || got[0].TTL != nil {
		t.Fatalf("yielded %v; want one endpoint with a nil TTL", got)
	}
}

// TestDBResolverYieldsTheTimeLeftOfARowAsTTL: a row that expires in an hour is
// yielded with a TTL of at most an hour, and of more than 59 minutes.
func TestDBResolverYieldsTheTimeLeftOfARowAsTTL(t *testing.T) {
	mod := dbResolverModule(t)
	id := astral.GenerateIdentity()
	expiry := time.Now().Add(time.Hour).UTC()
	if err := mod.db.AddEndpoint(id, "tcp", "192.0.2.1:1", &expiry); err != nil {
		t.Fatalf("seed row: %v", err)
	}

	ch, err := (&DBEndpointResolver{mod: mod}).ResolveEndpoints(mod.ctx, id)
	if err != nil {
		t.Fatalf("ResolveEndpoints: %v", err)
	}

	got := drainResolved(ch)
	if len(got) != 1 || got[0].TTL == nil {
		t.Fatalf("yielded %v; want one endpoint with a TTL", got)
	}
	if ttl := time.Duration(*got[0].TTL) * time.Second; ttl > time.Hour || ttl < 59*time.Minute {
		t.Fatalf("TTL is %v; want between 59 minutes and an hour", ttl)
	}
}

// resolverGoroutines counts the live goroutines of the DB resolver's sender.
func resolverGoroutines() int {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	return strings.Count(string(buf), "DBEndpointResolver).ResolveEndpoints.func1")
}

// TestDBResolverEndsWhenTheContextIsCancelled: a row is stored and the receiver
// never reads, so the sender blocks on the first send. Cancelling the context
// must end the sender, and the channel is then closed with nothing in it.
func TestDBResolverEndsWhenTheContextIsCancelled(t *testing.T) {
	mod := dbResolverModule(t)
	id := astral.GenerateIdentity()
	if err := mod.db.AddEndpoint(id, "tcp", "192.0.2.1:1", nil); err != nil {
		t.Fatalf("seed row: %v", err)
	}
	ctx, cancel := astral.NewContext(context.Background()).WithCancel()
	defer cancel()
	before := resolverGoroutines()

	ch, err := (&DBEndpointResolver{mod: mod}).ResolveEndpoints(ctx, id)
	if err != nil {
		t.Fatalf("ResolveEndpoints: %v", err)
	}
	// note: a sender that ignores the cancel stays blocked; the test then
	// drains it so that it does not outlive the test.
	t.Cleanup(func() {
		for range ch {
		}
	})

	cancel()
	// why: the receiver must stay absent until the sender is gone. A receiver
	// present at the select would let the sender finish its send instead of
	// taking the cancel branch.
	deadline := time.Now().Add(5 * time.Second)
	for resolverGoroutines() > before {
		if time.Now().After(deadline) {
			t.Fatal("the sender stayed blocked after the context was cancelled")
		}
		runtime.Gosched()
	}

	if e, ok := <-ch; ok {
		t.Fatalf("channel yielded %v after the cancel; want it closed and empty", e)
	}
}
