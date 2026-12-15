package apphost

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authsrc "github.com/astralp2p/astrald/mod/auth/src"
	usermod "github.com/astralp2p/astrald/mod/user"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// appRequestsUser is the SwarmState of a claimed node for the app request ops.
// SwarmEach lists the seeded entries, then the requests filed through
// SwarmAdd. SwarmAwait runs await, which waits for the end of ctx when nil.
//
// note: the embedded nil interface panics on any other method.
type appRequestsUser struct {
	usermod.Module
	owner *astral.Identity
	await func(ctx *astral.Context, id *astral.ObjectID, progress func(astral.Object)) (astral.Object, error)

	mu     sync.Mutex
	seeded []astral.Object
	filed  []*apphostapi.SignedCustomRequest
	reads  int
}

func (u *appRequestsUser) Identity() *astral.Identity { return u.owner }

func (u *appRequestsUser) SwarmEach(_ *astral.Context, fn func(*astral.ObjectID, astral.Object) bool) error {
	for _, e := range u.entries() {
		id, err := astral.ResolveObjectID(e)
		if err != nil {
			return err
		}
		if !fn(id, e) {
			return nil
		}
	}
	return nil
}

func (u *appRequestsUser) SwarmGet(id *astral.ObjectID) (astral.Object, bool) {
	for _, e := range u.entries() {
		if eid, _ := astral.ResolveObjectID(e); eid.IsEqual(id) {
			return e, true
		}
	}
	return nil, false
}

