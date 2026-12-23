package objects

import (
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
)

// errExtStreamPeerRefused is what extStreamRouter answers with when it has no script.
var errExtStreamPeerRefused = errors.New("peer refused the query")

// extStreamGuard bounds every wait on a stream, so a stream that never ends fails
// the test instead of hanging it.
const extStreamGuard = 10 * time.Second

// extStreamScript is what the fake peer sends over its end of the connection.
type extStreamScript func(s channel.Sender)

// extStreamRouter stands in for the network between the node and one external
// provider. It answers each query with a net.Pipe connection and runs the script
// on the peer's end, so the provider under test reads real framed objects.
//
// note: the connection closes when the script returns.
type extStreamRouter struct {
	id     *astral.Identity
	script extStreamScript // nil refuses the query with errExtStreamPeerRefused

	mu      sync.Mutex
	queries []*astral.Query
}

func (r *extStreamRouter) RouteQuery(_ *astral.Context, q *astral.InFlightQuery) (astral.Conn, error) {
	r.mu.Lock()
	r.queries = append(r.queries, q.Query)
	r.mu.Unlock()

	if r.script == nil {
		return nil, errExtStreamPeerRefused
	}

	local, remote := net.Pipe()
	go func() {
		defer remote.Close()
		r.script(channel.NewSender(remote))
	}()

	return &extStreamConn{Conn: local, local: q.Caller, remote: q.Target}, nil
}

func (r *extStreamRouter) GuestID() *astral.Identity { return r.id }

func (r *extStreamRouter) HostID() *astral.Identity { return r.id }

func (r *extStreamRouter) routed() []*astral.Query {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*astral.Query(nil), r.queries...)
}

// extStreamConn is the node's end of the pipe.
type extStreamConn struct {
	net.Conn
	local, remote *astral.Identity
}

func (c *extStreamConn) LocalIdentity() *astral.Identity { return c.local }

func (c *extStreamConn) RemoteIdentity() *astral.Identity { return c.remote }

// extStreamNode is an astral.Node whose routing goes through an extStreamRouter.
// Every method but Identity and RouteQuery panics on the embedded nil interface.
type extStreamNode struct {
	astral.Node
	id     *astral.Identity
	router *extStreamRouter
}

func (n *extStreamNode) Identity() *astral.Identity { return n.id }

// RouteQuery runs the router's script and copies what the peer sends into w, the
// caller's response sink.
func (n *extStreamNode) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	conn, err := n.router.RouteQuery(ctx, q)
	if err != nil {
		return nil, err
	}

	go func() {
		defer w.Close()
		_, _ = io.Copy(w, conn)
	}()

	return conn, nil
}

// extStreamFixture is a module that reaches one external provider through a fake
// peer.
type extStreamFixture struct {
	mod      *Module
	router   *extStreamRouter
	provider *astral.Identity
}

func newExtStreamFixture(t *testing.T, script extStreamScript) *extStreamFixture {
	t.Helper()

	nodeID := astral.GenerateIdentity()
	router := &extStreamRouter{id: nodeID, script: script}
	mod := &Module{
		Deps: Deps{Auth: &recordingAuth{verdict: true}},
		node: &extStreamNode{id: nodeID, router: router},
		log:  log.New(nodeID),
	}

	return &extStreamFixture{mod: mod, router: router, provider: astral.GenerateIdentity()}
}

func (f *extStreamFixture) describer(lease *externalLease) *ExternalDescriber {
	return NewExternalDescriber(f.mod, f.provider, lease)
}

func (f *extStreamFixture) finder(lease *externalLease) *ExternalFinder {
	return NewExternalFinder(f.mod, f.provider, lease)
}

func (f *extStreamFixture) searcher(lease *externalLease) *ExternalSearcher {
	return NewExternalSearcher(f.mod, f.provider, lease)
}

// extStreamCollect reads ch until it closes.
func extStreamCollect[T any](t *testing.T, ch <-chan T) []T {
	t.Helper()

	var got []T
	guard := time.After(extStreamGuard)
	for {
		select {
		case v, ok := <-ch:
			if !ok {
				return got
			}
			got = append(got, v)
		case <-guard:
			t.Fatal("the stream did not close")
		}
	}
}

// extStreamLeaseTime is a fixed instant, so no lease case reads the wall clock.
var extStreamLeaseTime = time.Date(2026, time.December, 23, 12, 0, 0, 0, time.UTC)

