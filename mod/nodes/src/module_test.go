package nodes

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	exonetapi "github.com/astralp2p/astral-go/api/exonet"
	"github.com/astralp2p/astral-go/api/gateway"
	nodesapi "github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	"github.com/astralp2p/astrald/mod/objects"
)

// moduleAPIModule returns a module with an endpoint database, a node identity,
// a logger and a live module context.
func moduleAPIModule(t *testing.T) *Module {
	t.Helper()

	id := astral.GenerateIdentity()
	mod := &Module{
		node: &identityNode{id: id},
		log:  log.New(id),
		db:   testEndpointDB(t),
	}
	mod.initContext(id)
	t.Cleanup(mod.cancel)
	mod.linkPool = NewLinkPool(mod)
	return mod
}

// moduleAPIConn is a pipe conn of a link to remote that reports endpoint as the remote endpoint, as a transport's conn does.
type moduleAPIConn struct {
	net.Conn
	remote   *astral.Identity
	endpoint exonetapi.Endpoint
}

func (c moduleAPIConn) LocalIdentity() *astral.Identity    { return astral.Anyone }
func (c moduleAPIConn) RemoteIdentity() *astral.Identity   { return c.remote }
func (c moduleAPIConn) Outbound() bool                     { return false }
func (c moduleAPIConn) LocalEndpoint() exonetapi.Endpoint  { return nil }
func (c moduleAPIConn) RemoteEndpoint() exonetapi.Endpoint { return c.endpoint }

// moduleAPILink returns an inbound link to remote over a pipe that discards what the link writes.
//
// note: the far end discards every frame, so a close notice never blocks.
func moduleAPILink(t *testing.T, mod *Module, remote *astral.Identity, endpoint exonetapi.Endpoint) *Link {
	t.Helper()

	local, far := net.Pipe()
	t.Cleanup(func() {
		local.Close()
		far.Close()
	})
	go io.Copy(io.Discard, far)

	conn := moduleAPIConn{Conn: local, remote: remote, endpoint: endpoint}
	ch := channel.New(conn, channel.WithLockedWrites())
	link := &Link{
		Channel: ch,
		id:      astral.NewNonce(),
		conn:    conn,
		done:    make(chan struct{}),
		wakeCh:  make(chan struct{}, 1),
	}
	link.mux = newMux(mod, ch, conn.LocalIdentity(), remote, nil, nil)
	return link
}

// moduleAPIPooledLink returns moduleAPILink added to the pool of mod.
func moduleAPIPooledLink(t *testing.T, mod *Module, remote *astral.Identity) *Link {
	t.Helper()

	link := moduleAPILink(t, mod, remote, nil)
	if err := mod.linkPool.links.Add(link); err != nil {
		t.Fatalf("add link: %v", err)
	}
	return link
}

func moduleAPIRows(t *testing.T, mod *Module, id *astral.Identity) []*dbEndpoint {
	t.Helper()

	rows, err := mod.db.FindEndpoints(id)
	if err != nil {
		t.Fatalf("FindEndpoints: %v", err)
	}
	return rows
}

// TestModuleAddEndpointStoresRowExpiringAfterTTL: an endpoint with a TTL of
// 60 s is stored as one row that expires 60 s after the call.
func TestModuleAddEndpointStoresRowExpiringAfterTTL(t *testing.T) {
	mod := moduleAPIModule(t)
	id := astral.GenerateIdentity()

	before := time.Now()
	err := mod.AddEndpoint(id, nodesapi.NewEndpointWithTTL(mustTCP(t, "192.0.2.1:1791"), 60*time.Second))
	after := time.Now()
	if err != nil {
		t.Fatalf("AddEndpoint: %v", err)
	}

	rows := moduleAPIRows(t, mod, id)
	if len(rows) != 1 {
		t.Fatalf("%v rows stored; want 1", len(rows))
	}
	if rows[0].Network != "tcp" || rows[0].Address != "192.0.2.1:1791" {
		t.Fatalf("row is %v %v; want tcp 192.0.2.1:1791", rows[0].Network, rows[0].Address)
	}
	// note: the bracket is widened by 1 s, as a stored time may lose sub-second precision.
	got := rows[0].ExpiresAt
	if got == nil || got.Before(before.Add(59*time.Second)) || got.After(after.Add(61*time.Second)) {
		t.Fatalf("row expires at %v; want within 1 s of %v..%v", got, before.Add(60*time.Second), after.Add(60*time.Second))
	}
}

