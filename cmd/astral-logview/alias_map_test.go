package main

import (
	"errors"
	"net"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/api/dir"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astrald/mod/log/views"
)

// aliasPipeConn is the client end of a net.Pipe presented as an astral.Conn.
type aliasPipeConn struct {
	net.Conn
}

func (aliasPipeConn) LocalIdentity() *astral.Identity  { return nil }
func (aliasPipeConn) RemoteIdentity() *astral.Identity { return nil }

// aliasFakeRouter is an astrald.Router whose queries fail with err, or are answered with
// the alias map when err is nil.
type aliasFakeRouter struct {
	mu       sync.Mutex
	err      error
	aliasMap *dir.AliasMap
	served   sync.WaitGroup
}

var _ astrald.Router = &aliasFakeRouter{}

func (r *aliasFakeRouter) RouteQuery(*astral.Context, *astral.InFlightQuery) (astral.Conn, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.err != nil {
		return nil, r.err
	}

	client, server := net.Pipe()
	r.served.Add(1)
	go func() {
		defer r.served.Done()
		defer server.Close()
		_ = channel.New(server).Send(r.aliasMap)
	}()

	return aliasPipeConn{client}, nil
}

func (r *aliasFakeRouter) GuestID() *astral.Identity { return nil }
func (r *aliasFakeRouter) HostID() *astral.Identity  { return nil }

// aliasRouter is the one router behind every default client of this test binary.
//
// why: dircli.Default() builds its client once, on whatever astrald.Default() is at the
// first call, and keeps it; a router per test would leave that client on the first one.
var aliasRouter = &aliasFakeRouter{}

// installAliasRouter makes aliasRouter the default router with the given behaviour, and
// clears the identity resolver of the log views around the test.
func installAliasRouter(t *testing.T, err error, aliasMap *dir.AliasMap) {
	t.Helper()

	aliasRouter.mu.Lock()
	aliasRouter.err = err
	aliasRouter.aliasMap = aliasMap
	aliasRouter.mu.Unlock()

	savedResolver := views.IdentityResolver.Get()
	views.IdentityResolver.Set(nil)
	astrald.SetDefault(astrald.New(aliasRouter))

	t.Cleanup(func() {
		aliasRouter.served.Wait()
		astrald.SetDefault(nil)
		views.IdentityResolver.Set(savedResolver)
	})
}

// TestLoadAliasMapReturnsQueryError proves a failed alias map query is returned to the
// caller and installs no resolver, so identities keep printing as raw keys.
func TestLoadAliasMapReturnsQueryError(t *testing.T) {
	errRoute := errors.New("route failed")
	installAliasRouter(t, errRoute, nil)

	err := loadAliasMap(astral.NewContext(t.Context()))
	if !errors.Is(err, errRoute) {
		t.Fatalf("loadAliasMap error = %v, want %v", err, errRoute)
	}
	if r := views.IdentityResolver.Get(); r != nil {
		t.Fatalf("identity resolver = %v, want nil after a failed load", r)
	}
}

// TestLoadAliasMapInstallsResolver proves the aliases the node answers with become the
// log views' identity resolver.
func TestLoadAliasMapInstallsResolver(t *testing.T) {
	alice := astral.GenerateIdentity()
	installAliasRouter(t, nil, &dir.AliasMap{Aliases: map[string]*astral.Identity{"alice": alice}})

	if err := loadAliasMap(astral.NewContext(t.Context())); err != nil {
		t.Fatalf("loadAliasMap: %v", err)
	}

	r := views.IdentityResolver.Get()
	if r == nil {
		t.Fatal("identity resolver is nil after a successful load")
	}
	if got := r.DisplayName(alice); got != "alice" {
		t.Fatalf("DisplayName = %q, want %q", got, "alice")
	}
	got, err := r.ResolveIdentity("alice")
	if err != nil {
		t.Fatalf("ResolveIdentity(alice): %v", err)
	}
	if !got.IsEqual(alice) {
		t.Fatalf("ResolveIdentity(alice) = %v, want %v", got, alice)
	}
}
