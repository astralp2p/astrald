package apphost

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core/assets"
	"github.com/astralp2p/astrald/mod/apphost"
	"gorm.io/gorm"
)

// holdModule returns a Module whose database holds only the object hold table
// and whose auth module allows every action.
func holdModule(t *testing.T) *Module {
	t.Helper()

	gdb, err := gorm.Open(assets.SQLiteDialector(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	db := &DB{DB: gdb}
	if err := db.AutoMigrate(&dbObjectHold{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	return &Module{Deps: Deps{Auth: &recordingAuth{verdict: true}}, db: db, log: log.New(nil)}
}

// replyWriter is the caller's end of the connection. It keeps the bytes the op answered.
type replyWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	closed  chan struct{}
	closing atomic.Bool
}

func newReplyWriter() *replyWriter { return &replyWriter{closed: make(chan struct{})} }

func (w *replyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *replyWriter) Close() error {
	if w.closing.CompareAndSwap(false, true) {
		close(w.closed)
	}
	return nil
}

// reply waits for the op to close the connection and decodes the first object it answered.
func (w *replyWriter) reply(t *testing.T) astral.Object {
	t.Helper()

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the caller's connection")
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	object, err := channel.NewReceiver(bytes.NewReader(w.buf.Bytes())).Receive()
	if err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	return object
}

// heldFullID is the full ID of an object an app holds; its partial form names the same object.
func heldFullID() *astral.ObjectID {
	id := &astral.ObjectID{Size: 40}
	for i := range id.Hash {
		id.Hash[i] = byte(i)
	}
	return id
}

// checkErrorReply fails the test unless reply is an error message carrying want.
func checkErrorReply(t *testing.T, reply astral.Object, want error) {
	t.Helper()

	msg, ok := reply.(*astral.ErrorMessage)
	if !ok {
		t.Fatalf("reply is %T; want an error message", reply)
	}
	if msg.Error() != want.Error() {
		t.Fatalf("reply %q; want %q", msg.Error(), want.Error())
	}
}

// checkHoldCount fails the test unless app holds exactly n objects.
func checkHoldCount(t *testing.T, mod *Module, app *astral.Identity, n int) {
	t.Helper()

	holds, err := mod.db.ListHeldObjects(app)
	if err != nil {
		t.Fatalf("list holds: %v", err)
	}
	if len(holds) != n {
		t.Fatalf("app holds %d objects; want %d", len(holds), n)
	}
}

// TestHoldObjectRefusesCallerWithoutHoldObject: apphost.hold_object asks
// HoldObjectAction for the caller before it places a hold, in single and batch mode,
// and a refusal answers not permitted and stores nothing.
func TestHoldObjectRefusesCallerWithoutHoldObject(t *testing.T) {
	for _, args := range []string{"?id=" + heldFullID().String(), ""} {
		t.Run("args="+args, func(t *testing.T) {
			mod := holdModule(t)
			authority := &recordingAuth{verdict: false}
			mod.Auth = authority
			app := astral.GenerateIdentity()

			w := newReplyWriter()
			if err := route(t, mod.OpHoldObject, app, "apphost.hold_object"+args, w); err != nil {
				t.Fatalf("apphost.hold_object: %v", err)
			}

			checkErrorReply(t, w.reply(t), auth.ErrNotPermitted)
			checkHoldCount(t, mod, app, 0)

			actions := authority.recorded()
			if len(actions) != 1 {
				t.Fatalf("apphost.hold_object made %d authorization calls; want 1", len(actions))
			}
			if _, ok := actions[0].(*apphostapi.HoldObjectAction); !ok {
				t.Fatalf("apphost.hold_object named %q; want %q", actions[0].ObjectType(), apphostapi.HoldObjectAction{}.ObjectType())
			}
			if !actions[0].Actor().IsEqual(app) {
				t.Fatalf("apphost.hold_object named actor %v; want the caller %v", actions[0].Actor(), app)
			}
		})
	}
}

// TestHoldObjectRefusesPartialID: a hold keyed by a partial ID never matches the
// full ID purge asks about, so apphost.hold_object refuses it and stores nothing.
func TestHoldObjectRefusesPartialID(t *testing.T) {
	mod := holdModule(t)
	app, full := astral.GenerateIdentity(), heldFullID()
	partial := &astral.ObjectID{Hash: full.Hash}

	w := newReplyWriter()
	if err := route(t, mod.OpHoldObject, app, "apphost.hold_object?id="+partial.PartialString(), w); err != nil {
		t.Fatalf("apphost.hold_object: %v", err)
	}

	checkErrorReply(t, w.reply(t), astral.ErrPartialObjectID)
	checkHoldCount(t, mod, app, 0)
	if mod.HoldObject(full) {
		t.Fatal("a refused partial hold protects the object")
	}
}

// TestUnholdObjectRefusesPartialID: apphost.unhold_object refuses a partial ID and
// deletes nothing, so the hold keyed by the full ID still protects the object from purge.
func TestUnholdObjectRefusesPartialID(t *testing.T) {
	mod := holdModule(t)
	app, full := astral.GenerateIdentity(), heldFullID()
	partial := &astral.ObjectID{Hash: full.Hash}

	if reply := mod.holdOne(app, full, nil); reply.ObjectType() != (&astral.Ack{}).ObjectType() {
		t.Fatalf("hold by full ID answered %v; want ack", reply)
	}

	w := newReplyWriter()
	if err := route(t, mod.OpUnholdObject, app, "apphost.unhold_object?id="+partial.PartialString(), w); err != nil {
		t.Fatalf("apphost.unhold_object: %v", err)
	}

	checkErrorReply(t, w.reply(t), astral.ErrPartialObjectID)
	checkHoldCount(t, mod, app, 1)
	if !mod.HoldObject(full) {
		t.Fatal("the hold keyed by the full ID no longer protects the object")
	}
}

// TestHoldAndUnholdOneRefuseSizeZeroIDs covers the per-ID step that both the single
// and the batch mode run. The zero ID keeps its missing-ID error. A partial ID is refused.
func TestHoldAndUnholdOneRefuseSizeZeroIDs(t *testing.T) {
	cases := []struct {
		name string
		id   *astral.ObjectID
		want error
	}{
		{name: "zero ID", id: &astral.ObjectID{}, want: apphost.ErrMissingObjectID},
		{name: "partial ID", id: &astral.ObjectID{Hash: heldFullID().Hash}, want: astral.ErrPartialObjectID},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mod := holdModule(t)
			app := astral.GenerateIdentity()

			checkErrorReply(t, mod.holdOne(app, c.id, nil), c.want)
			checkErrorReply(t, mod.unholdOne(app, c.id), c.want)
			checkHoldCount(t, mod, app, 0)
		})
	}
}

// TestHoldOneAcceptsTheEmptyID: the empty object's ID has Size 0 but is a full ID, so it is
// held like any other object.
func TestHoldOneAcceptsTheEmptyID(t *testing.T) {
	mod := holdModule(t)
	app := astral.GenerateIdentity()

	if reply := mod.holdOne(app, &astral.EmptyID, nil); reply.ObjectType() != (&astral.Ack{}).ObjectType() {
		t.Fatalf("hold the empty ID: reply %v; want ack", reply)
	}
	checkHoldCount(t, mod, app, 1)

	if reply := mod.unholdOne(app, &astral.EmptyID); reply.ObjectType() != (&astral.Ack{}).ObjectType() {
		t.Fatalf("unhold the empty ID: reply %v; want ack", reply)
	}
	checkHoldCount(t, mod, app, 0)
}

// opHoldObjectFullID returns a full object ID whose hash starts with seed, so
// each seed names a distinct object.
func opHoldObjectFullID(seed byte) *astral.ObjectID {
	id := &astral.ObjectID{Size: 64}
	id.Hash[0] = seed
	return id
}

// opHoldObjectNetworkQuery builds a query from caller that arrived over the network.
func opHoldObjectNetworkQuery(caller *astral.Identity, queryString string) *astral.InFlightQuery {
	q := astral.Launch(query.New(caller, caller, queryString, nil))
	q.Extra.Set("origin", astral.OriginNetwork)
	return q
}

// opHoldObjectSendBatch routes one batch-mode query from caller to fn, sends
// each input followed by EOS, and returns once every input is sent.
func opHoldObjectSendBatch(t *testing.T, fn any, caller *astral.Identity, queryString string, w io.WriteCloser, inputs ...astral.Object) {
	t.Helper()

	target := routeOpen(t, fn, caller, queryString, w)
	t.Cleanup(func() { target.Close() })

	sender := channel.NewSender(target)
	for _, input := range append(inputs, &astral.EOS{}) {
		if err := sender.Send(input); err != nil {
			t.Fatalf("send %v: %v", input, err)
		}
	}
}

// opHoldObjectReplies waits for the op to close the caller's connection and
// decodes every object it answered, in order.
func opHoldObjectReplies(t *testing.T, w *replyWriter) []astral.Object {
	t.Helper()

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the caller's connection")
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	receiver := channel.NewReceiver(bytes.NewReader(w.buf.Bytes()))
	var replies []astral.Object
	for {
		object, err := receiver.Receive()
		if errors.Is(err, io.EOF) {
			return replies
		}
		if err != nil {
			t.Fatalf("decode reply %d: %v", len(replies), err)
		}
		replies = append(replies, object)
	}
}

// opHoldObjectCheckType fails the test unless reply has the object type of want.
func opHoldObjectCheckType(t *testing.T, reply astral.Object, want astral.Object) {
	t.Helper()

	if reply == nil || reply.ObjectType() != want.ObjectType() {
		t.Fatalf("reply is %v; want %s", reply, want.ObjectType())
	}
}

// TestOpHoldObjectRefusesNetworkOrigin: a query that arrived over the network is
// refused before authorization is asked, and no hold is stored.
func TestOpHoldObjectRefusesNetworkOrigin(t *testing.T) {
	mod := holdModule(t)
	authority := mod.Auth.(*recordingAuth)
	app := astral.GenerateIdentity()

	w := newRecordingWriter()
	q := opHoldObjectNetworkQuery(app, "apphost.hold_object?id="+heldFullID().String())
	if err := routeQuery(t, mod.OpHoldObject, q, w); err != nil {
		t.Fatalf("apphost.hold_object: %v", err)
	}

	if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
		t.Fatalf("refusal %q; want %q", got, want)
	}
	if actions := authority.recorded(); len(actions) != 0 {
		t.Fatalf("apphost.hold_object made %d authorization calls; want 0", len(actions))
	}
	checkHoldCount(t, mod, app, 0)
}

