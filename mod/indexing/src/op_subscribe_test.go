package indexing

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/indexing"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	"gorm.io/gorm"
)

// opSubscribeWait bounds every wait on the op; a failing op ends the test
// instead of hanging the suite.
const opSubscribeWait = 5 * time.Second

// errOpSubscribeTestEnded ends both directions of a stream a test left open.
var errOpSubscribeTestEnded = errors.New("test ended")

// opSubscribeStop is the non-temporary error a caller sends to end a stream.
var opSubscribeStop = astral.NewError("indexer stopped")

// newOpSubscribeFixture is an indexerFixture whose module holds an in-memory
// change log, a logger, and repository local in its syncing set.
//
// why: the sqlite database is in memory, so every connection opens a separate
// empty database. One connection keeps the op and the test on the same one.
func newOpSubscribeFixture(t *testing.T) *indexerFixture {
	t.Helper()

	f := newIndexerFixture(t)
	f.mod.db = testChangelogDB(t)
	sqlDB, err := f.mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	f.mod.log = log.New(astral.GenerateIdentity())
	f.mod.syncing.Set("local", func() {})
	return f
}

// opSubscribeOwner registers an indexer owned by a new identity holding the
// indexer role, with no cursor in any repository.
func opSubscribeOwner(t *testing.T, f *indexerFixture) (*astral.Identity, astral.Nonce) {
	t.Helper()

	owner := astral.GenerateIdentity()
	nonce, err := f.mod.RegisterIndexer(f.ctx, owner, "search")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	f.auth.grant(&auth.ServeObjectsAction{}, owner)
	return owner, nonce
}

// opSubscribeCaller is the indexer's end of an indexing.subscribe stream.
// received carries what the op sends and closes when the op closes its channel.
// returned carries what OpSubscribe returned.
type opSubscribeCaller struct {
	t        *testing.T
	received chan astral.Object
	returned chan error
	acks     io.WriteCloser
}

// openOpSubscribe routes indexing.subscribe from caller in the default binary
// format and returns the caller's end once the op has accepted it.
//
// why: routing.Op recovers a panic and closes the stream, so a closed stream
// alone does not show that the op returned. The wrapper reports a return, and a
// panic skips the report.
func openOpSubscribe(t *testing.T, f *indexerFixture, caller *astral.Identity, nonce astral.Nonce) *opSubscribeCaller {
	t.Helper()

	returned := make(chan error, 1)
	op, err := routing.NewOp(func(ctx *astral.Context, q *routing.IncomingQuery, args opSubscribeArgs) error {
		err := f.mod.OpSubscribe(ctx, q, args)
		returned <- err
		return err
	})
	if err != nil {
		t.Fatalf("new op: %v", err)
	}

	out, in := io.Pipe()
	q := astral.Launch(query.New(caller, caller, "indexing.subscribe?nonce="+nonce.String(), nil))
	acks, err := op.RouteQuery(f.ctx, q, in)
	if err != nil {
		t.Fatalf("route indexing.subscribe: %v", err)
	}

	c := &opSubscribeCaller{t: t, received: make(chan astral.Object, 8), returned: returned, acks: acks}
	go func() {
		defer close(c.received)
		receiver := channel.NewReceiver(out)
		for {
			obj, err := receiver.Receive()
			if err != nil {
				return
			}
			c.received <- obj
		}
	}()

	// note: an error, not EOF, ends the op's read side, so an op left waiting
	// for an ack returns as it does for any failed read.
	t.Cleanup(func() {
		out.CloseWithError(errOpSubscribeTestEnded)
		if pipe, ok := acks.(interface{ CloseWithError(error) error }); ok {
			pipe.CloseWithError(errOpSubscribeTestEnded)
		}
	})
	return c
}

// next returns the next object the op sent.
func (c *opSubscribeCaller) next() astral.Object {
	c.t.Helper()

	select {
	case obj, ok := <-c.received:
		if !ok {
			c.t.Fatal("the op closed the stream; want another object")
		}
		return obj
	case <-time.After(opSubscribeWait):
		c.t.Fatal("the op sent nothing")
	}
	return nil
}

// send writes obj to the op and returns once the op has read it.
//
// why: the connection is a pipe, so a write parks until the op reads; the
// deadline turns an op that never reads into a failure.
func (c *opSubscribeCaller) send(obj astral.Object) {
	c.t.Helper()

	errc := make(chan error, 1)
	go func() {
		errc <- channel.NewSender(c.acks).Send(obj)
	}()

	select {
	case err := <-errc:
		if err != nil {
			c.t.Fatalf("send %s: %v", obj.ObjectType(), err)
		}
	case <-time.After(opSubscribeWait):
		c.t.Fatalf("the op did not read %s", obj.ObjectType())
	}
}

