package swarmstate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// awaitTimeout bounds every wait of a test on Await.
const awaitTimeout = 5 * time.Second

// stepClock is the clock of Await that a test moves: at records each time
// Await waits for, and step passes all of them.
type stepClock struct {
	waits chan time.Time
	fire  chan time.Time
}

func newStepClock() *stepClock {
	return &stepClock{waits: make(chan time.Time, 4), fire: make(chan time.Time)}
}

func (c *stepClock) at(t time.Time) <-chan time.Time {
	c.waits <- t
	return c.fire
}

// wait returns the next time Await started to wait for.
func (c *stepClock) wait(t *testing.T) time.Time {
	t.Helper()
	select {
	case deadline := <-c.waits:
		return deadline
	case <-time.After(awaitTimeout):
		t.Fatal("Await started no wait")
		return time.Time{}
	}
}

func (c *stepClock) step() { close(c.fire) }

// progressLog is a progress func that records each answer it is passed.
type progressLog chan astral.Object

func newProgressLog() progressLog { return make(progressLog, 16) }

func (p progressLog) report(obj astral.Object) { p <- obj }

// next returns the next answer reported.
func (p progressLog) next(t *testing.T) astral.Object {
	t.Helper()
	select {
	case obj := <-p:
		return obj
	case <-time.After(awaitTimeout):
		t.Fatal("Await reported no answer")
		return nil
	}
}

// ids returns the IDs of the answers reported so far, in order.
func (p progressLog) ids(t *testing.T) []astral.ObjectID {
	t.Helper()
	var ids []astral.ObjectID
	for len(p) > 0 {
		ids = append(ids, *mustID(t, <-p))
	}
	return ids
}

// awaited is what one call of Await returned.
type awaited struct {
	out Outcome
	err error
}

// awaitAsync runs Await and returns where its result arrives.
func awaitAsync(ctx *astral.Context, s *Store, req *astral.ObjectID, progress func(astral.Object)) <-chan awaited {
	done := make(chan awaited, 1)
	go func() {
		out, err := s.Await(ctx, req, progress)
		done <- awaited{out, err}
	}()
	return done
}

func receive(t *testing.T, done <-chan awaited) awaited {
	t.Helper()
	select {
	case a := <-done:
		return a
	case <-time.After(awaitTimeout):
		t.Fatal("Await did not return")
		return awaited{}
	}
}

// awaitFixture is a store of the swarm of u, with m a member, holding a
// request m filed for app.
type awaitFixture struct {
	s          *Store
	u, m, app  key
	req        *astral.ObjectID
	clock      *stepClock
	progress   progressLog
	background *astral.Context
}

func newAwaitFixture(t *testing.T) *awaitFixture {
	t.Helper()
	u, m, app := newKey(), newKey(), newKey()
	f := &awaitFixture{
		s: anchoredStore(t, u, m), u: u, m: m, app: app,
		clock: newStepClock(), progress: newProgressLog(), background: astral.NewContext(nil),
	}
	f.s.at = f.clock.at
	f.req = f.add(t, requestOpenFor(t, m, app.id, user.RequestTimeout))
	return f
}

// add adds each entry and returns the ID of the last one.
func (f *awaitFixture) add(t *testing.T, objs ...astral.Object) *astral.ObjectID {
	t.Helper()
	var id *astral.ObjectID
	for _, obj := range objs {
		var err error
		if id, err = f.s.Add(f.background, obj); err != nil {
			t.Fatalf("add %v: %v", obj.ObjectType(), err)
		}
	}
	return id
}

// contractFor returns a contract from issuer to subject for action that names
// req as RequestID, signed by both.
func contractFor(t *testing.T, issuer, subject key, action string, req *astral.ObjectID) *auth.SignedContract {
	t.Helper()
	c := proposedContract(issuer, subject)
	c.Permits[0].Action = astral.String8(action)
	c.RequestID = req
	return signContract(t, c, issuer, subject)
}

func assertIDs(t *testing.T, what string, got []astral.ObjectID, want ...astral.Object) {
	t.Helper()
	var wantIDs []astral.ObjectID
	for _, obj := range want {
		wantIDs = append(wantIDs, *mustID(t, obj))
	}
	if !slices.Equal(got, wantIDs) {
		t.Errorf("%v %v, want %v", what, got, wantIDs)
	}
}

func assertResult(t *testing.T, a awaited, want astral.Object) {
	t.Helper()
	if a.err != nil || a.out.Expired || a.out.Result == nil {
		t.Fatalf("Await = %+v, %v; want the result", a.out, a.err)
	}
	if *mustID(t, a.out.Result) != *mustID(t, want) {
		t.Errorf("result %v, want %v", mustID(t, a.out.Result), mustID(t, want))
	}
}

