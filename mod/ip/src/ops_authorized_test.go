package ip

import (
	"bytes"
	"errors"
	"io"
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/ip"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

// opsAuthorizedAnswers waits for the op to close the caller's connection and
// decodes every object it wrote, in order.
func opsAuthorizedAnswers(t *testing.T, w *recordingWriter) []astral.Object {
	t.Helper()

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the caller's connection")
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	var out []astral.Object
	recv := channel.NewReceiver(bytes.NewReader(w.buf.Bytes()))
	for {
		obj, err := recv.Receive()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("decode answer %d: %v", len(out), err)
		}
		out = append(out, obj)
	}
}

// opsAuthorizedStream splits an answer into the streamed IPs and reports
// whether the stream ended with EOS and nothing after it.
func opsAuthorizedStream(t *testing.T, objs []astral.Object) (ips []string, endsWithEOS bool) {
	t.Helper()

	for i, obj := range objs {
		switch o := obj.(type) {
		case *ip.IP:
			ips = append(ips, o.String())
		case *astral.EOS:
			return ips, i == len(objs)-1
		default:
			t.Fatalf("answer %d is %T (%v); want an IP or EOS", i, obj, obj)
		}
	}
	return ips, false
}

// opsAuthorizedBrokenWriter is a caller's end whose every write fails.
type opsAuthorizedBrokenWriter struct {
	closed   chan struct{}
	isClosed atomic.Bool
}

func (w *opsAuthorizedBrokenWriter) Write([]byte) (int, error) {
	return 0, io.ErrClosedPipe
}

func (w *opsAuthorizedBrokenWriter) Close() error {
	if w.isClosed.CompareAndSwap(false, true) {
		close(w.closed)
	}
	return nil
}

// opsAuthorizedRouteReport dispatches one query to one op and returns the
// router's verdict and the error the op itself returned.
func opsAuthorizedRouteReport(t *testing.T, fn any, caller *astral.Identity, queryString string, w io.WriteCloser) (routeErr, opErr error) {
	t.Helper()

	op, err := routing.NewOp(fn)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	reports := make(chan *routing.Report, 1)
	op.LogFunc = func(r *routing.Report) { reports <- r }

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	_, routeErr = op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, queryString, nil)), w)

	select {
	case r := <-reports:
		return routeErr, r.Err
	case <-time.After(10 * time.Second):
		t.Fatal("the op never returned")
	}
	return
}

// TestOpLocalAddrsStreamsNonLoopbackAddresses: an authorized caller receives
// every non-loopback interface address in interface order, then EOS.
func TestOpLocalAddrsStreamsNonLoopbackAddresses(t *testing.T) {
	stubInterfaceAddrs(t, []net.Addr{
		cidr(t, "192.168.1.2/24"),
		cidr(t, "127.0.0.1/8"),
	}, nil)

	caller := astral.GenerateIdentity()
	mod := &Module{Deps: Deps{Auth: &recordingAuth{verdict: true}}}
	w := newRecordingWriter()

	if err := route(t, mod.OpLocalAddrs, caller, "ip.local_addrs", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	ips, eos := opsAuthorizedStream(t, opsAuthorizedAnswers(t, w))
	if want := []string{"192.168.1.2"}; !slices.Equal(ips, want) {
		t.Errorf("streamed %v; want %v", ips, want)
	}
	if !eos {
		t.Error("the stream did not end with EOS")
	}
}

// TestOpLocalAddrsListingErrorStreamsNoAddress: when listing the interface
// addresses fails, the op accepts, streams no address and no EOS, and closes
// the connection.
//
// note: the test asserts only what holds with or without an error_message
// answer. The op sends none today (op_local_addrs.go:24); that is a suspected
// defect, recorded on the work package ticket and not pinned here.
func TestOpLocalAddrsListingErrorStreamsNoAddress(t *testing.T) {
	stubInterfaceAddrs(t, nil, errors.New("interfaces unavailable"))

	caller := astral.GenerateIdentity()
	mod := &Module{Deps: Deps{Auth: &recordingAuth{verdict: true}}}
	w := newRecordingWriter()

	if err := route(t, mod.OpLocalAddrs, caller, "ip.local_addrs", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	for i, obj := range opsAuthorizedAnswers(t, w) {
		if _, ok := obj.(*astral.ErrorMessage); !ok {
			t.Errorf("answer %d is %T (%v); want no answer other than an error_message", i, obj, obj)
		}
	}
}

// TestOpLocalAddrsWriteFailureEndsOp: a failed write to the caller ends the
// stream, the op returns an error, and the connection is closed.
func TestOpLocalAddrsWriteFailureEndsOp(t *testing.T) {
	stubInterfaceAddrs(t, []net.Addr{
		cidr(t, "192.168.1.2/24"),
		cidr(t, "10.0.0.7/8"),
	}, nil)

	caller := astral.GenerateIdentity()
	mod := &Module{Deps: Deps{Auth: &recordingAuth{verdict: true}}}
	w := &opsAuthorizedBrokenWriter{closed: make(chan struct{})}

	routeErr, opErr := opsAuthorizedRouteReport(t, mod.OpLocalAddrs, caller, "ip.local_addrs", w)
	if routeErr != nil {
		t.Fatalf("route: %v", routeErr)
	}
	if opErr == nil {
		t.Error("the op returned nil after every write failed; want an error")
	}
	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the caller's connection")
	}
}

// TestOpPublicIPCandidatesStreamsDeduplicatedCandidates: an authorized caller
// receives the candidates of all providers, each once, in provider order,
// then EOS.
func TestOpPublicIPCandidatesStreamsDeduplicatedCandidates(t *testing.T) {
	mod := &Module{Deps: Deps{Auth: &recordingAuth{verdict: true}}}
	for _, p := range []*staticCandidates{
		{ips: parseIPs("1.2.3.4", "1.2.3.4")},
		{ips: parseIPs("5.6.7.8")},
	} {
		if err := mod.AddPublicIPCandidateProvider(p); err != nil {
			t.Fatalf("AddPublicIPCandidateProvider: %v", err)
		}
	}

	caller := astral.GenerateIdentity()
	w := newRecordingWriter()

	if err := route(t, mod.OpPublicIPCandidates, caller, "ip.public_ip_candidates", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	ips, eos := opsAuthorizedStream(t, opsAuthorizedAnswers(t, w))
	if want := []string{"1.2.3.4", "5.6.7.8"}; !slices.Equal(ips, want) {
		t.Errorf("streamed %v; want %v", ips, want)
	}
	if !eos {
		t.Error("the stream did not end with EOS")
	}
}

// TestOpPublicIPCandidatesWriteFailureEndsOp: a failed write to the caller
// ends the stream, the op returns an error, and the connection is closed.
func TestOpPublicIPCandidatesWriteFailureEndsOp(t *testing.T) {
	mod := &Module{Deps: Deps{Auth: &recordingAuth{verdict: true}}}
	if err := mod.AddPublicIPCandidateProvider(&staticCandidates{ips: parseIPs("1.2.3.4", "5.6.7.8")}); err != nil {
		t.Fatalf("AddPublicIPCandidateProvider: %v", err)
	}

	caller := astral.GenerateIdentity()
	w := &opsAuthorizedBrokenWriter{closed: make(chan struct{})}

	routeErr, opErr := opsAuthorizedRouteReport(t, mod.OpPublicIPCandidates, caller, "ip.public_ip_candidates", w)
	if routeErr != nil {
		t.Fatalf("route: %v", routeErr)
	}
	if opErr == nil {
		t.Error("the op returned nil after every write failed; want an error")
	}
	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the caller's connection")
	}
}