// requireEnded checks that the op closed the stream without sending more.
func (c *opSubscribeCaller) requireEnded() {
	c.t.Helper()

	select {
	case obj, ok := <-c.received:
		if ok {
			c.t.Fatalf("the op sent %s; want the stream closed", obj.ObjectType())
		}
	case <-time.After(opSubscribeWait):
		c.t.Fatal("the op did not close the stream")
	}
}

// requireReturnedNil checks that OpSubscribe returned nil.
func (c *opSubscribeCaller) requireReturnedNil() {
	c.t.Helper()

	select {
	case err := <-c.returned:
		if err != nil {
			c.t.Fatalf("the op returned %v; want nil", err)
		}
	case <-time.After(opSubscribeWait):
		c.t.Fatal("the op did not return; a panic skips the return")
	}
}

// stop ends the stream the way an indexer that gives up does and waits for the
// op to return nil.
func (c *opSubscribeCaller) stop() {
	c.t.Helper()

	c.send(opSubscribeStop)
	c.requireEnded()
	c.requireReturnedNil()
}

func requireOpSubscribeIndex(t *testing.T, obj astral.Object, version uint64, id *astral.ObjectID) {
	t.Helper()

	msg, ok := obj.(*indexing.IndexMsg)
	if !ok {
		t.Fatalf("the op sent %s; want %s", obj.ObjectType(), (&indexing.IndexMsg{}).ObjectType())
	}
	if msg.Repo != "local" || uint64(msg.Version) != version || msg.ObjectID == nil || *msg.ObjectID != *id {
		t.Fatalf("the op sent index repo %q version %d object %v; want local, %d, %v", msg.Repo, msg.Version, msg.ObjectID, version, id)
	}
}

// TestOpSubscribeSendsTheFirstChange: an indexer with no cursor in a syncing
// repository receives the change at version 1 first.
func TestOpSubscribeSendsTheFirstChange(t *testing.T) {
	f := newOpSubscribeFixture(t)
	owner, nonce := opSubscribeOwner(t, f)
	id := changelogID(t, "first")
	mustAdd(t, f.mod.db, "local", id)

	c := openOpSubscribe(t, f, owner, nonce)
	requireOpSubscribeIndex(t, c.next(), 1, id)
	c.stop()
}

// TestOpSubscribeSendsARemovalAsUnindex: the change after the cursor is a
// removal, so the indexer is told to drop the object.
func TestOpSubscribeSendsARemovalAsUnindex(t *testing.T) {
	f := newOpSubscribeFixture(t)
	id := changelogID(t, "removed")
	mustAdd(t, f.mod.db, "local", id)
	mustRemove(t, f.mod.db, "local", id)

	owner := astral.GenerateIdentity()
	nonce := f.register(owner, "search")
	f.auth.grant(&auth.ServeObjectsAction{}, owner)

	c := openOpSubscribe(t, f, owner, nonce)
	obj := c.next()
	msg, ok := obj.(*indexing.UnindexMsg)
	if !ok {
		t.Fatalf("the op sent %s; want %s", obj.ObjectType(), (&indexing.UnindexMsg{}).ObjectType())
	}
	if msg.Repo != "local" || msg.Version != 2 || msg.ObjectID == nil || *msg.ObjectID != *id {
		t.Fatalf("the op sent unindex repo %q version %d object %v; want local, 2, %v", msg.Repo, msg.Version, msg.ObjectID, id)
	}
	c.stop()
}

// TestOpSubscribeRefusesAMismatchedAck: an ack naming a repository or a version
// the op did not send ends the stream with ErrAckMismatch and leaves the cursor
// where it was.
func TestOpSubscribeRefusesAMismatchedAck(t *testing.T) {
	cases := []struct {
		name string
		ack  *indexing.ChangeAckMsg
	}{
		{name: "version", ack: &indexing.ChangeAckMsg{Repo: "local", Version: 2}},
		{name: "repo", ack: &indexing.ChangeAckMsg{Repo: "other", Version: 1}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newOpSubscribeFixture(t)
			owner, nonce := opSubscribeOwner(t, f)
			id := changelogID(t, "first")
			mustAdd(t, f.mod.db, "local", id)

			c := openOpSubscribe(t, f, owner, nonce)
			requireOpSubscribeIndex(t, c.next(), 1, id)
			c.send(tc.ack)

			obj := c.next()
			msg, ok := obj.(*astral.ErrorMessage)
			if !ok || msg.Error() != indexing.ErrAckMismatch.Error() {
				t.Fatalf("the op answered %v to ack repo %q version %d; want %q", obj, tc.ack.Repo, tc.ack.Version, indexing.ErrAckMismatch)
			}
			c.requireEnded()
			c.requireReturnedNil()

			if version := f.cursor(nonce); version != 0 {
				t.Fatalf("cursor is %d after a mismatched ack; want 0", version)
			}
		})
	}
}