// TestModuleAddEndpointWithoutTTLNeverExpires: an endpoint without a TTL is
// stored as a row with no expiry.
func TestModuleAddEndpointWithoutTTLNeverExpires(t *testing.T) {
	mod := moduleAPIModule(t)
	id := astral.GenerateIdentity()

	if err := mod.AddEndpoint(id, nodesapi.NewEndpointWithTTL(mustTCP(t, "192.0.2.1:1791"))); err != nil {
		t.Fatalf("AddEndpoint: %v", err)
	}

	rows := moduleAPIRows(t, mod, id)
	if len(rows) != 1 || rows[0].ExpiresAt != nil {
		t.Fatalf("rows %+v; want one row with no expiry", rows)
	}
}

// TestModuleRemoveEndpointDeletesOnlyThatEndpoint: two stored rows of one
// identity, RemoveEndpoint of one leaves the other.
func TestModuleRemoveEndpointDeletesOnlyThatEndpoint(t *testing.T) {
	mod := moduleAPIModule(t)
	id := astral.GenerateIdentity()
	for _, addr := range []string{"192.0.2.1:1791", "192.0.2.2:1791"} {
		if err := mod.db.AddEndpoint(id, "tcp", addr, nil); err != nil {
			t.Fatalf("seed row: %v", err)
		}
	}

	if err := mod.RemoveEndpoint(id, mustTCP(t, "192.0.2.1:1791")); err != nil {
		t.Fatalf("RemoveEndpoint: %v", err)
	}

	rows := moduleAPIRows(t, mod, id)
	if len(rows) != 1 || rows[0].Address != "192.0.2.2:1791" {
		t.Fatalf("rows %+v; want only 192.0.2.2:1791", rows)
	}
}

// TestModuleCloseLinksClosesEveryLinkOfTheIdentity: the pool holds two links
// to A and one to B. CloseLinks(A) answers nil, closes both links to A and
// leaves the link to B open.
func TestModuleCloseLinksClosesEveryLinkOfTheIdentity(t *testing.T) {
	mod := moduleAPIModule(t)
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	a1 := moduleAPIPooledLink(t, mod, a)
	a2 := moduleAPIPooledLink(t, mod, a)
	b1 := moduleAPIPooledLink(t, mod, b)

	if err := mod.CloseLinks(a); err != nil {
		t.Fatalf("CloseLinks: %v", err)
	}

	if a1.Err() == nil || a2.Err() == nil {
		t.Fatalf("links to A hold errors %v and %v; want both closed", a1.Err(), a2.Err())
	}
	if err := b1.Err(); err != nil {
		t.Fatalf("the link to B holds %v; want it open", err)
	}
}

type moduleAPIResolver struct{}

func (moduleAPIResolver) ResolveEndpoints(*astral.Context, *astral.Identity) (<-chan *nodesapi.EndpointWithTTL, error) {
	return nil, nil
}

// TestModuleAddResolverIgnoresNilAndAddsResolver: a nil resolver leaves the
// set unchanged, a resolver grows it by one.
func TestModuleAddResolverIgnoresNilAndAddsResolver(t *testing.T) {
	mod := moduleAPIModule(t)

	mod.AddResolver(nil)
	if n := len(mod.resolvers.Clone()); n != 0 {
		t.Fatalf("%v resolvers after AddResolver(nil); want 0", n)
	}

	mod.AddResolver(moduleAPIResolver{})
	if n := len(mod.resolvers.Clone()); n != 1 {
		t.Fatalf("%v resolvers after AddResolver(r); want 1", n)
	}
}

// moduleAPICrypto is a crypto module whose PrivateKey answers key and err and counts its calls.
type moduleAPICrypto struct {
	cryptomod.Module
	key   *cryptoapi.PrivateKey
	err   error
	calls int
	// caller is the identity of the context of the last call.
	caller *astral.Identity
}

func (c *moduleAPICrypto) PrivateKey(ctx *astral.Context, _ *cryptoapi.PublicKey) (*cryptoapi.PrivateKey, error) {
	c.calls++
	c.caller = ctx.Identity()
	return c.key, c.err
}