// extStreamRole is one external provider kind as far as its lease and
// construction go.
type extStreamRole struct {
	name    string
	build   func(f *extStreamFixture, lease *externalLease) (source *astral.Identity, timeout time.Duration, kept bool)
	expired func(f *extStreamFixture, lease *externalLease, now time.Time) bool
	renew   func(f *extStreamFixture, lease *externalLease, now time.Time, d time.Duration) time.Time
}

func extStreamRoles() []extStreamRole {
	return []extStreamRole{
		{
			name: "describer",
			build: func(f *extStreamFixture, lease *externalLease) (*astral.Identity, time.Duration, bool) {
				d := f.describer(lease)
				return d.SourceIdentity(), d.timeout, d.lease == lease
			},
			expired: func(f *extStreamFixture, lease *externalLease, now time.Time) bool {
				return f.describer(lease).expired(now)
			},
			renew: func(f *extStreamFixture, lease *externalLease, now time.Time, d time.Duration) time.Time {
				return f.describer(lease).renew(now, d)
			},
		},
		{
			name: "finder",
			build: func(f *extStreamFixture, lease *externalLease) (*astral.Identity, time.Duration, bool) {
				p := f.finder(lease)
				return p.SourceIdentity(), p.timeout, p.lease == lease
			},
			expired: func(f *extStreamFixture, lease *externalLease, now time.Time) bool {
				return f.finder(lease).expired(now)
			},
			renew: func(f *extStreamFixture, lease *externalLease, now time.Time, d time.Duration) time.Time {
				return f.finder(lease).renew(now, d)
			},
		},
		{
			name: "searcher",
			build: func(f *extStreamFixture, lease *externalLease) (*astral.Identity, time.Duration, bool) {
				s := f.searcher(lease)
				return s.SourceIdentity(), s.timeout, s.lease == lease
			},
			expired: func(f *extStreamFixture, lease *externalLease, now time.Time) bool {
				return f.searcher(lease).expired(now)
			},
			renew: func(f *extStreamFixture, lease *externalLease, now time.Time, d time.Duration) time.Time {
				return f.searcher(lease).renew(now, d)
			},
		},
	}
}

// TestExternalStreamConstructorsKeepIdentityLeaseAndTimeout: a provider reports
// the peer it was built for, keeps the lease it was given and queries under the
// default external timeout.
func TestExternalStreamConstructorsKeepIdentityLeaseAndTimeout(t *testing.T) {
	for _, role := range extStreamRoles() {
		t.Run(role.name, func(t *testing.T) {
			f := newExtStreamFixture(t, nil)
			lease := newExternalLease(extStreamLeaseTime, time.Minute)

			source, timeout, kept := role.build(f, lease)

			if !source.IsEqual(f.provider) {
				t.Fatalf("SourceIdentity: got %v, want %v", source, f.provider)
			}
			if !kept {
				t.Fatal("the provider holds another lease than the one it was given")
			}
			if timeout != defaultExternalDiscovererTimeout {
				t.Fatalf("timeout: got %v, want %v", timeout, defaultExternalDiscovererTimeout)
			}
		})
	}
}

// TestExternalStreamExpiredFollowsTheLease: a provider is expired exactly when
// its lease has run out.
func TestExternalStreamExpiredFollowsTheLease(t *testing.T) {
	for _, role := range extStreamRoles() {
		t.Run(role.name, func(t *testing.T) {
			f := newExtStreamFixture(t, nil)
			lease := newExternalLease(extStreamLeaseTime, time.Minute)

			if role.expired(f, lease, extStreamLeaseTime) {
				t.Fatal("expired at the grant time; want live")
			}
			if role.expired(f, lease, extStreamLeaseTime.Add(time.Minute-time.Nanosecond)) {
				t.Fatal("expired just before the lease ends; want live")
			}
			if !role.expired(f, lease, extStreamLeaseTime.Add(time.Minute)) {
				t.Fatal("live when the lease ends; want expired")
			}
			if !role.expired(f, lease, extStreamLeaseTime.Add(2*time.Minute)) {
				t.Fatal("live after the lease ended; want expired")
			}
		})
	}
}