// TestOpSubscribeAdvancesOnAMatchingAck: an ack naming the sent repository and
// version commits the cursor, and the op sends the next change.
func TestOpSubscribeAdvancesOnAMatchingAck(t *testing.T) {
	f := newOpSubscribeFixture(t)
	owner, nonce := opSubscribeOwner(t, f)
	first, second := changelogID(t, "first"), changelogID(t, "second")
	mustAdd(t, f.mod.db, "local", first)
	mustAdd(t, f.mod.db, "local", second)

	c := openOpSubscribe(t, f, owner, nonce)
	requireOpSubscribeIndex(t, c.next(), 1, first)
	c.send(&indexing.ChangeAckMsg{Repo: "local", Version: 1})
	requireOpSubscribeIndex(t, c.next(), 2, second)

	if version := f.cursor(nonce); version != 1 {
		t.Fatalf("cursor is %d after the ack of version 1; want 1", version)
	}
	c.stop()
}

// TestOpSubscribeWakesOnANewChange: a caught-up subscription waits, and a change
// added and broadcast afterwards is delivered.
//
// why: the op takes the change signal before it reads the change log, so a
// broadcast after that read wakes it. A query callback marks the read.
func TestOpSubscribeWakesOnANewChange(t *testing.T) {
	f := newOpSubscribeFixture(t)
	owner, nonce := opSubscribeOwner(t, f)

	queried := make(chan struct{}, 1)
	err := f.mod.db.Callback().Query().After("gorm:query").Register("opsubscribe:queried", func(*gorm.DB) {
		select {
		case queried <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Fatalf("register query callback: %v", err)
	}

	c := openOpSubscribe(t, f, owner, nonce)
	select {
	case <-queried:
	case <-time.After(opSubscribeWait):
		t.Fatal("the op never read the change log")
	}
	select {
	case obj := <-c.received:
		t.Fatalf("the op sent %v with no change to deliver", obj)
	default:
	}

	id := changelogID(t, "late")
	mustAdd(t, f.mod.db, "local", id)
	f.mod.broadcastChange()

	requireOpSubscribeIndex(t, c.next(), 1, id)
	c.stop()
}

// TestOpSubscribeEndsOnACallerError: an error object other than a temporary
// failure ends the subscription, the op returns nil, and nothing is committed.
func TestOpSubscribeEndsOnACallerError(t *testing.T) {
	f := newOpSubscribeFixture(t)
	owner, nonce := opSubscribeOwner(t, f)
	id := changelogID(t, "first")
	mustAdd(t, f.mod.db, "local", id)

	c := openOpSubscribe(t, f, owner, nonce)
	requireOpSubscribeIndex(t, c.next(), 1, id)
	c.stop()

	if version := f.cursor(nonce); version != 0 {
		t.Fatalf("cursor is %d after the caller ended the stream; want 0", version)
	}
}

// TestOpSubscribeResendsAfterATemporaryFailure: a temporary failure keeps the
// change pending, and the op sends it again after its back-off.
//
// note: the op's first back-off is one second, so this test waits that long.
func TestOpSubscribeResendsAfterATemporaryFailure(t *testing.T) {
	f := newOpSubscribeFixture(t)
	owner, nonce := opSubscribeOwner(t, f)
	first, second := changelogID(t, "first"), changelogID(t, "second")
	mustAdd(t, f.mod.db, "local", first)
	mustAdd(t, f.mod.db, "local", second)

	c := openOpSubscribe(t, f, owner, nonce)
	requireOpSubscribeIndex(t, c.next(), 1, first)
	c.send(indexing.ErrIndexingTemporarilyFailed)

	if version := f.cursor(nonce); version != 0 {
		t.Fatalf("cursor is %d after a temporary failure; want 0", version)
	}
	requireOpSubscribeIndex(t, c.next(), 1, first)
	c.send(&indexing.ChangeAckMsg{Repo: "local", Version: 1})
	requireOpSubscribeIndex(t, c.next(), 2, second)
	c.stop()
}
