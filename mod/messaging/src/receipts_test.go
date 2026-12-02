package messaging

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
)

// receiptsWait bounds every blocking read in this file.
//
// why: a receipt the far side never answers must fail the test, not hang the
// suite until the module's own delivery timeout.
const receiptsWait = 5 * time.Second

// receiptsLinked answers a module whose node reaches far over linkedNode, the
// way a recipient's node reaches the sender's node across a link.
func receiptsLinked(t *testing.T, far astral.Router) *Module {
	t.Helper()
	near := testMessagingModule(t)
	near.node = &linkedNode{identity: near.node.Identity(), far: far}
	return near
}

// receiptsSentRow puts one outbox row on mod: a message sender sent to
// recipient, which a receipt from recipient names.
func receiptsSentRow(t *testing.T, mod *Module, sender, recipient *astral.Identity) messaging.MessageID {
	t.Helper()
	id := messaging.NewMessageID()
	mustInsertOutbox(t, mod, &messaging.StoredMessage{ID: id, Sender: sender, Recipient: recipient, Content: "hello"})
	return id
}

// receiptsRouterFunc is a far node reduced to one answer.
type receiptsRouterFunc func(q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error)

func (f receiptsRouterFunc) RouteQuery(_ *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	return f(q, w)
}

// receiptsBrokenWriter is a link whose write side is already gone.
type receiptsBrokenWriter struct{}

func (receiptsBrokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
func (receiptsBrokenWriter) Close() error              { return nil }

// receiptsAnswer routes q to mod, writes obj on the accepted conn, or closes
// it unwritten when obj is nil, and returns the one object mod answers.
func receiptsAnswer(t *testing.T, mod *Module, q *astral.InFlightQuery, obj astral.Object) (astral.Object, error) {
	t.Helper()

	answers, w := io.Pipe()
	// why: a second object the module writes fails instead of blocking its
	// handler on a pipe nobody reads.
	t.Cleanup(func() { _ = answers.Close() })
	wc, err := mod.RouteQuery(mod.ctx, q, w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	type result struct {
		obj astral.Object
		err error
	}
	done := make(chan result, 1)
	go func() {
		if obj == nil {
			_ = wc.Close()
		} else if err := channel.NewSender(wc).Send(obj); err != nil {
			done <- result{err: err}
			return
		}
		got, err := channel.NewReceiver(answers).Receive()
		done <- result{got, err}
	}()

	select {
	case r := <-done:
		return r.obj, r.err
	case <-time.After(receiptsWait):
		t.Fatalf("no answer within %v", receiptsWait)
		return nil, nil
	}
}

// note: the success path crosses a link; the far node stamps the sender's
// outbox row collected and acknowledges.
func TestSendReceiptStampsTheSendersOutboxAcrossALink(t *testing.T) {
	far := testMessagingModule(t)
	near := receiptsLinked(t, far)
	sender, recipient := hostedParticipant(t, far), astral.GenerateIdentity()
	id := receiptsSentRow(t, far, sender, recipient)

	if err := near.sendReceipt(recipient, sender, id); err != nil {
		t.Fatalf("a receipt for a row the far node holds: %v", err)
	}

	row := mustReadOwn(t, far, sender, messageRef{Box: messaging.BoxOutbox, ID: id})
	if row.FetchedAt == nil {
		t.Fatal("an acknowledged receipt left the sender's row unstamped")
	}
}

// note: the row is the admission and it is spent by the first receipt; a
// second receipt is answered "unknown message" and the caller reads a refusal.
func TestSendReceiptTwiceIsRefusedTheSecondTime(t *testing.T) {
	far := testMessagingModule(t)
	near := receiptsLinked(t, far)
	sender, recipient := hostedParticipant(t, far), astral.GenerateIdentity()
	id := receiptsSentRow(t, far, sender, recipient)

	if err := near.sendReceipt(recipient, sender, id); err != nil {
		t.Fatalf("first receipt: %v", err)
	}
	first := mustReadOwn(t, far, sender, messageRef{Box: messaging.BoxOutbox, ID: id}).FetchedAt
	if first == nil {
		t.Fatal("the first receipt left fetched_at unset")
	}

	err := near.sendReceipt(recipient, sender, id)
	if err == nil || !strings.Contains(err.Error(), "receipt answered") {
		t.Fatalf("second receipt: got %v, want the answer named a refusal", err)
	}

	again := mustReadOwn(t, far, sender, messageRef{Box: messaging.BoxOutbox, ID: id}).FetchedAt
	if again == nil || !again.Time().Equal(first.Time()) {
		t.Fatalf("a refused receipt moved fetched_at from %v to %v", first, again)
	}
}

// note: a far node that does not host the sender rejects the route, and the
// rejection is the error sendReceipt returns.
func TestSendReceiptToASenderTheFarNodeDoesNotHost(t *testing.T) {
	far := testMessagingModule(t)
	near := receiptsLinked(t, far)

	err := near.sendReceipt(astral.GenerateIdentity(), astral.GenerateIdentity(), messaging.NewMessageID())

	var rejected *astral.ErrRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("a receipt to an unhosted sender: got %v, want a routing rejection", err)
	}
}

// note: a far side that takes the receipt and closes without an answer gives
// no acknowledgement, so the receipt is not reported delivered.
func TestSendReceiptFailsWhenTheFarSideClosesUnanswered(t *testing.T) {
	near := receiptsLinked(t, receiptsRouterFunc(func(q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
		return query.Accept(q, w, func(conn astral.Conn) {
			defer conn.Close()
			_, _ = channel.New(conn).Receive()
		})
	}))

	err := near.sendReceipt(astral.GenerateIdentity(), astral.GenerateIdentity(), messaging.NewMessageID())
	if err == nil {
		t.Fatal("a receipt the far side never answered reported success")
	}
	if strings.Contains(err.Error(), "receipt answered") {
		t.Fatalf("an unanswered receipt reads as an answer: %v", err)
	}
}

// note: a link whose write side is gone fails the receipt at the write.
func TestSendReceiptFailsWhenTheLinkCannotBeWritten(t *testing.T) {
	near := receiptsLinked(t, receiptsRouterFunc(func(*astral.InFlightQuery, io.WriteCloser) (io.WriteCloser, error) {
		return receiptsBrokenWriter{}, nil
	}))

	err := near.sendReceipt(astral.GenerateIdentity(), astral.GenerateIdentity(), messaging.NewMessageID())
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("a receipt over a broken link: got %v, want the write error", err)
	}
}

