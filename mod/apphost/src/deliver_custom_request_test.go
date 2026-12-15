package apphost

import (
	"slices"
	"sync"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// courierHost is a filing host whose deliveries call a fake app. Each call
// is sent on calls and answered by answer; each wait a courier asks for is
// sent on waits and ends when the test sends on fire.
type courierHost struct {
	*filingHost
	d     *deliveries
	ctx   *astral.Context
	calls chan *apphostapi.RequestAnsweredMsg
	waits chan time.Duration
	fire  chan time.Time

	mu     sync.Mutex
	acking bool
	now    time.Time // zero: the real clock
}

func newCourierHost(t *testing.T) *courierHost {
	t.Helper()
	h := &courierHost{
		filingHost: newFilingHost(t),
		calls:      make(chan *apphostapi.RequestAnsweredMsg, 16),
		waits:      make(chan time.Duration, 16),
		fire:       make(chan time.Time),
	}
	d := newDeliveries(h.mod)
	d.call = func(_ *astral.Context, _ *astral.Identity, msg *apphostapi.RequestAnsweredMsg) bool {
		h.calls <- msg
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.acking
	}
	d.after = func(dur time.Duration) <-chan time.Time {
		h.waits <- dur
		return h.fire
	}
	d.now = func() time.Time {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.now.IsZero() {
			return time.Now()
		}
		return h.now
	}
	h.d, h.mod.deliveries = d, d
	ctx, cancel := astral.NewContext(nil).WithCancel()
	t.Cleanup(cancel)
	h.ctx = ctx
	return h
}

// ack sets whether the fake app acks the calls from now on.
func (h *courierHost) ack(ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.acking = ok
}

// setNow sets the clock of the couriers.
func (h *courierHost) setNow(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = now
}

// nextCall returns the next call of a courier.
func (h *courierHost) nextCall(t *testing.T) *apphostapi.RequestAnsweredMsg {
	t.Helper()
	select {
	case msg := <-h.calls:
		return msg
	case <-time.After(10 * time.Second):
		t.Fatal("no courier called the app")
	}
	return nil
}

// noCall fails if a courier calls the app within watch.
func (h *courierHost) noCall(t *testing.T, why string) {
	t.Helper()
	select {
	case msg := <-h.calls:
		t.Fatalf("%s: a courier called the app with %v of %v; want no call", why, msg.Outcome, msg.RequestID)
	case <-time.After(200 * time.Millisecond):
	}
}

// nextWait returns the next wait a courier asks for.
func (h *courierHost) nextWait(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-h.waits:
		return d
	case <-time.After(10 * time.Second):
		t.Fatal("no courier waited")
	}
	return 0
}

