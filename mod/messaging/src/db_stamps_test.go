package messaging

import (
	"testing"

	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
)

// note: the receipt-stored stamp writes once; the first acknowledgement is the
// one that happened, so a second call keeps the first instant.
func TestStampReceiptStoredWritesOnce(t *testing.T) {
	mod := testMessagingModule(t)
	recipient, id := astral.GenerateIdentity(), testID(1)
	inbox := messageRef{Box: messaging.BoxInbox, ID: id}

	mustInsertInbox(t, mod, &messaging.StoredMessage{ID: id, Sender: astral.GenerateIdentity(), Recipient: recipient, Content: "hello"})

	if err := mod.db.StampReceiptStored(recipient, id); err != nil {
		t.Fatalf("first stamp: %v", err)
	}
	first := mustReadOwn(t, mod, recipient, inbox).ReceiptStoredAt
	if first == nil {
		t.Fatal("the first stamp left receipt_stored_at unset")
	}

	if err := mod.db.StampReceiptStored(recipient, id); err != nil {
		t.Fatalf("second stamp: %v", err)
	}
	second := mustReadOwn(t, mod, recipient, inbox).ReceiptStoredAt
	if second == nil || !second.Time().Equal(first.Time()) {
		t.Fatalf("a second stamp moved receipt_stored_at from %v to %v", first, second)
	}
}

// note: an id is the peer's to mint, so one owner may hold an inbox row and an
// outbox row under it; the receipt-stored stamp belongs to the inbox row alone.
func TestStampReceiptStoredLeavesTheOwnersOutboxRowAlone(t *testing.T) {
	mod := testMessagingModule(t)
	owner, id := astral.GenerateIdentity(), testID(2)

	mustInsertInbox(t, mod, &messaging.StoredMessage{ID: id, Sender: astral.GenerateIdentity(), Recipient: owner, Content: "received"})
	mustInsertOutbox(t, mod, &messaging.StoredMessage{ID: id, Sender: owner, Recipient: astral.GenerateIdentity(), Content: "sent"})

	if err := mod.db.StampReceiptStored(owner, id); err != nil {
		t.Fatalf("stamp: %v", err)
	}

	if got := mustReadOwn(t, mod, owner, messageRef{Box: messaging.BoxInbox, ID: id}).ReceiptStoredAt; got == nil {
		t.Fatal("the inbox row is not stamped")
	}
	if got := mustReadOwn(t, mod, owner, messageRef{Box: messaging.BoxOutbox, ID: id}).ReceiptStoredAt; got != nil {
		t.Fatalf("the outbox row is stamped %v", got)
	}
}
