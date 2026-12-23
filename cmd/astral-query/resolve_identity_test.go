package main

import (
	"errors"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/astrald"
)

// resolveFakeRouter is an astrald.Router with a settable host identity that counts the
// queries routed through it.
type resolveFakeRouter struct {
	mu     sync.Mutex
	hostID *astral.Identity
	routed int
}

var _ astrald.Router = &resolveFakeRouter{}

func (r *resolveFakeRouter) RouteQuery(*astral.Context, *astral.InFlightQuery) (astral.Conn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.routed++
	return nil, errors.New("unexpected query")
}

func (r *resolveFakeRouter) GuestID() *astral.Identity { return nil }

func (r *resolveFakeRouter) HostID() *astral.Identity {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hostID
}

func (r *resolveFakeRouter) routedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.routed
}

// resolveRouter is the one router behind every default client of this test binary.
//
// why: dircli.Default() builds its client once, on whatever astrald.Default() is at the
// first call, and keeps it; a router per test would leave that client on the first one.
var resolveRouter = &resolveFakeRouter{}

// installResolveRouter makes resolveRouter the default router with the given host identity
// and an empty query count, and restores the default on cleanup.
func installResolveRouter(t *testing.T, hostID *astral.Identity) *resolveFakeRouter {
	t.Helper()

	resolveRouter.mu.Lock()
	resolveRouter.hostID = hostID
	resolveRouter.routed = 0
	resolveRouter.mu.Unlock()

	astrald.SetDefault(astrald.New(resolveRouter))
	t.Cleanup(func() { astrald.SetDefault(nil) })

	return resolveRouter
}

// TestResolveIdentityLocalnodeWithoutHost proves "localnode" fails with a clear error, rather
// than a nil identity, when the connection names no host.
func TestResolveIdentityLocalnodeWithoutHost(t *testing.T) {
	installResolveRouter(t, nil)

	id, err := resolveIdentity(astral.NewContext(t.Context()), "localnode")
	if err == nil {
		t.Fatalf("resolveIdentity(localnode) = (%v, nil), want an error", id)
	}
	if id != nil {
		t.Fatalf("resolveIdentity(localnode) identity = %v, want nil", id)
	}
	if want := "cannot connect to the host node"; err.Error() != want {
		t.Fatalf("error = %q, want %q", err.Error(), want)
	}
}

// TestResolveIdentityLocalnodeIsTheHost proves "localnode" resolves to the host of the
// connection without any query, since a session without a token may not ask dir.resolve.
func TestResolveIdentityLocalnodeIsTheHost(t *testing.T) {
	host := astral.GenerateIdentity()
	router := installResolveRouter(t, host)

	id, err := resolveIdentity(astral.NewContext(t.Context()), "localnode")
	if err != nil {
		t.Fatalf("resolveIdentity(localnode): %v", err)
	}
	if !id.IsEqual(host) {
		t.Fatalf("resolveIdentity(localnode) = %v, want host %v", id, host)
	}
	if n := router.routedCount(); n != 0 {
		t.Fatalf("%d queries routed, want 0", n)
	}
}

// TestResolveIdentityParsesPublicKeyWithoutQuery proves a name that is an identity's hex
// string resolves to that identity locally, never asking the host's resolver.
func TestResolveIdentityParsesPublicKeyWithoutQuery(t *testing.T) {
	want := astral.GenerateIdentity()
	router := installResolveRouter(t, astral.GenerateIdentity())

	id, err := resolveIdentity(astral.NewContext(t.Context()), want.String())
	if err != nil {
		t.Fatalf("resolveIdentity(%s): %v", want, err)
	}
	if !id.IsEqual(want) {
		t.Fatalf("resolveIdentity = %v, want %v", id, want)
	}
	if n := router.routedCount(); n != 0 {
		t.Fatalf("%d queries routed, want 0", n)
	}
}