// note: a receipt query carrying a message instead of a receipt is answered
// "not a receipt" and stamps nothing, even when the named row exists.
func TestAcceptReceiptRefusesAnObjectThatIsNotAReceipt(t *testing.T) {
	mod := testMessagingModule(t)
	sender, recipient := hostedParticipant(t, mod), astral.GenerateIdentity()
	id := receiptsSentRow(t, mod, sender, recipient)

	answer, err := receiptsAnswer(t, mod, receiptFrom(recipient, sender), &messaging.Message{ID: id, Content: "hello"})
	if err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	if e, ok := answer.(astral.Error); !ok || !strings.Contains(e.Error(), "not a receipt") {
		t.Fatalf("answered %v, want the error \"not a receipt\"", answer)
	}

	if got := mustReadOwn(t, mod, sender, messageRef{Box: messaging.BoxOutbox, ID: id}).FetchedAt; got != nil {
		t.Fatalf("a refused receipt stamped fetched_at %v", got)
	}
}

// note: a caller that closes before writing a receipt is answered nothing and
// stamps nothing.
func TestAcceptReceiptAnswersNothingToACallerThatWritesNothing(t *testing.T) {
	mod := testMessagingModule(t)
	sender, recipient := hostedParticipant(t, mod), astral.GenerateIdentity()
	id := receiptsSentRow(t, mod, sender, recipient)

	answer, err := receiptsAnswer(t, mod, receiptFrom(recipient, sender), nil)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("a caller that wrote nothing: got %v, %v, want the conn closed unanswered", answer, err)
	}

	if got := mustReadOwn(t, mod, sender, messageRef{Box: messaging.BoxOutbox, ID: id}).FetchedAt; got != nil {
		t.Fatalf("an empty receipt query stamped fetched_at %v", got)
	}
}

// note: only handing out an inbox body is a collection; re-reading one's own
// sent row stamps neither the outbox row nor a receipt owed on an inbox row.
// why two senders: a hosted sender reaches the fetched_at stamp and an unhosted
// sender reaches the receipt_due_at mark, so each case guards one branch the
// box check skips.
func TestNoteFetchedIgnoresAnOutboxRow(t *testing.T) {
	cases := []struct {
		name   string
		sender func(t *testing.T, mod *Module) *astral.Identity
	}{
		{"hosted sender", hostedParticipant},
		{"unhosted sender", func(*testing.T, *Module) *astral.Identity { return astral.GenerateIdentity() }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mod := testMessagingModule(t)
			sender, recipient := c.sender(t, mod), hostedParticipant(t, mod)
			id := receiptsSentRow(t, mod, sender, recipient)
			mustInsertInbox(t, mod, &messaging.StoredMessage{ID: id, Sender: sender, Recipient: recipient, Content: "hello"})

			mod.noteFetched(mustReadOwn(t, mod, sender, messageRef{Box: messaging.BoxOutbox, ID: id}))

			if got := mustReadOwn(t, mod, sender, messageRef{Box: messaging.BoxOutbox, ID: id}).FetchedAt; got != nil {
				t.Fatalf("re-reading a sent row stamped fetched_at %v", got)
			}
			if got := mustReadOwn(t, mod, recipient, messageRef{Box: messaging.BoxInbox, ID: id}).ReceiptDueAt; got != nil {
				t.Fatalf("re-reading a sent row marked a receipt due at %v", got)
			}
		})
	}
}