// TestExternalStreamRenewMovesTheLease: renewing a provider moves its lease to
// now+d, reports that time, and revives a provider whose lease had run out.
func TestExternalStreamRenewMovesTheLease(t *testing.T) {
	for _, role := range extStreamRoles() {
		t.Run(role.name, func(t *testing.T) {
			f := newExtStreamFixture(t, nil)
			lease := newExternalLease(extStreamLeaseTime, time.Minute)
			renewedAt := extStreamLeaseTime.Add(2 * time.Minute)

			if !role.expired(f, lease, renewedAt) {
				t.Fatal("lease live before renewing; the case needs it expired")
			}

			got := role.renew(f, lease, renewedAt, time.Hour)

			if want := renewedAt.Add(time.Hour); !got.Equal(want) {
				t.Fatalf("renew reported %v, want %v", got, want)
			}
			if got := lease.expiry(); !got.Equal(renewedAt.Add(time.Hour)) {
				t.Fatalf("lease expiry %v, want %v", got, renewedAt.Add(time.Hour))
			}
			if role.expired(f, lease, renewedAt.Add(30*time.Minute)) {
				t.Fatal("expired within the renewed lease; want live")
			}
		})
	}
}

// TestExternalDescriberRelaysDescriptorsAsThePeer: each descriptor the peer
// sends reaches the caller carrying the peer's identity as its source, whatever
// source the peer wrote, and the stream closes at the peer's EOS.
func TestExternalDescriberRelaysDescriptorsAsThePeer(t *testing.T) {
	objectID := &astral.ObjectID{Size: 7}
	claimed := astral.GenerateIdentity()
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.Descriptor{SourceID: claimed, ObjectID: objectID, Data: astral.NewString8("a")})
		_ = s.Send(&astral.EOS{})
	})

	out, err := f.describer(newExternalLease(extStreamLeaseTime, time.Hour)).
		DescribeObject(astral.NewContext(nil), objectID)
	if err != nil {
		t.Fatalf("DescribeObject: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 {
		t.Fatalf("relayed %d descriptors, want 1", len(got))
	}
	if !got[0].SourceID.IsEqual(f.provider) {
		t.Fatalf("SourceID %v, want the peer %v", got[0].SourceID, f.provider)
	}
	if data, ok := got[0].Data.(*astral.String8); !ok || *data != "a" {
		t.Fatalf("Data %v, want the peer's string8 %q", got[0].Data, "a")
	}

	queries := f.router.routed()
	if len(queries) != 1 {
		t.Fatalf("routed %d queries, want 1", len(queries))
	}
	if !queries[0].Target.IsEqual(f.provider) {
		t.Fatalf("query target %v, want the peer %v", queries[0].Target, f.provider)
	}
	if got := string(queries[0].QueryString); !strings.HasPrefix(got, objectsapi.MethodDescribe) {
		t.Fatalf("query %q, want an %s query", got, objectsapi.MethodDescribe)
	}
}

// TestExternalDescriberClosesWhenThePeerHangsUp: a peer that closes the
// connection without a descriptor yields an empty stream and no error.
func TestExternalDescriberClosesWhenThePeerHangsUp(t *testing.T) {
	f := newExtStreamFixture(t, func(channel.Sender) {})

	out, err := f.describer(newExternalLease(extStreamLeaseTime, time.Hour)).
		DescribeObject(astral.NewContext(nil), &astral.ObjectID{Size: 1})
	if err != nil {
		t.Fatalf("DescribeObject: %v", err)
	}

	if got := extStreamCollect(t, out); len(got) != 0 {
		t.Fatalf("relayed %d descriptors, want none", len(got))
	}
}

// TestExternalDescriberKeepsWhatArrivedBeforeAPeerError: an error the peer sends
// after a descriptor ends the stream, and the descriptor sent before it is not
// lost.
func TestExternalDescriberKeepsWhatArrivedBeforeAPeerError(t *testing.T) {
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.Descriptor{ObjectID: &astral.ObjectID{Size: 1}, Data: astral.NewString8("a")})
		_ = s.Send(astral.Err(errors.New("peer failed")))
	})

	out, err := f.describer(newExternalLease(extStreamLeaseTime, time.Hour)).
		DescribeObject(astral.NewContext(nil), &astral.ObjectID{Size: 1})
	if err != nil {
		t.Fatalf("DescribeObject: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 || !got[0].SourceID.IsEqual(f.provider) {
		t.Fatalf("relayed %v, want the one descriptor sent before the error, from the peer", got)
	}
}

// TestExternalDescriberStopsWhenTheCallerGivesUp: cancelling the caller's context
// ends a stream the peer keeps open, and the output closes.
func TestExternalDescriberStopsWhenTheCallerGivesUp(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.Descriptor{ObjectID: &astral.ObjectID{Size: 1}, Data: astral.NewString8("a")})
		<-release
	})

	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()

	out, err := f.describer(newExternalLease(extStreamLeaseTime, time.Hour)).
		DescribeObject(ctx, &astral.ObjectID{Size: 1})
	if err != nil {
		t.Fatalf("DescribeObject: %v", err)
	}

	select {
	case <-out:
	case <-time.After(extStreamGuard):
		t.Fatal("no descriptor arrived")
	}

	cancel()

	if rest := extStreamCollect(t, out); len(rest) != 0 {
		t.Fatalf("relayed %d descriptors after the caller gave up, want none", len(rest))
	}
}