// TestAwaitReturnsExistingResult checks each request kind against the result
// that answers it: the result in the set ends the call at once, after the
// answers stored before it.
func TestAwaitReturnsExistingResult(t *testing.T) {
	x := newKey()
	tests := []struct {
		name    string
		request func(t *testing.T, f *awaitFixture) astral.Object
		result  func(t *testing.T, f *awaitFixture, req *astral.ObjectID) astral.Object
	}{
		{"ContractRequest",
			func(t *testing.T, f *awaitFixture) astral.Object {
				return requestOpenFor(t, f.m, x.id, user.RequestTimeout)
			},
			func(t *testing.T, f *awaitFixture, req *astral.ObjectID) astral.Object {
				return contractFor(t, f.m, x, otherAction, req)
			}},
		{"ExpelRequest",
			func(t *testing.T, f *awaitFixture) astral.Object { return expelRequest(t, f.m, x.id) },
			func(t *testing.T, f *awaitFixture, req *astral.ObjectID) astral.Object {
				return expulsionFor(t, f.u, x.id, req)
			}},
		{"JoinRequest",
			func(t *testing.T, f *awaitFixture) astral.Object { return joinRequest(t, f.m, x.id) },
			func(t *testing.T, f *awaitFixture, req *astral.ObjectID) astral.Object {
				return membershipFor(t, f.u, x, req)
			}},
		{"ModuleRequest",
			func(t *testing.T, f *awaitFixture) astral.Object { return moduleRequest(t, f.m) },
			func(t *testing.T, f *awaitFixture, req *astral.ObjectID) astral.Object {
				return moduleResult(t, f.m, req)
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAwaitFixture(t)
			req := f.add(t, tt.request(t, f))
			ok, result := approval(t, f.u, req), tt.result(t, f, req)
			f.add(t, ok, result)

			out, err := f.s.Await(f.background, req, f.progress.report)
			assertResult(t, awaited{out, err}, result)
			assertIDs(t, "progress", f.progress.ids(t), ok)
			if len(f.clock.waits) != 0 {
				t.Error("Await waited for the timeout with the result in the set")
			}
		})
	}
}

// TestAwaitSubscribesBeforeReading adds the result while Await reads the set
// and fails if Await misses it.
func TestAwaitSubscribesBeforeReading(t *testing.T) {
	f := newAwaitFixture(t)
	ok := approval(t, f.u, f.req)
	f.add(t, ok)
	result := contractFor(t, f.m, f.app, otherAction, f.req)

	// why the approval adds it: progress runs while Await walks the set it
	// read, so the result enters after the read and before any later step.
	added := false
	progress := func(obj astral.Object) {
		if !added {
			added = true
			f.add(t, result)
		}
	}
	ctx, cancel := f.background.WithTimeout(awaitTimeout)
	defer cancel()
	out, err := f.s.Await(ctx, f.req, progress)
	assertResult(t, awaited{out, err}, result)
}

// TestAwaitStreamsProgressInOrder checks that the answers to the request,
// stored before the call and added during it, arrive in insertion order and
// that a result added after a Decline still ends the call.
func TestAwaitStreamsProgressInOrder(t *testing.T) {
	f := newAwaitFixture(t)
	ok := approval(t, f.u, f.req)
	f.add(t, ok)
	done := awaitAsync(f.background, f.s, f.req, f.progress.report)
	f.clock.wait(t)

	other := f.add(t, contractRequest(t, f.m))
	c := proposedContract(f.m, f.app)
	c.RequestID = f.req
	p := proposal(t, f.m, c)
	otherC := proposedContract(f.m, f.app)
	otherC.RequestID = other
	otherP := proposal(t, f.m, otherC)
	no := decline(t, f.m, f.req)
	sigM, sigApp := partySig(t, f.m, p), partySig(t, f.app, p)
	result := contractFor(t, f.m, f.app, otherAction, f.req)
	f.add(t, no, approval(t, f.u, other), p, otherP, partySig(t, f.m, otherP), sigM, sigApp, result)

	assertResult(t, receive(t, done), result)
	assertIDs(t, "progress", f.progress.ids(t), ok, no, p, sigM, sigApp)
}

