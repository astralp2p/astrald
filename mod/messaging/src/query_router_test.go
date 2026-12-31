package messaging

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// fakeAuth answers Authorize from a field, except whether this node hosts a
// mailbox: that question, and every other method, goes to the real auth module
// it wraps, which answers from the contracts it indexed.
//
// why hosting is never faked: it is the eligibility every other test relies
// on, so a double that answered it would test the double.
type fakeAuth struct {
	authmod.Module
	allow bool

	mu    sync.Mutex
	asked []authapi.Authorizable
}

func (f *fakeAuth) Authorize(ctx *astral.Context, object astral.Object) bool {
	action, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	f.record(action)
	return f.allow
}

// SignedContracts answers from the real index and records a hosting lookup as
// a HostedMailboxRole of the mailbox.
func (f *fakeAuth) SignedContracts() authmod.ContractQueryBuilder {
	return &recordingQuery{f: f, q: f.Module.SignedContracts()}
}

type recordingQuery struct {
	f       *fakeAuth
	q       authmod.ContractQueryBuilder
	subject *astral.Identity
	hosting bool
}

func (r *recordingQuery) WithIssuer(id *astral.Identity) authmod.ContractQueryBuilder {
	r.q = r.q.WithIssuer(id)
	return r
}
func (r *recordingQuery) WithSubject(id *astral.Identity) authmod.ContractQueryBuilder {
	r.subject, r.q = id, r.q.WithSubject(id)
	return r
}
func (r *recordingQuery) WithAction(actions ...astral.Object) authmod.ContractQueryBuilder {
	for _, a := range actions {
		_, isHosting := a.(*messaging.HostedMailboxRole)
		r.hosting = r.hosting || isHosting
	}
	r.q = r.q.WithAction(actions...)
	return r
}
func (r *recordingQuery) Find(ctx *astral.Context) ([]*authapi.SignedContract, error) {
	if r.hosting {
		r.f.record(&messaging.HostedMailboxRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(r.subject)}})
	}
	return r.q.Find(ctx)
}

func (f *fakeAuth) record(action authapi.Authorizable) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, action)
}

// questions answers every action the authority was asked about, in order.
func (f *fakeAuth) questions() []authapi.Authorizable {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]authapi.Authorizable(nil), f.asked...)
}

type bufWriteCloser struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *bufWriteCloser) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *bufWriteCloser) Close() error { return nil }

func (b *bufWriteCloser) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// receiveAnswer answers the first object the module wrote to w.
//
// why it decodes until a whole object arrives and not until w is non-empty: a
// sender writes the type and the payload in separate writes, and a snapshot
// taken between them decodes to EOF.
func receiveAnswer(t *testing.T, w *bufWriteCloser) astral.Object {
	t.Helper()

	deadline := time.Now().Add(3 * time.Second)
	for {
		obj, err := channel.NewReceiver(bytes.NewReader([]byte(w.String()))).Receive()
		switch {
		case err == nil:
			return obj
		case !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF):
			t.Fatalf("receive answer: %v", err)
		case time.Now().After(deadline):
			t.Fatal("no answer")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// testRouterModuleWithAuth builds the router over an authority that answers
// every question but hosting as the test says.
func testRouterModuleWithAuth(t *testing.T, auth *fakeAuth) *Module {
	t.Helper()

	mod := testMessagingModule(t)
	auth.Module = authorityOf(mod)
	mod.Auth = auth
	mod.config.DeliveryTimeout = time.Second

	return mod
}

// inFlight is a query from a stranger as it arrives over a link, the way
// mod/nodes stamps one: a delivery from another node's send path.
func inFlight(target *astral.Identity, qs string) *astral.InFlightQuery {
	q := astral.Launch(astral.NewQuery(astral.GenerateIdentity(), target, qs))
	q.Extra.Set("origin", astral.OriginNetwork)
	return q
}

// A participant is a mailbox and not a service: the one query it answers
// delivers a message, and every other path reads as a target that is not there.
func TestRouteQueryRefusesAnyOtherPath(t *testing.T) {
	mod := testRouterModuleWithAuth(t, &fakeAuth{allow: true})
	participant := hostedParticipant(t, mod)

	for _, path := range []string{"chat", "", messaging.MethodMessage + ".x"} {
		_, err := mod.RouteQuery(mod.ctx, inFlight(participant, path), &bufWriteCloser{})
		if !errors.Is(err, &astral.ErrRouteNotFound{}) {
			t.Fatalf("route %q: got %v, want route not found", path, err)
		}
	}
}