// TestExternalDescriberReturnsTheRouteError: a peer the node cannot reach makes
// DescribeObject fail with the routing error and return no stream.
func TestExternalDescriberReturnsTheRouteError(t *testing.T) {
	f := newExtStreamFixture(t, nil)

	out, err := f.describer(newExternalLease(extStreamLeaseTime, time.Hour)).
		DescribeObject(astral.NewContext(nil), &astral.ObjectID{Size: 1})

	if !errors.Is(err, errExtStreamPeerRefused) {
		t.Fatalf("got err %v, want %v", err, errExtStreamPeerRefused)
	}
	if out != nil {
		t.Fatal("got a stream for a peer that refused the query")
	}
}

// TestExternalFinderRelaysProvidersUntilEOS: the identities the peer sends reach
// the caller in order, and the stream closes at EOS.
func TestExternalFinderRelaysProvidersUntilEOS(t *testing.T) {
	first, second := astral.GenerateIdentity(), astral.GenerateIdentity()
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(first)
		_ = s.Send(second)
		_ = s.Send(&astral.EOS{})
	})

	out, err := f.finder(newExternalLease(extStreamLeaseTime, time.Hour)).
		FindObject(astral.NewContext(nil), &astral.ObjectID{Size: 1})
	if err != nil {
		t.Fatalf("FindObject: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 2 || !got[0].IsEqual(first) || !got[1].IsEqual(second) {
		t.Fatalf("relayed %v, want [%v %v]", got, first, second)
	}
}

// TestExternalFinderReturnsTheRouteError: a peer the node cannot reach makes
// FindObject fail with the routing error and return no stream.
func TestExternalFinderReturnsTheRouteError(t *testing.T) {
	f := newExtStreamFixture(t, nil)

	out, err := f.finder(newExternalLease(extStreamLeaseTime, time.Hour)).
		FindObject(astral.NewContext(nil), &astral.ObjectID{Size: 1})

	if !errors.Is(err, errExtStreamPeerRefused) {
		t.Fatalf("got err %v, want %v", err, errExtStreamPeerRefused)
	}
	if out != nil {
		t.Fatal("got a stream for a peer that refused the query")
	}
}

// TestExternalSearcherRelaysResultsAsThePeer: each result the peer sends reaches
// the caller carrying the peer's identity as its source, and the stream closes at
// EOS.
func TestExternalSearcherRelaysResultsAsThePeer(t *testing.T) {
	objectID := &astral.ObjectID{Size: 9}
	claimed := astral.GenerateIdentity()
	f := newExtStreamFixture(t, func(s channel.Sender) {
		_ = s.Send(&objectsapi.SearchResult{SourceID: claimed, ObjectID: objectID})
		_ = s.Send(&astral.EOS{})
	})

	out, err := f.searcher(newExternalLease(extStreamLeaseTime, time.Hour)).
		SearchObject(astral.NewContext(nil), objectsapi.SearchQuery{Query: "x"})
	if err != nil {
		t.Fatalf("SearchObject: %v", err)
	}

	got := extStreamCollect(t, out)
	if len(got) != 1 {
		t.Fatalf("relayed %d results, want 1", len(got))
	}
	if !got[0].SourceID.IsEqual(f.provider) {
		t.Fatalf("SourceID %v, want the peer %v", got[0].SourceID, f.provider)
	}
	if !got[0].ObjectID.IsEqual(objectID) {
		t.Fatalf("ObjectID %v, want %v", got[0].ObjectID, objectID)
	}
}

// TestExternalSearcherReturnsTheRouteError: a peer the node cannot reach makes
// SearchObject fail with the routing error and return no stream.
func TestExternalSearcherReturnsTheRouteError(t *testing.T) {
	f := newExtStreamFixture(t, nil)

	out, err := f.searcher(newExternalLease(extStreamLeaseTime, time.Hour)).
		SearchObject(astral.NewContext(nil), objectsapi.SearchQuery{})

	if !errors.Is(err, errExtStreamPeerRefused) {
		t.Fatalf("got err %v, want %v", err, errExtStreamPeerRefused)
	}
	if out != nil {
		t.Fatal("got a stream for a peer that refused the query")
	}
}