func TestAwaitExpiredAfterTimeout(t *testing.T) {
	f := newAwaitFixture(t)
	done := awaitAsync(f.background, f.s, f.req, f.progress.report)

	stored, _ := f.s.Get(f.req)
	timeout := stored.(*user.SignedContractRequest).Timeout.Time()
	if deadline := f.clock.wait(t); !deadline.Equal(timeout) {
		t.Errorf("Await waits until %v, want the request's timeout %v", deadline, timeout)
	}
	// note: the answer proves the call still waits before the clock moves.
	ok := approval(t, f.u, f.req)
	f.add(t, ok)
	if got := f.progress.next(t); *mustID(t, got) != *mustID(t, ok) {
		t.Fatalf("progress %v, want the approval", got.ObjectType())
	}
	f.clock.step()

	a := receive(t, done)
	if a.err != nil || !a.out.Expired || a.out.Result != nil {
		t.Errorf("Await = %+v, %v; want expired with no result", a.out, a.err)
	}
}

// TestAwaitPrefersQueuedResultAtExpiry holds progress on an Approval while a
// Decline, and in one case the result after it, are added and the Timeout
// passes, so the queued entries and the expiry are both ready when Await
// reads on. Await must pass the queued Decline to progress, and return the
// queued result instead of Expired.
//
// why 50 runs: select picks at random among ready cases, so one run catches
// an Await that does not read the queue at expiry only half the time.
// why the Decline before the result: an answer is often queued ahead of the
// result, so Await must read past it.
func TestAwaitPrefersQueuedResultAtExpiry(t *testing.T) {
	for _, tt := range []struct {
		name   string
		result bool
	}{{"DeclineThenResult", true}, {"DeclineOnly", false}} {
		t.Run(tt.name, func(t *testing.T) {
			for run := range 50 {
				f := newAwaitFixture(t)
				held, release := make(chan struct{}), make(chan struct{})
				first := true
				progress := func(obj astral.Object) {
					if first {
						first = false
						close(held)
						<-release
					}
					f.progress.report(obj)
				}
				done := awaitAsync(f.background, f.s, f.req, progress)
				f.clock.wait(t)
				ok := approval(t, f.u, f.req)
				f.add(t, ok)
				select {
				case <-held:
				case <-time.After(awaitTimeout):
					t.Fatal("Await reported no answer")
				}
				no, result := decline(t, f.m, f.req), contractFor(t, f.m, f.app, otherAction, f.req)
				f.add(t, no)
				if tt.result {
					f.add(t, result)
				}
				f.clock.step()
				close(release)

				a := receive(t, done)
				if tt.result {
					if a.out.Expired {
						t.Fatalf("run %v: Await expired with the result queued before the Timeout", run)
					}
					assertResult(t, a, result)
				} else if a.err != nil || !a.out.Expired || a.out.Result != nil {
					t.Fatalf("run %v: Await = %+v, %v; want expired with no result", run, a.out, a.err)
				}
				assertIDs(t, fmt.Sprintf("run %v: progress", run), f.progress.ids(t), ok, no)
			}
		})
	}
}

// TestAwaitPastTimeoutExpiresAtOnce checks the default clock: a request whose
// timeout has passed expires without a wait.
func TestAwaitPastTimeoutExpiresAtOnce(t *testing.T) {
	u, m := newKey(), newKey()
	s := anchoredStore(t, u, m)
	r := user.NewContractRequest(m.id, newKey().id, []*auth.Permit{{Action: astral.String8(otherAction)}})
	r.FiledAt = astral.Time(time.Now().Add(-2 * user.RequestTimeout))
	r.Timeout = user.RequestDeadline(r.FiledAt)
	req, err := s.Add(astral.NewContext(nil), &user.SignedContractRequest{ContractRequest: r, FiledBySig: sign(t, m, r)})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := astral.NewContext(nil).WithTimeout(awaitTimeout)
	defer cancel()
	out, err := s.Await(ctx, req, func(astral.Object) {})
	if err != nil || !out.Expired {
		t.Errorf("Await = %+v, %v; want expired", out, err)
	}
}

func TestAwaitCtxCancel(t *testing.T) {
	f := newAwaitFixture(t)
	ctx, cancel := f.background.WithCancel()
	done := awaitAsync(ctx, f.s, f.req, f.progress.report)
	f.clock.wait(t)
	cancel()

	a := receive(t, done)
	if !errors.Is(a.err, context.Canceled) || a.out != (Outcome{}) {
		t.Errorf("Await = %+v, %v; want no outcome and %v", a.out, a.err, context.Canceled)
	}
}