// TestModuleGetPrivateKeyDoesNotCacheAFailure: crypto fails, so getPrivateKey
// answers the error and asks crypto again on the next call.
func TestModuleGetPrivateKeyDoesNotCacheAFailure(t *testing.T) {
	mod := moduleAPIModule(t)
	errKey := errors.New("no key")
	fake := &moduleAPICrypto{err: errKey}
	mod.Crypto = fake

	for i := 1; i <= 2; i++ {
		key, err := mod.getPrivateKey()
		if key != nil || !errors.Is(err, errKey) {
			t.Fatalf("call %v answered (%v, %v); want (nil, %v)", i, key, err, errKey)
		}
		if fake.calls != i {
			t.Fatalf("crypto asked %v times after call %v; want %v", fake.calls, i, i)
		}
	}
}

// TestModuleGetPrivateKeyCachesTheLoadedKey: crypto answers a key for the node
// identity, and the second call returns it without asking crypto again.
func TestModuleGetPrivateKeyCachesTheLoadedKey(t *testing.T) {
	mod := moduleAPIModule(t)
	fake := &moduleAPICrypto{key: &cryptoapi.PrivateKey{}}
	mod.Crypto = fake

	first, err := mod.getPrivateKey()
	if err != nil || first != fake.key {
		t.Fatalf("first call answered (%v, %v); want the key of crypto", first, err)
	}
	if !fake.caller.IsEqual(mod.node.Identity()) {
		t.Fatalf("crypto asked as %v; want the node identity %v", fake.caller, mod.node.Identity())
	}

	second, err := mod.getPrivateKey()
	if err != nil || second != first {
		t.Fatalf("second call answered (%v, %v); want the cached key", second, err)
	}
	if fake.calls != 1 {
		t.Fatalf("crypto asked %v times; want once", fake.calls)
	}
}

// moduleAPIFailingPush is an objects module whose Push fails.
type moduleAPIFailingPush struct {
	objects.Module
	err error
}

func (o *moduleAPIFailingPush) Push(*astral.Context, *astral.Identity, astral.Object) error {
	return o.err
}

// TestModuleReflectLinkSkipsGatewayEndpoint: an inbound link whose remote
// endpoint is a gateway endpoint reflects nothing.
func TestModuleReflectLinkSkipsGatewayEndpoint(t *testing.T) {
	mod := moduleAPIModule(t)
	pushes := &pushObjects{}
	mod.Objects = pushes
	remote := astral.GenerateIdentity()
	link := moduleAPILink(t, mod, remote, gateway.NewEndpoint(newTestIdentity(t), remote))

	if err := mod.reflectLink(link); err != nil {
		t.Fatalf("reflectLink: %v", err)
	}
	if got := pushes.pushes.list(); len(got) != 0 {
		t.Fatalf("pushed %v; want nothing", got)
	}
}

// TestModuleReflectLinkAnswersPushError: Push fails, so reflectLink returns
// that error.
func TestModuleReflectLinkAnswersPushError(t *testing.T) {
	mod := moduleAPIModule(t)
	errPush := errors.New("push refused")
	mod.Objects = &moduleAPIFailingPush{err: errPush}
	link := moduleAPILink(t, mod, astral.GenerateIdentity(), mustTCP(t, "192.0.2.7:4000"))

	if err := mod.reflectLink(link); !errors.Is(err, errPush) {
		t.Fatalf("reflectLink answered %v; want %v", err, errPush)
	}
}

// TestModuleReflectLinkPushesObservedEndpointToRemote: an inbound link with a
// tcp remote endpoint pushes one ObservedEndpointMessage with that endpoint to
// the link's remote identity.
func TestModuleReflectLinkPushesObservedEndpointToRemote(t *testing.T) {
	mod := moduleAPIModule(t)
	pushes := &pushObjects{}
	mod.Objects = pushes
	remote := astral.GenerateIdentity()
	link := moduleAPILink(t, mod, remote, mustTCP(t, "192.0.2.7:4000"))

	if err := mod.reflectLink(link); err != nil {
		t.Fatalf("reflectLink: %v", err)
	}

	got := pushes.pushes.list()
	if len(got) != 1 || !got[0].target.IsEqual(remote) {
		t.Fatalf("pushes %v; want one push to %v", got, remote)
	}
	msg, ok := got[0].object.(*nodesapi.ObservedEndpointMessage)
	if !ok || msg.Endpoint.Network() != "tcp" || msg.Endpoint.Address() != "192.0.2.7:4000" {
		t.Fatalf("pushed %v; want an observed tcp 192.0.2.7:4000", got[0].object)
	}
}
