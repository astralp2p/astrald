package messaging

import (
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
)

// answeringNode takes every query routed to it, reads the one message the
// caller writes, and then does what answer says: it writes the object answer
// returns, or closes the conn when answer returns nil.
//
// note: broken makes the node accept the query with a writer that fails every
// write, which is a link that dropped after routing.
type answeringNode struct {
	identity *astral.Identity
	answer   func(*messaging.Message) astral.Object
	broken   bool

	mu   sync.Mutex
	took *astral.InFlightQuery
	read *messaging.Message
}

func (n *answeringNode) Identity() *astral.Identity { return n.identity }

func (n *answeringNode) RouteQuery(ctx *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	n.mu.Lock()
	n.took = q
	n.mu.Unlock()

	if n.broken {
		return closedWriter{}, nil
	}

	return query.Accept(q, w, func(conn astral.Conn) {
		defer conn.Close()

		ch := channel.New(conn)
		obj, err := ch.Receive()
		if err != nil {
			return
		}
		msg, ok := obj.(*messaging.Message)
		if !ok {
			return
		}

		n.mu.Lock()
		n.read = msg
		n.mu.Unlock()

		if answer := n.answer(msg); answer != nil {
			ch.Send(answer)
		}
	})
}

// closedWriter is the write side of a conn that is gone.
type closedWriter struct{}

func (closedWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
func (closedWriter) Close() error              { return nil }

// deliveryTo is a module whose node answers every delivery with answer.
func deliveryTo(t *testing.T, answer func(*messaging.Message) astral.Object) (*Module, *answeringNode) {
	t.Helper()

	mod := testMessagingModule(t)
	node := &answeringNode{identity: mod.node.Identity(), answer: answer}
	mod.node = node

	return mod, node
}

func answerWith(obj astral.Object) func(*messaging.Message) astral.Object {
	return func(*messaging.Message) astral.Object { return obj }
}

// A recipient's node that stored the message answers an ack. The delivery goes
// out as a message query from the sender to the recipient, and the node reads
// exactly the message that was put.
func TestDeliveryAnsweredAnAckLands(t *testing.T) {
	mod, node := deliveryTo(t, answerWith(&astral.Ack{}))
	sender, recipient := astral.GenerateIdentity(), astral.GenerateIdentity()
	msg := &messaging.Message{ID: messaging.NewMessageID(), Content: "hello"}

	if err := mod.deliverMessage(sender, recipient, msg); err != nil {
		t.Fatalf("delivery: %v", err)
	}

	node.mu.Lock()
	defer node.mu.Unlock()

	switch {
	case node.took == nil:
		t.Fatal("the delivery routed no query")
	case string(node.took.QueryString) != messaging.MethodMessage:
		t.Fatalf("the delivery asked %q, want %q", node.took.QueryString, messaging.MethodMessage)
	case !node.took.Caller.IsEqual(sender) || !node.took.Target.IsEqual(recipient):
		t.Fatalf("the delivery ran from %v to %v, want the sender to the recipient", node.took.Caller, node.took.Target)
	case node.read == nil || node.read.ID != msg.ID || node.read.Content != "hello":
		t.Fatalf("the node read %v, want the message put", node.read)
	}
}

// An answer that is not an ack proves nothing about the write, so it reads as a
// message that left and got nothing back, and names what did come back.
func TestDeliveryAnsweredWithAnObjectThatIsNoAckGetsNoAnswer(t *testing.T) {
	mod, _ := deliveryTo(t, answerWith(&astral.EOS{}))
	msg := &messaging.Message{ID: messaging.NewMessageID(), Content: "hello"}

	err := mod.deliverMessage(astral.GenerateIdentity(), astral.GenerateIdentity(), msg)

	if !errors.Is(err, errNoAnswer) {
		t.Fatalf("delivery answered eos: got %v, want %v", err, errNoAnswer)
	}
	if !strings.Contains(err.Error(), "answered eos") {
		t.Fatalf("delivery answered eos: got %q, want it to name the object", err)
	}
}

// A node that took the message and closed the conn without answering may have
// stored it first, so the sender is told nothing came back.
func TestDeliveryClosedAfterTheReadGetsNoAnswer(t *testing.T) {
	mod, node := deliveryTo(t, answerWith(nil))
	msg := &messaging.Message{ID: messaging.NewMessageID(), Content: "hello"}

	err := mod.deliverMessage(astral.GenerateIdentity(), astral.GenerateIdentity(), msg)

	if !errors.Is(err, errNoAnswer) {
		t.Fatalf("delivery closed after the read: got %v, want %v", err, errNoAnswer)
	}

	node.mu.Lock()
	defer node.mu.Unlock()
	if node.read == nil || node.read.ID != msg.ID {
		t.Fatalf("the node read %v, want the message put", node.read)
	}
}

// A recipient's node that answers an error in-band is a refusal, and carries
// its words back to the sender.
func TestDeliveryAnsweredAnErrorIsRefused(t *testing.T) {
	mod, _ := deliveryTo(t, answerWith(astral.NewError("mailbox full")))
	msg := &messaging.Message{ID: messaging.NewMessageID(), Content: "hello"}

	err := mod.deliverMessage(astral.GenerateIdentity(), astral.GenerateIdentity(), msg)

	if !errors.Is(err, errRefused) {
		t.Fatalf("delivery answered an error: got %v, want %v", err, errRefused)
	}
	if !strings.Contains(err.Error(), "mailbox full") {
		t.Fatalf("delivery answered an error: got %q, want the recipient's words", err)
	}
}

// A conn that cannot be written to means the message never left this node, which
// is the one outcome that proves the recipient stored nothing.
func TestDeliveryOverAConnThatCannotBeWrittenIsNotSent(t *testing.T) {
	mod, node := deliveryTo(t, answerWith(&astral.Ack{}))
	node.broken = true
	msg := &messaging.Message{ID: messaging.NewMessageID(), Content: "hello"}

	err := mod.deliverMessage(astral.GenerateIdentity(), astral.GenerateIdentity(), msg)

	if !errors.Is(err, errNotSent) {
		t.Fatalf("delivery over a closed conn: got %v, want %v", err, errNotSent)
	}
}