func (u *appRequestsUser) SwarmAdd(_ *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
	r, ok := obj.(*apphostapi.SignedCustomRequest)
	if !ok {
		return nil, astral.NewErrUnexpectedObject(obj)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.filed = append(u.filed, r)
	return astral.ResolveObjectID(r)
}

func (u *appRequestsUser) SwarmAwait(ctx *astral.Context, id *astral.ObjectID, progress func(astral.Object)) (astral.Object, error) {
	if u.await != nil {
		return u.await(ctx, id, progress)
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

// entries returns the seeded entries and the filed requests, in order, and
// counts the read.
func (u *appRequestsUser) entries() []astral.Object {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.reads++
	out := slices.Clone(u.seeded)
	for _, r := range u.filed {
		out = append(out, r)
	}
	return out
}

// filedRequests returns the requests filed through SwarmAdd.
func (u *appRequestsUser) filedRequests() []*apphostapi.SignedCustomRequest {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.filed)
}

// read reports how many times the op read SwarmState.
func (u *appRequestsUser) read() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.reads
}

// filingHost is a module on a claimed node self over the real auth index,
// with app hosted on it, and an in-memory database.
type filingHost struct {
	mod       *Module
	authority *authsrc.Module
	user      *appRequestsUser
	self      *astral.Identity
	app       *astral.Identity
}

func newFilingHost(t *testing.T) *filingHost {
	t.Helper()
	self := astral.GenerateIdentity()
	authority, mod := hostingAuthority(t, self)
	mod.Crypto = serveAppsKeys{}
	mod.db = memoryDB(t)
	u := &appRequestsUser{owner: astral.GenerateIdentity()}
	mod.User = u
	app := astral.GenerateIdentity()
	indexContract(t, authority, self, app, hostedAppType)
	return &filingHost{mod: mod, authority: authority, user: u, self: self, app: app}
}

// memoryDB returns the module's database in memory, with every table.
func memoryDB(t *testing.T) *DB {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// note: every connection to :memory: opens its own database, so the pool
	// holds one.
	sqlDB, err := gdb.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	db := &DB{DB: gdb}
	if err := db.migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// delivery returns the delivery row of the app request id, or nil.
func (h *filingHost) delivery(t *testing.T, id *astral.ObjectID) *dbRequestDelivery {
	t.Helper()
	var rows []dbRequestDelivery
	if err := h.mod.db.Where("request_id = ?", id).Find(&rows).Error; err != nil {
		t.Fatalf("read the deliveries: %v", err)
	}
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

// appCall is the caller's end of one app request op.
type appCall struct {
	in    channel.Sender
	out   channel.Receiver
	leave func() error // closes the caller's end
}

// startAppCall routes q to op and returns the caller's end of the query.
func startAppCall(t *testing.T, op any, q *astral.InFlightQuery) *appCall {
	t.Helper()
	o, err := routing.NewOp(op)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	t.Cleanup(cancel)
	r, w := io.Pipe()
	target, err := o.RouteQuery(ctx, q, w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	t.Cleanup(func() { _ = r.Close(); _ = target.Close() })
	return &appCall{in: channel.NewSender(target), out: channel.NewReceiver(r), leave: target.Close}
}

// requestApproval starts apphost.request_approval from caller with args and
// sends the payload as one blob and eos.
//
// note: an op that refuses before it reads closes its input, so a failed
// send is not an error; the answer tells what happened.
func requestApproval(t *testing.T, h *filingHost, caller *astral.Identity, args query.Args, payload []byte) *appCall {
	t.Helper()
	c := startAppCall(t, h.mod.OpRequestApproval, astral.Launch(query.New(caller, h.self, apphostapi.MethodRequestApproval, args)))
	go func() {
		blob := astral.Blob(payload)
		if c.in.Send(&blob) == nil {
			_ = c.in.Send(&astral.EOS{})
		}
	}()
	return c
}

// next returns the next object the op sent.
func (c *appCall) next(t *testing.T) astral.Object {
	t.Helper()
	type received struct {
		obj astral.Object
		err error
	}
	got := make(chan received, 1)
	go func() {
		obj, err := c.out.Receive()
		got <- received{obj, err}
	}()
	select {
	case r := <-got:
		if r.err != nil {
			t.Fatalf("receive: %v", r.err)
		}
		return r.obj
	case <-time.After(10 * time.Second):
		t.Fatal("the op sent nothing")
	}
	return nil
}

// end waits until the op closes the query.
func (c *appCall) end(t *testing.T) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		for {
			if _, err := c.out.Receive(); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case err := <-done:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("the query ended with %v; want EOF", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the query")
	}
}

// refusal returns the text of the error_message the op answered, and waits
// until it closes the query.
func (c *appCall) refusal(t *testing.T) string {
	t.Helper()
	obj := c.next(t)
	msg, ok := obj.(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("the op answered %v; want an error_message", obj)
	}
	c.end(t)
	return msg.Error()
}

// approvalArgs returns the arguments of a request of level user with text.
func approvalArgs(text string) query.Args {
	return query.Args{"approver": string(apphostapi.ApproverUser), "display_text": text}
}

// TestRequestApprovalGates: the op refuses a query off a link, a query from a
// web origin, a caller this node does not host, an app of another host and a
// call on an unclaimed node, and reads and files no SwarmState entry.
func TestRequestApprovalGates(t *testing.T) {
	args := approvalArgs("Pay 5 EUR?")
	for name, tc := range map[string]struct {
		call func(*testing.T, *filingHost) *appCall
		want string
	}{
		"off a link": {func(t *testing.T, h *filingHost) *appCall {
			q := astral.Launch(query.New(h.app, h.self, apphostapi.MethodRequestApproval, args))
			q.Extra.Set("origin", astral.OriginNetwork)
			return startAppCall(t, h.mod.OpRequestApproval, q)
		}, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error()},
		"from a web origin": {func(t *testing.T, h *filingHost) *appCall {
			q := astral.Launch(query.New(h.app, h.self, apphostapi.MethodRequestApproval, args))
			q.Extra.Set(apphostmod.ExtraOriginWeb, "https://player.example")
			h.mod.enRoute.Set(q.Nonce, &queryEnRoute{query: q, cancel: func(error) {}})
			return startAppCall(t, h.mod.OpRequestApproval, q)
		}, astral.NewErrOriginNotAllowed("https://player.example").Error()},
		"a caller this node does not host": {func(t *testing.T, h *filingHost) *appCall {
			return requestApproval(t, h, astral.GenerateIdentity(), args, nil)
		}, auth.ErrNotPermitted.Error()},
		"an app of another host": {func(t *testing.T, h *filingHost) *appCall {
			app := astral.GenerateIdentity()
			indexContract(t, h.authority, astral.GenerateIdentity(), app, hostedAppType)
			return requestApproval(t, h, app, args, nil)
		}, auth.ErrNotPermitted.Error()},
		"an unclaimed node": {func(t *testing.T, h *filingHost) *appCall {
			h.user.owner = nil
			return requestApproval(t, h, h.app, args, nil)
		}, ErrNoUser.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			h := newFilingHost(t)
			if got := tc.call(t, h).refusal(t); got != tc.want {
				t.Fatalf("answered %q; want %q", got, tc.want)
			}
			if n := h.user.read(); n != 0 {
				t.Fatalf("a refused call read SwarmState %d times; want none", n)
			}
		})
	}
}

// TestRequestApprovalRefusesBadApproverAndPayload: an approver outside the
// two levels, a display text over 120 bytes or not printable ASCII, a timeout
// not above 0 or over an hour, a payload over 1024 bytes and an input other
// than one blob then eos are each refused, and nothing is filed.
func TestRequestApprovalRefusesBadApproverAndPayload(t *testing.T) {
	sendInput := func(c *appCall, objs ...astral.Object) {
		go func() {
			for _, o := range objs {
				if c.in.Send(o) != nil {
					return
				}
			}
		}()
	}
	start := func(t *testing.T, h *filingHost, args query.Args) *appCall {
		return startAppCall(t, h.mod.OpRequestApproval, astral.Launch(query.New(h.app, h.self, apphostapi.MethodRequestApproval, args)))
	}
	blob := func(n int) *astral.Blob { b := astral.Blob(bytes.Repeat([]byte{1}, n)); return &b }

	for name, tc := range map[string]struct {
		call func(*testing.T, *filingHost) *appCall
		want error
	}{
		"approver privileged": {func(t *testing.T, h *filingHost) *appCall {
			return requestApproval(t, h, h.app, query.Args{"approver": "privileged"}, nil)
		}, ErrInvalidApprover},
		"display text of 121 bytes": {func(t *testing.T, h *filingHost) *appCall {
			return requestApproval(t, h, h.app, approvalArgs(strings.Repeat("a", 121)), nil)
		}, ErrInvalidDisplayText},
		"display text with a newline": {func(t *testing.T, h *filingHost) *appCall {
			return requestApproval(t, h, h.app, approvalArgs("Pay\n5 EUR?"), nil)
		}, ErrInvalidDisplayText},
		"a negative timeout": {func(t *testing.T, h *filingHost) *appCall {
			return requestApproval(t, h, h.app, query.Args{"approver": "user", "timeout": astral.Duration(-time.Second)}, nil)
		}, ErrInvalidTimeout},
		"a timeout over an hour": {func(t *testing.T, h *filingHost) *appCall {
			return requestApproval(t, h, h.app, query.Args{"approver": "user", "timeout": astral.Duration(user.RequestTimeout + time.Second)}, nil)
		}, ErrInvalidTimeout},
		"a payload of 1025 bytes": {func(t *testing.T, h *filingHost) *appCall {
			c := start(t, h, approvalArgs(""))
			sendInput(c, blob(apphostapi.MaxCustomPayload+1), &astral.EOS{})
			return c
		}, ErrPayloadTooLarge},
		"two blobs": {func(t *testing.T, h *filingHost) *appCall {
			c := start(t, h, approvalArgs(""))
			sendInput(c, blob(1), blob(1), &astral.EOS{})
			return c
		}, ErrInvalidPayloadInput},
		"no blob": {func(t *testing.T, h *filingHost) *appCall {
			c := start(t, h, approvalArgs(""))
			sendInput(c, &astral.EOS{})
			return c
		}, ErrInvalidPayloadInput},
		"another object": {func(t *testing.T, h *filingHost) *appCall {
			c := start(t, h, approvalArgs(""))
			sendInput(c, &astral.Ack{}, &astral.EOS{})
			return c
		}, ErrInvalidPayloadInput},
	} {
		t.Run(name, func(t *testing.T) {
			h := newFilingHost(t)
			if got := tc.call(t, h).refusal(t); got != tc.want.Error() {
				t.Fatalf("answered %q; want %q", got, tc.want)
			}
			if filed := h.user.filedRequests(); len(filed) != 0 {
				t.Fatalf("filed %d requests; want none", len(filed))
			}
		})
	}
}

// fileFor returns an open app request self filed for app with payload.
func fileFor(self, app *astral.Identity, payload string) *apphostapi.SignedCustomRequest {
	return &apphostapi.SignedCustomRequest{CustomRequest: apphostapi.NewCustomRequest(self, app, apphostapi.ApproverUser, "", []byte(payload), 0)}
}

// TestRequestApprovalCaps: the op files at most 4 app requests for one app
// and 16 for this node within a request hour. A request filed earlier, a
// request another node filed and a contract request of this node do not
// count; a request with a result does, and so does one whose short timeout
// has passed.
func TestRequestApprovalCaps(t *testing.T) {
	t.Run("per app", func(t *testing.T) {
		h := newFilingHost(t)
		expired := fileFor(h.self, h.app, "expired")
		expired.FiledAt = astral.Time(time.Now().Add(-2 * user.RequestTimeout))
		expired.Timeout = user.RequestDeadline(expired.FiledAt)
		answered := fileFor(h.self, h.app, "answered")
		h.user.seeded = []astral.Object{
			expired, fileFor(astral.GenerateIdentity(), h.app, "other host"),
			&user.SignedContractRequest{ContractRequest: user.NewContractRequest(h.self, h.app, permits(seeObjectsType))},
			answered, resultOf(h.self, entryID(t, answered), entryID(t, answered), apphostapi.CustomApproved),
			fileFor(h.self, h.app, "1"), fileFor(h.self, h.app, "2"),
		}
		c := requestApproval(t, h, h.app, approvalArgs(""), []byte("3"))
		if _, ok := c.next(t).(*astral.ObjectID); !ok {
			t.Fatal("the fourth open request was not filed")
		}
		if got := requestApproval(t, h, h.app, approvalArgs(""), []byte("4")).refusal(t); got != ErrTooManyOpenAppRequests.Error() {
			t.Fatalf("a fifth request for the app answered %q; want %q", got, ErrTooManyOpenAppRequests)
		}
		if n := len(h.user.filedRequests()); n != 1 {
			t.Fatalf("filed %d requests; want one", n)
		}
	})

	t.Run("per node", func(t *testing.T) {
		h := newFilingHost(t)
		for i := 0; i < maxOpenAppRequests; i++ {
			h.user.seeded = append(h.user.seeded, fileFor(h.self, astral.GenerateIdentity(), "open"))
		}
		if got := requestApproval(t, h, h.app, approvalArgs(""), []byte("first")).refusal(t); got != ErrTooManyOpenAppRequests.Error() {
			t.Fatalf("a request past the node's cap answered %q; want %q", got, ErrTooManyOpenAppRequests)
		}
		if n := len(h.user.filedRequests()); n != 0 {
			t.Fatalf("filed %d requests; want none", n)
		}
	})

	t.Run("short timeouts", func(t *testing.T) {
		h := newFilingHost(t)
		args := approvalArgs("")
		args["timeout"] = "1ns"
		for i := 0; i < maxOpenAppRequestsPerApp; i++ {
			c := requestApproval(t, h, h.app, args, []byte{byte(i)})
			if _, ok := c.next(t).(*astral.ObjectID); !ok {
				t.Fatalf("request %d with a timeout of 1ns was not filed", i)
			}
		}
		if got := requestApproval(t, h, h.app, args, []byte("past")).refusal(t); got != ErrTooManyOpenAppRequests.Error() {
			t.Fatalf("a fifth request with a timeout of 1ns answered %q; want %q", got, ErrTooManyOpenAppRequests)
		}
		if n := len(h.user.filedRequests()); n != maxOpenAppRequestsPerApp {
			t.Fatalf("filed %d requests; want %d", n, maxOpenAppRequestsPerApp)
		}
	})
}

// TestRequestApprovalReattachesIdentical: a call with the approver, text and
// payload of an open request this node filed for the app re-attaches to it
// and files nothing, even past the caps. A request with this node's result,
// and calls that differ in the approver, the text or the payload, get a new
// request.
func TestRequestApprovalReattachesIdentical(t *testing.T) {
	h := newFilingHost(t)
	open := &apphostapi.SignedCustomRequest{CustomRequest: apphostapi.NewCustomRequest(h.self, h.app, apphostapi.ApproverUser, "Pay 5 EUR?", []byte("payload"), 0)}
	closed := &apphostapi.SignedCustomRequest{CustomRequest: apphostapi.NewCustomRequest(h.self, h.app, apphostapi.ApproverUser, "Pay 6 EUR?", []byte("payload"), 0)}
	h.user.seeded = []astral.Object{open, fileFor(h.self, h.app, "1"), fileFor(h.self, h.app, "2"), fileFor(h.self, h.app, "3"),
		closed, resultOf(h.self, entryID(t, closed), entryID(t, closed), apphostapi.CustomDeclined)}

	id, ok := requestApproval(t, h, h.app, approvalArgs("Pay 5 EUR?"), []byte("payload")).next(t).(*astral.ObjectID)
	if !ok || !id.IsEqual(entryID(t, open)) {
		t.Fatalf("an identical call answered %v; want the open request %v", id, entryID(t, open))
	}
	if n := len(h.user.filedRequests()); n != 0 {
		t.Fatalf("an identical call filed %d requests; want none", n)
	}

	for name, call := range map[string]struct {
		args    query.Args
		payload string
	}{
		"a request with a result": {approvalArgs("Pay 6 EUR?"), "payload"},
		"another approver":        {query.Args{"approver": "manage_swarm", "display_text": "Pay 5 EUR?"}, "payload"},
		"another text":            {approvalArgs("Pay 7 EUR?"), "payload"},
		"another payload":         {approvalArgs("Pay 5 EUR?"), "other"},
	} {
		h.user.seeded = []astral.Object{open, closed, resultOf(h.self, entryID(t, closed), entryID(t, closed), apphostapi.CustomDeclined)}
		h.user.filed = nil
		id, ok := requestApproval(t, h, h.app, call.args, []byte(call.payload)).next(t).(*astral.ObjectID)
		filed := h.user.filedRequests()
		if !ok || len(filed) != 1 || !id.IsEqual(entryID(t, filed[0])) {
			t.Fatalf("%s: answered %v; want a new request", name, id)
		}
	}
}

// TestRequestApprovalStreamsIDAnswersResult: the op files the request for the
// app, signed by this node, with the level, text and payload asked and a
// Timeout the timeout after FiledAt. It sends the request's entry ID, each
// answer, and the result.
func TestRequestApprovalStreamsIDAnswersResult(t *testing.T) {
	h := newFilingHost(t)
	var approval *user.SignedApproval
	var result *apphostapi.SignedCustomRequestResult
	h.user.await = func(_ *astral.Context, id *astral.ObjectID, progress func(astral.Object)) (astral.Object, error) {
		approval = idApproval(h.user.owner, id)
		progress(approval)
		result = resultOf(h.self, id, entryID(t, approval), apphostapi.CustomApproved)
		return result, nil
	}
	args := query.Args{"approver": "manage_swarm", "display_text": "Pay 5 EUR?", "timeout": astral.Duration(10 * time.Minute)}
	c := requestApproval(t, h, h.app, args, []byte("payload"))

	id, ok := c.next(t).(*astral.ObjectID)
	filed := h.user.filedRequests()
	if !ok || len(filed) != 1 || !id.IsEqual(entryID(t, filed[0])) {
		t.Fatalf("sent %v first; want the ID of the one request filed", id)
	}
	r := filed[0]
	if !r.FiledBy.IsEqual(h.self) || !r.App.IsEqual(h.app) || r.Approver != apphostapi.ApproverManageSwarm ||
		r.DisplayText != "Pay 5 EUR?" || string(r.Payload) != "payload" || r.FiledBySig == nil ||
		r.Timeout.Time().Sub(r.FiledAt.Time()) != 10*time.Minute {
		t.Fatalf("filed %+v; want this node's signed request for the app as asked", r.CustomRequest)
	}
	if got, ok := c.next(t).(*user.SignedApproval); !ok || !entryID(t, got).IsEqual(entryID(t, approval)) {
		t.Fatalf("sent %v second; want the approval", got)
	}
	if got, ok := c.next(t).(*apphostapi.SignedCustomRequestResult); !ok || !entryID(t, got).IsEqual(entryID(t, result)) {
		t.Fatalf("sent %v third; want the result", got)
	}
}

// TestStreamAckRecordsDelivery: an ack of the result records its delivery,
// approved or declined, by stream; an ack of the expiry records expired.
func TestStreamAckRecordsDelivery(t *testing.T) {
	for _, tc := range []struct {
		verdict apphostapi.CustomVerdict
		expired bool
		want    apphostapi.RequestOutcome
	}{
		{verdict: apphostapi.CustomApproved, want: apphostapi.OutcomeApproved},
		{verdict: apphostapi.CustomDeclined, want: apphostapi.OutcomeDeclined},
		{expired: true, want: apphostapi.OutcomeExpired},
	} {
		t.Run(tc.want.String(), func(t *testing.T) {
			h := newFilingHost(t)
			h.user.await = func(_ *astral.Context, id *astral.ObjectID, _ func(astral.Object)) (astral.Object, error) {
				if tc.expired {
					return nil, usermod.ErrRequestExpired
				}
				return resultOf(h.self, id, id, tc.verdict), nil
			}
			c := requestApproval(t, h, h.app, approvalArgs(""), []byte("payload"))
			id := c.next(t).(*astral.ObjectID)
			end := c.next(t)
			if msg, ok := end.(*astral.ErrorMessage); tc.expired && (!ok || msg.Error() != apphostapi.ErrRequestExpired.Error()) {
				t.Fatalf("ended with %v; want %q", end, apphostapi.ErrRequestExpired)
			}
			if err := c.in.Send(&astral.Ack{}); err != nil {
				t.Fatalf("ack: %v", err)
			}
			c.end(t)

			row := h.delivery(t, id)
			if row == nil || row.Outcome != tc.want.String() || row.Via != viaStream || !row.App.IsEqual(h.app) {
				t.Fatalf("recorded %+v; want %v by stream for the app", row, tc.want)
			}
		})
	}
}

// TestStreamWithoutAckRecordsNothing: a caller that leaves after the result
// without an ack, and one that acks before the result, get no delivery
// recorded.
func TestStreamWithoutAckRecordsNothing(t *testing.T) {
	h := newFilingHost(t)
	results := make(chan astral.Object, 1)
	h.user.await = func(ctx *astral.Context, id *astral.ObjectID, _ func(astral.Object)) (astral.Object, error) {
		select {
		case <-results:
			return resultOf(h.self, id, id, apphostapi.CustomApproved), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	c := requestApproval(t, h, h.app, approvalArgs(""), []byte("payload"))
	id := c.next(t).(*astral.ObjectID)
	if err := c.in.Send(&astral.Ack{}); err != nil {
		t.Fatalf("early ack: %v", err)
	}
	// why: the send returns once the op read the bytes, which may be before
	// it decoded the ack.
	time.Sleep(100 * time.Millisecond)
	results <- nil
	if _, ok := c.next(t).(*apphostapi.SignedCustomRequestResult); !ok {
		t.Fatal("the op sent no result")
	}
	if err := c.leave(); err != nil {
		t.Fatalf("leave: %v", err)
	}
	c.end(t)

	if row := h.delivery(t, id); row != nil {
		t.Fatalf("recorded %+v; want no delivery", row)
	}
}

// TestRequestOutcomeOnlyForOwnApp: apphost.request_outcome refuses an app the
// request does not name and an ID that names no app request. The app the
// request names gets each answer and the result, and its ack records the
// delivery by poll.
func TestRequestOutcomeOnlyForOwnApp(t *testing.T) {
	h := newFilingHost(t)
	req := fileFor(h.self, h.app, "payload")
	id := entryID(t, req)
	decline := idDecline(h.user.owner, id)
	h.user.seeded = []astral.Object{req, fileFor(h.self, astral.GenerateIdentity(), "other")}
	h.user.await = func(_ *astral.Context, got *astral.ObjectID, progress func(astral.Object)) (astral.Object, error) {
		progress(decline)
		return resultOf(h.self, got, entryID(t, decline), apphostapi.CustomDeclined), nil
	}
	outcome := func(caller *astral.Identity, id *astral.ObjectID) *appCall {
		return startAppCall(t, h.mod.OpRequestOutcome, astral.Launch(query.New(caller, h.self, apphostapi.MethodRequestOutcome, query.Args{"id": id})))
	}

	other := astral.GenerateIdentity()
	indexContract(t, h.authority, h.self, other, hostedAppType)
	if got := outcome(other, id).refusal(t); got != auth.ErrNotPermitted.Error() {
		t.Fatalf("another app answered %q; want %q", got, auth.ErrNotPermitted)
	}
	if got := outcome(h.app, entryID(t, decline)).refusal(t); got != ErrNoAppRequest.Error() {
		t.Fatalf("an ID of no app request answered %q; want %q", got, ErrNoAppRequest)
	}

	c := outcome(h.app, id)
	if got, ok := c.next(t).(*user.SignedDecline); !ok || !entryID(t, got).IsEqual(entryID(t, decline)) {
		t.Fatalf("sent %v first; want the decline", got)
	}
	if got, ok := c.next(t).(*apphostapi.SignedCustomRequestResult); !ok || got.Verdict != apphostapi.CustomDeclined {
		t.Fatalf("sent %v second; want the declined result", got)
	}
	if err := c.in.Send(&astral.Ack{}); err != nil {
		t.Fatalf("ack: %v", err)
	}
	c.end(t)
	if row := h.delivery(t, id); row == nil || row.Outcome != apphostapi.OutcomeDeclined.String() || row.Via != viaPoll {
		t.Fatalf("recorded %+v; want declined by poll", row)
	}
	if filed := h.user.filedRequests(); len(filed) != 0 {
		t.Fatalf("filed %d requests; want none", len(filed))
	}
}

// TestRequestDeliveryKeepsFirstInUTC: a delivery is stored in UTC, and a
// second delivery of the same request keeps the first row.
func TestRequestDeliveryKeepsFirstInUTC(t *testing.T) {
	db := memoryDB(t)
	id, app := entryID(t, fileFor(astral.GenerateIdentity(), astral.GenerateIdentity(), "p")), astral.GenerateIdentity()

	if ok, err := db.RequestDelivered(id); err != nil || ok {
		t.Fatalf("delivered before any record: %v, %v", ok, err)
	}
	if err := db.RecordDelivery(id, app, apphostapi.OutcomeApproved, viaStream); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := db.RecordDelivery(id, app, apphostapi.OutcomeExpired, viaPoll); err != nil {
		t.Fatalf("record again: %v", err)
	}
	if ok, err := db.RequestDelivered(id); err != nil || !ok {
		t.Fatalf("delivered after a record: %v, %v", ok, err)
	}

	var rows []dbRequestDelivery
	if err := db.Find(&rows).Error; err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(rows) != 1 || rows[0].Outcome != apphostapi.OutcomeApproved.String() || rows[0].Via != viaStream {
		t.Fatalf("rows %+v; want the first delivery alone", rows)
	}
	var stored string
	if err := db.Raw("SELECT delivered_at FROM " + dbRequestDelivery{}.TableName()).Scan(&stored).Error; err != nil {
		t.Fatalf("read the stored time: %v", err)
	}
	if !strings.Contains(stored, "+00:00") && !strings.HasSuffix(stored, "Z") {
		t.Fatalf("stored delivered_at %q; want UTC", stored)
	}
}