// TestAwaitSecondCallReattaches checks that a call after a cancelled one
// reports the answers again and returns the result added in between.
func TestAwaitSecondCallReattaches(t *testing.T) {
	f := newAwaitFixture(t)
	ok := approval(t, f.u, f.req)
	f.add(t, ok)
	ctx, cancel := f.background.WithCancel()
	done := awaitAsync(ctx, f.s, f.req, f.progress.report)
	f.clock.wait(t)
	cancel()
	if a := receive(t, done); !errors.Is(a.err, context.Canceled) {
		t.Fatalf("first Await: %v, want %v", a.err, context.Canceled)
	}
	assertIDs(t, "first progress", f.progress.ids(t), ok)

	no, result := decline(t, f.m, f.req), contractFor(t, f.m, f.app, otherAction, f.req)
	f.add(t, no, result)
	out, err := f.s.Await(f.background, f.req, f.progress.report)
	assertResult(t, awaited{out, err}, result)
	assertIDs(t, "second progress", f.progress.ids(t), ok, no)
}

// TestAwaitResultNamesRequestSubject checks that only a contract for the
// identity the request names ends it: the approver's link to the filing
// host, and an expulsion that names a contract request, do not.
func TestAwaitResultNamesRequestSubject(t *testing.T) {
	f := newAwaitFixture(t)
	hostLink := contractFor(t, f.u, f.m, otherAction, f.req)
	result := contractFor(t, f.m, f.app, otherAction, f.req)
	f.add(t, hostLink, expulsionFor(t, f.u, f.app.id, f.req), result)

	out, err := f.s.Await(f.background, f.req, f.progress.report)
	assertResult(t, awaited{out, err}, result)
}

// openWait reports whether Await on req, with every entry the set holds
// read, still waits: it ends only at ctx's short deadline.
func openWait(f *awaitFixture, req *astral.ObjectID) bool {
	ctx, cancel := f.background.WithTimeout(50 * time.Millisecond)
	defer cancel()
	_, err := f.s.Await(ctx, req, f.progress.report)
	return errors.Is(err, context.DeadlineExceeded)
}

// TestAwaitForAnAppEndsOnlyOnItsHostsLink checks that the request a host filed
// for an app ends only on the host's link to the app: another member's own
// contract to the app that names the request leaves the wait open.
func TestAwaitForAnAppEndsOnlyOnItsHostsLink(t *testing.T) {
	f := newAwaitFixture(t)
	other := newKey()
	f.add(t, membership(t, f.u, other))

	f.add(t, contractFor(t, other, f.app, otherAction, f.req))
	if !openWait(f, f.req) {
		t.Fatal("a member's own contract to the app ended the wait of the host's request")
	}

	link := contractFor(t, f.m, f.app, otherAction, f.req)
	f.add(t, link)
	out, err := f.s.Await(f.background, f.req, f.progress.report)
	assertResult(t, awaited{out, err}, link)
}

// TestAwaitForANodesOwnRequestEndsOnAnApproversContract checks that a request
// a node filed for itself ends on the contract an approver issues to it.
func TestAwaitForANodesOwnRequestEndsOnAnApproversContract(t *testing.T) {
	f := newAwaitFixture(t)
	own := f.add(t, requestOpenFor(t, f.m, f.m.id, user.RequestTimeout))

	result := contractFor(t, f.u, f.m, otherAction, own)
	f.add(t, result)
	out, err := f.s.Await(f.background, own, f.progress.report)
	assertResult(t, awaited{out, err}, result)
}

// TestResultMatchedByIssuerWhenNoSubject: a contract request whose kind names
// no subject, only the issuer, ends on a contract from that issuer that names
// it, whatever its Subject; a contract from another issuer, or one that names
// another request, does not end it.
func TestResultMatchedByIssuerWhenNoSubject(t *testing.T) {
	host, other, app := newKey(), newKey(), newKey()
	req := mustID(t, astral.NewString8("request"))
	r := &request{id: req, issuer: host.id, result: ResultContract}

	if !r.isResult(Kinds{}, contractFor(t, host, app, otherAction, req)) {
		t.Error("the issuer's contract that names the request does not end it")
	}
	if r.isResult(Kinds{}, contractFor(t, other, app, otherAction, req)) {
		t.Error("another issuer's contract ended the request")
	}
	if r.isResult(Kinds{}, contractFor(t, host, app, otherAction, mustID(t, astral.NewString8("another")))) {
		t.Error("the issuer's contract for another request ended the request")
	}
}