// awaitDelivery waits until the database holds the delivery of id, and
// returns it.
func (h *courierHost) awaitDelivery(t *testing.T, id *astral.ObjectID) *dbRequestDelivery {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if row := h.delivery(t, id); row != nil {
			return row
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no delivery of %v recorded", id)
	return nil
}

// running returns the requests whose courier runs.
func (h *courierHost) running() (ids []string) {
	h.d.mu.Lock()
	defer h.d.mu.Unlock()
	for id := range h.d.couriers {
		ids = append(ids, id.String())
	}
	slices.Sort(ids)
	return ids
}

// closedBy returns the request self filed for app, the user's approval of
// it and self's approved result of it.
func closedBy(t *testing.T, self, owner, app *astral.Identity) (*apphostapi.SignedCustomRequest, *user.SignedApproval, *apphostapi.SignedCustomRequestResult) {
	t.Helper()
	req := fileFor(self, app, "payload")
	approval := idApproval(owner, entryID(t, req))
	return req, approval, resultOf(self, entryID(t, req), entryID(t, approval), apphostapi.CustomApproved)
}

// awaitResults answers SwarmAwait with the result in results of the request,
// with ErrRequestExpired for a request in expired, and waits for the end of
// ctx for any other.
func awaitResults(results map[astral.ObjectID]astral.Object, expired ...*astral.ObjectID) func(*astral.Context, *astral.ObjectID, func(astral.Object)) (astral.Object, error) {
	return func(ctx *astral.Context, id *astral.ObjectID, _ func(astral.Object)) (astral.Object, error) {
		if r, ok := results[*id]; ok {
			return r, nil
		}
		if slices.ContainsFunc(expired, id.IsEqual) {
			return nil, usermod.ErrRequestExpired
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
}

// TestCallbackAckRecordsDelivery: a courier calls the app with the request's
// ID, its outcome, the result and the answer the result names, and the app's
// ack records the delivery by callback.
func TestCallbackAckRecordsDelivery(t *testing.T) {
	h := newCourierHost(t)
	req, approval, result := closedBy(t, h.self, h.user.owner, h.app)
	id := entryID(t, req)
	h.user.seeded = []astral.Object{req, approval, result}
	h.user.await = awaitResults(map[astral.ObjectID]astral.Object{*id: result})
	h.ack(true)

	h.d.run(h.ctx)
	msg := h.nextCall(t)
	answer, _ := msg.Answer.(*user.SignedApproval)
	if !msg.RequestID.IsEqual(id) || msg.Outcome != apphostapi.OutcomeApproved || msg.Result == nil ||
		!entryID(t, msg.Result).IsEqual(entryID(t, result)) || answer == nil || !entryID(t, answer).IsEqual(entryID(t, approval)) {
		t.Fatalf("called with %+v; want the approved outcome of %v with its result and approval", msg, id)
	}
	if row := h.awaitDelivery(t, id); row.Via != viaCallback || row.Outcome != apphostapi.OutcomeApproved.String() || !row.App.IsEqual(h.app) {
		t.Fatalf("recorded %+v; want approved by callback for the app", row)
	}
}

// TestNoDeliveryAfterAck: once the app acked an outcome, by callback or on a
// stream, no courier calls it again: not on a poke, and not after a restart.
func TestNoDeliveryAfterAck(t *testing.T) {
	h := newCourierHost(t)
	req, approval, result := closedBy(t, h.self, h.user.owner, h.app)
	streamed, sApproval, sResult := closedBy(t, h.self, h.user.owner, h.app)
	streamed.DisplayText = "streamed"
	sApproval = idApproval(h.user.owner, entryID(t, streamed))
	sResult = resultOf(h.self, entryID(t, streamed), entryID(t, sApproval), apphostapi.CustomApproved)
	id := entryID(t, req)
	h.user.seeded = []astral.Object{req, approval, result, streamed, sApproval, sResult}
	h.user.await = awaitResults(map[astral.ObjectID]astral.Object{*id: result, *entryID(t, streamed): sResult})
	if err := h.mod.db.RecordDelivery(entryID(t, streamed), h.app, apphostapi.OutcomeApproved, viaStream); err != nil {
		t.Fatalf("record the stream's delivery: %v", err)
	}
	h.ack(true)

	h.d.run(h.ctx)
	if msg := h.nextCall(t); !msg.RequestID.IsEqual(id) {
		t.Fatalf("called with %v; want only the request without a delivery", msg.RequestID)
	}
	h.awaitDelivery(t, id)
	h.d.poke(h.app)
	h.noCall(t, "a poke after the ack")

	restarted := newDeliveries(h.mod)
	restarted.call, restarted.after = h.d.call, h.d.after
	restarted.run(h.ctx)
	h.noCall(t, "a restart after the acks")
	if len(restarted.couriers) != 0 {
		t.Fatalf("%d couriers run after the restart; want none", len(restarted.couriers))
	}
}

// TestDeliveryBackoffSchedule: after each failed call a courier waits 5 s,
// 15 s and 60 s, then 5 minutes each time, and calls again.
func TestDeliveryBackoffSchedule(t *testing.T) {
	h := newCourierHost(t)
	req, approval, result := closedBy(t, h.self, h.user.owner, h.app)
	h.user.seeded = []astral.Object{req, approval, result}
	h.user.await = awaitResults(map[astral.ObjectID]astral.Object{*entryID(t, req): result})

	h.d.run(h.ctx)
	for i, want := range []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute, 5 * time.Minute} {
		h.nextCall(t)
		if got := h.nextWait(t); got != want {
			t.Fatalf("wait after failed call %d: %v; want %v", i+1, got, want)
		}
		h.fire <- time.Now()
	}
	h.nextCall(t)
}

// TestDeliveryStopsAtGrace: a courier waits no later than 24 hours after the
// Timeout, and stops calling once they have passed.
func TestDeliveryStopsAtGrace(t *testing.T) {
	h := newCourierHost(t)
	req := fileFor(h.self, h.app, "payload")
	id := entryID(t, req)
	h.user.seeded = []astral.Object{req}
	h.user.await = awaitResults(nil, id)
	until := req.Timeout.Time().Add(deliveryGrace)
	h.setNow(until.Add(-2 * time.Second))

	h.d.run(h.ctx)
	if msg := h.nextCall(t); msg.Outcome != apphostapi.OutcomeExpired {
		t.Fatalf("called with %v; want expired", msg.Outcome)
	}
	if got := h.nextWait(t); got != 2*time.Second {
		t.Fatalf("waited %v after the failed call; want the 2 s left of the grace", got)
	}
	h.setNow(until)
	h.fire <- until
	h.noCall(t, "the end of the grace")
	if got := h.running(); len(got) != 0 {
		t.Fatalf("couriers of %v run after the grace; want none", got)
	}
}

// TestExpiredDeliveredByTimer: a courier of an open request calls the app
// with expired, no result and no answer once the request's wait ends at its
// Timeout.
func TestExpiredDeliveredByTimer(t *testing.T) {
	h := newCourierHost(t)
	req := fileFor(h.self, h.app, "payload")
	id := entryID(t, req)
	h.user.seeded = []astral.Object{req}
	timeout := make(chan struct{})
	h.user.await = func(ctx *astral.Context, _ *astral.ObjectID, _ func(astral.Object)) (astral.Object, error) {
		select {
		case <-timeout:
			return nil, usermod.ErrRequestExpired
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	h.ack(true)

	h.d.run(h.ctx)
	h.noCall(t, "an open request")
	close(timeout)
	msg := h.nextCall(t)
	if !msg.RequestID.IsEqual(id) || msg.Outcome != apphostapi.OutcomeExpired || msg.Result != nil || msg.Answer != nil {
		t.Fatalf("called with %+v; want expired with no result and no answer", msg)
	}
	if row := h.awaitDelivery(t, id); row.Outcome != apphostapi.OutcomeExpired.String() || row.Via != viaCallback {
		t.Fatalf("recorded %+v; want expired by callback", row)
	}
}

// TestDeliveryResumesAfterRestart: run delivers the result of a request this
// node filed and the expiry of a lapsed one, and waits for the outcome of an
// open one. It skips a delivered request, a request past its grace and a
// request another node filed.
func TestDeliveryResumesAfterRestart(t *testing.T) {
	h := newCourierHost(t)
	approved, approval, result := closedBy(t, h.self, h.user.owner, h.app)
	lapsed := fileFor(h.self, h.app, "lapsed")
	lapsed.FiledAt = astral.Time(time.Now().Add(-2 * user.RequestTimeout))
	lapsed.Timeout = user.RequestDeadline(lapsed.FiledAt)
	open := fileFor(h.self, h.app, "open")
	delivered := fileFor(h.self, h.app, "delivered")
	old := fileFor(h.self, h.app, "old")
	old.FiledAt = astral.Time(time.Now().Add(-deliveryGrace - 2*user.RequestTimeout))
	old.Timeout = user.RequestDeadline(old.FiledAt)
	foreign := fileFor(astral.GenerateIdentity(), h.app, "foreign")
	h.user.seeded = []astral.Object{approved, approval, result, lapsed, open, delivered, old, foreign}
	h.user.await = awaitResults(map[astral.ObjectID]astral.Object{*entryID(t, approved): result},
		entryID(t, lapsed), entryID(t, delivered), entryID(t, old), entryID(t, foreign))
	if err := h.mod.db.RecordDelivery(entryID(t, delivered), h.app, apphostapi.OutcomeExpired, viaCallback); err != nil {
		t.Fatalf("record: %v", err)
	}
	h.ack(true)

	h.d.run(h.ctx)
	got := map[string]apphostapi.RequestOutcome{}
	for range 2 {
		msg := h.nextCall(t)
		got[msg.RequestID.String()] = msg.Outcome
	}
	h.noCall(t, "the rest of the requests")
	want := map[string]apphostapi.RequestOutcome{
		entryID(t, approved).String(): apphostapi.OutcomeApproved,
		entryID(t, lapsed).String():   apphostapi.OutcomeExpired,
	}
	for id, outcome := range want {
		if got[id] != outcome {
			t.Fatalf("delivered %v; want %v", got, want)
		}
	}
	h.awaitDelivery(t, entryID(t, lapsed))
	h.awaitDelivery(t, entryID(t, approved))
	if r := h.running(); !slices.Equal(r, []string{entryID(t, open).String()}) {
		t.Fatalf("couriers run for %v; want the open request alone", r)
	}
}

// TestHandlerRegistrationPokesWorker: a courier waiting after a failed call
// calls the app at once when the app registers a handler.
func TestHandlerRegistrationPokesWorker(t *testing.T) {
	h := newCourierHost(t)
	h.authority.Add(authmod.Func[*auth.ServeAppsAction](func(*astral.Context, *auth.ServeAppsAction) bool { return true }))
	req, approval, result := closedBy(t, h.self, h.user.owner, h.app)
	id := entryID(t, req)
	h.user.seeded = []astral.Object{req, approval, result}
	h.user.await = awaitResults(map[astral.ObjectID]astral.Object{*id: result})

	h.d.run(h.ctx)
	h.nextCall(t)
	if got := h.nextWait(t); got != 5*time.Second {
		t.Fatalf("waited %v; want 5 s", got)
	}
	h.ack(true)
	args := query.Args{"endpoint": "tcp:127.0.0.1:1", "token": astral.NewNonce()}
	c := startAppCall(t, h.mod.OpRegisterHandler, astral.Launch(query.New(h.app, h.self, "apphost.register_handler", args)))
	if _, ok := c.next(t).(*astral.Ack); !ok {
		t.Fatal("the handler registration failed")
	}
	if msg := h.nextCall(t); !msg.RequestID.IsEqual(id) {
		t.Fatalf("called with %v after the registration; want %v", msg.RequestID, id)
	}
	h.awaitDelivery(t, id)
}

// TestWorkerSkipsAttachedStream: while the apphost.request_approval stream
// that filed a request holds it, its courier does not call the app; once the
// app leaves without an ack, the courier calls it back.
func TestWorkerSkipsAttachedStream(t *testing.T) {
	h := newCourierHost(t)
	release := make(chan struct{})
	var mu sync.Mutex
	results := map[astral.ObjectID]astral.Object{}
	h.user.await = func(ctx *astral.Context, id *astral.ObjectID, _ func(astral.Object)) (astral.Object, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		mu.Lock()
		defer mu.Unlock()
		return results[*id], nil
	}
	h.ack(true)
	h.d.run(h.ctx)

	c := requestApproval(t, h.filingHost, h.app, approvalArgs(""), []byte("payload"))
	id := c.next(t).(*astral.ObjectID)
	if r := h.running(); !slices.Equal(r, []string{id.String()}) {
		t.Fatalf("couriers run for %v; want the filed request", r)
	}
	mu.Lock()
	results[*id] = resultOf(h.self, id, id, apphostapi.CustomApproved)
	mu.Unlock()
	close(release)
	if _, ok := c.next(t).(*apphostapi.SignedCustomRequestResult); !ok {
		t.Fatal("the stream sent no result")
	}
	h.noCall(t, "a request a stream holds")

	if err := c.leave(); err != nil {
		t.Fatalf("leave: %v", err)
	}
	if msg := h.nextCall(t); !msg.RequestID.IsEqual(id) || msg.Outcome != apphostapi.OutcomeApproved {
		t.Fatalf("called with %v of %v; want approved of %v", msg.Outcome, msg.RequestID, id)
	}
	if row := h.awaitDelivery(t, id); row.Via != viaCallback {
		t.Fatalf("recorded %+v; want a delivery by callback", row)
	}
}