// TestOpHoldObjectRefusesZeroCaller: a query without a caller identity is refused
// with ErrMissingAppIdentity, authorization is not asked, and no row is written.
func TestOpHoldObjectRefusesZeroCaller(t *testing.T) {
	mod := holdModule(t)
	authority := mod.Auth.(*recordingAuth)

	w := newReplyWriter()
	if err := route(t, mod.OpHoldObject, &astral.Identity{}, "apphost.hold_object?id="+heldFullID().String(), w); err != nil {
		t.Fatalf("apphost.hold_object: %v", err)
	}

	checkErrorReply(t, w.reply(t), apphost.ErrMissingAppIdentity)
	if actions := authority.recorded(); len(actions) != 0 {
		t.Fatalf("apphost.hold_object made %d authorization calls; want 0", len(actions))
	}

	var rows int64
	if err := mod.db.Model(&dbObjectHold{}).Count(&rows).Error; err != nil {
		t.Fatalf("count holds: %v", err)
	}
	if rows != 0 {
		t.Fatalf("the hold table has %d rows; want 0", rows)
	}
}

// TestOpHoldObjectBatchHoldsEveryID: without an id argument the op reads IDs until
// EOS, answers one Ack per ID, and stores each hold with the requested expiry.
func TestOpHoldObjectBatchHoldsEveryID(t *testing.T) {
	mod := holdModule(t)
	app := astral.GenerateIdentity()
	first, second := opHoldObjectFullID(1), opHoldObjectFullID(2)

	before := time.Now().UTC()
	w := newReplyWriter()
	opHoldObjectSendBatch(t, mod.OpHoldObject, app, "apphost.hold_object?duration=1h", w, first, second)

	replies := opHoldObjectReplies(t, w)
	after := time.Now().UTC()
	if len(replies) != 3 {
		t.Fatalf("apphost.hold_object answered %d objects; want 2 acks and EOS", len(replies))
	}
	opHoldObjectCheckType(t, replies[0], &astral.Ack{})
	opHoldObjectCheckType(t, replies[1], &astral.Ack{})
	opHoldObjectCheckType(t, replies[2], &astral.EOS{})

	var rows []*dbObjectHold
	if err := mod.db.Where("app_id = ?", app).Find(&rows).Error; err != nil {
		t.Fatalf("list holds: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("app holds %d objects; want 2", len(rows))
	}
	for _, row := range rows {
		if !row.ObjectID.IsEqual(first) && !row.ObjectID.IsEqual(second) {
			t.Fatalf("app holds %v; want only %v and %v", row.ObjectID, first, second)
		}
		if row.HoldUntil == nil {
			t.Fatalf("hold of %v is permanent; want an expiry 1h ahead", row.ObjectID)
		}
		if row.HoldUntil.Before(before.Add(time.Hour)) || row.HoldUntil.After(after.Add(time.Hour)) {
			t.Fatalf("hold of %v expires at %v; want between %v and %v", row.ObjectID, row.HoldUntil, before.Add(time.Hour), after.Add(time.Hour))
		}
	}
}

// TestOpUnholdObjectRefusesNetworkOrigin: a query that arrived over the network is
// refused and the caller's hold stays in place.
func TestOpUnholdObjectRefusesNetworkOrigin(t *testing.T) {
	mod := holdModule(t)
	app, full := astral.GenerateIdentity(), heldFullID()

	opHoldObjectCheckType(t, mod.holdOne(app, full, nil), &astral.Ack{})

	w := newRecordingWriter()
	q := opHoldObjectNetworkQuery(app, "apphost.unhold_object?id="+full.String())
	if err := routeQuery(t, mod.OpUnholdObject, q, w); err != nil {
		t.Fatalf("apphost.unhold_object: %v", err)
	}

	if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
		t.Fatalf("refusal %q; want %q", got, want)
	}
	checkHoldCount(t, mod, app, 1)
}

