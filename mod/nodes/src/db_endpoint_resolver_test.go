package nodes

import (
	"context"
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

// TestDBResolverEndsWhenTheContextIsCancelled: the context is cancelled before
// the call and two rows are stored. A receiver that reads until the channel
// closes gets at most the two rows, and the channel closes.
func TestDBResolverEndsWhenTheContextIsCancelled(t *testing.T) {
	mod := dbResolverModule(t)
	id := astral.GenerateIdentity()
	for _, addr := range []string{"192.0.2.1:1", "192.0.2.2:2"} {
		if err := mod.db.AddEndpoint(id, "tcp", addr, nil); err != nil {
			t.Fatalf("seed row: %v", err)
		}
	}
	ctx, cancel := astral.NewContext(context.Background()).WithCancel()
	cancel()

	ch, err := (&DBEndpointResolver{mod: mod}).ResolveEndpoints(ctx, id)
	if err != nil {
		t.Fatalf("ResolveEndpoints: %v", err)
	}

	done := make(chan []*nodesapi.EndpointWithTTL, 1)
	go func() { done <- drainResolved(ch) }()
	select {
	case got := <-done:
		if len(got) > 2 {
			t.Fatalf("yielded %v endpoints; want at most 2", len(got))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the channel stayed open after the context was cancelled")
	}
}