// TestKindWithNoPartyRefused: a contract request whose kind names neither a
// subject nor an issuer ends on no contract, so not every contract that
// names the request is its result.
func TestKindWithNoPartyRefused(t *testing.T) {
	issuer, subject := newKey(), newKey()
	req := mustID(t, astral.NewString8("request"))
	r := &request{id: req, result: ResultContract}

	if r.isResult(Kinds{}, contractFor(t, issuer, subject, otherAction, req)) {
		t.Fatal("a contract ended a request that names no party")
	}
}

func TestAwaitRefusesUnknownRequest(t *testing.T) {
	f := newAwaitFixture(t)
	answer := f.add(t, approval(t, f.u, f.req))
	unknown := mustID(t, contractRequest(t, f.m))
	for _, req := range []*astral.ObjectID{nil, unknown, answer} {
		if _, err := f.s.Await(f.background, req, f.progress.report); !errors.Is(err, ErrNoRequest) {
			t.Errorf("Await(%v): %v, want %v", req, err, ErrNoRequest)
		}
	}
}

// heldHook holds the OnAdded hook of the entry id until release closes, then
// records that the hook finished.
type heldHook struct {
	id       astral.ObjectID
	entered  chan struct{}
	release  chan struct{}
	finished atomic.Bool
}

func newHeldHook(t *testing.T, obj astral.Object) *heldHook {
	return &heldHook{id: *mustID(t, obj), entered: make(chan struct{}), release: make(chan struct{})}
}

func (h *heldHook) hook(id *astral.ObjectID, _ astral.Object) {
	if *id != h.id {
		return
	}
	close(h.entered)
	<-h.release
	h.finished.Store(true)
}

// TestAwaitReturnsResultAfterItsHooks checks that a result returns only once
// the OnAdded hooks of the result have run: when it is added during the wait,
// and when it is in the set with its hooks still running as Await reads.
func TestAwaitReturnsResultAfterItsHooks(t *testing.T) {
	for _, tt := range []struct {
		name   string
		during bool
	}{{"AddedDuringWait", true}, {"HooksRunningAtRead", false}} {
		t.Run(tt.name, func(t *testing.T) {
			f := newAwaitFixture(t)
			result := contractFor(t, f.m, f.app, otherAction, f.req)
			held := newHeldHook(t, result)
			f.s.OnAdded(held.hook)

			var done <-chan awaited
			if tt.during {
				done = awaitAsync(f.background, f.s, f.req, f.progress.report)
				f.clock.wait(t)
			}
			addErr := make(chan error, 1)
			go func() {
				_, err := f.s.Add(f.background, result)
				addErr <- err
			}()
			select {
			case <-held.entered:
			case err := <-addErr:
				t.Fatalf("Add: %v; want it held in the hook", err)
			case <-time.After(awaitTimeout):
				t.Fatal("Add ran no hook")
			}
			if !tt.during {
				done = awaitAsync(f.background, f.s, f.req, f.progress.report)
			}

			// note: a wrong Await returns at once, while the hook is held.
			select {
			case a := <-done:
				t.Fatalf("Await = %+v, %v before the hooks of its result ran", a.out, a.err)
			case <-time.After(50 * time.Millisecond):
			}
			close(held.release)
			assertResult(t, receive(t, done), result)
			if !held.finished.Load() {
				t.Error("Await returned before the hooks of its result ran")
			}
			if err := <-addErr; err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestAwaitReturnsResultLoadOrRescanIndexed checks that a result written
// outside Add returns: Load fires no hooks, and Rescan fires them, so neither
// leaves the result waiting on hooks.
func TestAwaitReturnsResultLoadOrRescanIndexed(t *testing.T) {
	for _, tt := range []struct {
		name   string
		rescan bool
	}{{"Load", false}, {"Rescan", true}} {
		t.Run(tt.name, func(t *testing.T) {
			u, m, app := newKey(), newKey(), newKey()
			files := newMemFiles()
			putEntry(t, files, membership(t, u, m))
			req := putEntry(t, files, requestOpenFor(t, m, app.id, user.RequestTimeout))
			result := contractFor(t, m, app, otherAction, req)
			if !tt.rescan {
				putEntry(t, files, result)
			}
			s := New(files, testKinds(), verifyEntry, AdmitAnchored(testKinds(), u.id, verifySig))
			ctx, cancel := astral.NewContext(nil).WithTimeout(awaitTimeout)
			defer cancel()
			if err := s.Load(ctx); err != nil {
				t.Fatal(err)
			}
			if tt.rescan {
				putEntry(t, files, result)
				if err := s.Rescan(ctx); err != nil {
					t.Fatal(err)
				}
			}

			out, err := s.Await(ctx, req, func(astral.Object) {})
			assertResult(t, awaited{out, err}, result)
		})
	}
}