// TestOpUnholdObjectRefusesZeroCaller: a query without a caller identity is refused
// with ErrMissingAppIdentity.
func TestOpUnholdObjectRefusesZeroCaller(t *testing.T) {
	mod := holdModule(t)

	w := newReplyWriter()
	if err := route(t, mod.OpUnholdObject, &astral.Identity{}, "apphost.unhold_object?id="+heldFullID().String(), w); err != nil {
		t.Fatalf("apphost.unhold_object: %v", err)
	}

	checkErrorReply(t, w.reply(t), apphost.ErrMissingAppIdentity)
}

// TestOpUnholdObjectBatchAnswersEachID: without an id argument the op reads IDs
// until EOS and answers each one; a zero ID gets ErrMissingObjectID while the
// held ID before it is released.
func TestOpUnholdObjectBatchAnswersEachID(t *testing.T) {
	mod := holdModule(t)
	app, full := astral.GenerateIdentity(), heldFullID()

	opHoldObjectCheckType(t, mod.holdOne(app, full, nil), &astral.Ack{})

	w := newReplyWriter()
	opHoldObjectSendBatch(t, mod.OpUnholdObject, app, "apphost.unhold_object", w, full, &astral.ObjectID{})

	replies := opHoldObjectReplies(t, w)
	if len(replies) != 3 {
		t.Fatalf("apphost.unhold_object answered %d objects; want ack, error and EOS", len(replies))
	}
	opHoldObjectCheckType(t, replies[0], &astral.Ack{})
	checkErrorReply(t, replies[1], apphost.ErrMissingObjectID)
	opHoldObjectCheckType(t, replies[2], &astral.EOS{})
	checkHoldCount(t, mod, app, 0)
}

// TestOpHoldObjectAndUnholdObjectReportStoreFailure: a failed hold write or
// release answers an error frame instead of an Ack.
func TestOpHoldObjectAndUnholdObjectReportStoreFailure(t *testing.T) {
	mod := holdModuleWithoutTable(t)
	app, full := astral.GenerateIdentity(), heldFullID()

	if _, ok := mod.holdOne(app, full, nil).(*astral.ErrorMessage); !ok {
		t.Fatal("holdOne without a hold table did not answer an error message")
	}
	if _, ok := mod.unholdOne(app, full).(*astral.ErrorMessage); !ok {
		t.Fatal("unholdOne without a hold table did not answer an error message")
	}
}
