package messaging

import (
	"context"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
)

func TestReadRequestOfRefusesANilRequest(t *testing.T) {
	_, err := readRequestOf(nil)
	if err == nil || err.Error() != "name at least one message to read" {
		t.Fatalf("err = %v, want %q", err, "name at least one message to read")
	}
}

func TestReadRequestOfRefusesANilRef(t *testing.T) {
	req := &messaging.ReadMessagesRequest{
		Refs: []*messaging.MessageRef{{Box: messaging.BoxInbox, ID: testID(1)}, nil},
	}

	_, err := readRequestOf(req)
	if err == nil || err.Error() != "a message ref names no message" {
		t.Fatalf("err = %v, want %q", err, "a message ref names no message")
	}
}

func TestMailboxOfANilRequestNamesNone(t *testing.T) {
	if got := mailboxOf(nil); got != nil {
		t.Fatalf("mailboxOf(nil) = %v, want nil", got)
	}
}

// note: the row under the owner's inbox is what proves the refusal stamped
// nothing; a refused read hands no body out.
func TestReadMessagesRefusesANilRequestAndStampsNothing(t *testing.T) {
	mod := testMessagingModule(t)
	owner := hostedParticipant(t, mod)
	ref := messageRef{Box: messaging.BoxInbox, ID: testID(1)}
	mustInsertInbox(t, mod, &messaging.StoredMessage{ID: ref.ID, Sender: astral.GenerateIdentity(), Recipient: owner, Content: "x"})

	res, err := mod.ReadMessages(context.Background(), owner, nil)
	if err == nil || err.Error() != "name at least one message to read" {
		t.Fatalf("err = %v, want %q", err, "name at least one message to read")
	}
	if res != nil {
		t.Fatalf("result = %+v, want nil", res)
	}
	if row := mustReadOwn(t, mod, owner, ref); row.ReadAt != nil {
		t.Fatal("a refused read stamped the owner's row read")
	}
}

// note: an empty request passes readRequestOf and is refused by
// readRequest.validate inside readMessages.
func TestReadMessagesRefusesAnEmptyRequest(t *testing.T) {
	mod := testMessagingModule(t)
	owner := hostedParticipant(t, mod)

	if _, err := readRequestOf(&messaging.ReadMessagesRequest{}); err != nil {
		t.Fatalf("readRequestOf(empty) err = %v, want nil", err)
	}

	res, err := mod.ReadMessages(context.Background(), owner, &messaging.ReadMessagesRequest{})
	if err == nil || err.Error() != "name at least one message to read" {
		t.Fatalf("err = %v, want %q", err, "name at least one message to read")
	}
	if res != nil {
		t.Fatalf("result = %+v, want nil", res)
	}
}

// why: readMessages is called directly because ReadMessages asks hosts first,
// and hosts asks the real auth module over the same closed store, so it never
// reaches FindMany.
func TestReadMessagesOverAClosedStoreReturnsTheFindError(t *testing.T) {
	mod := testMessagingModule(t)
	owner := hostedParticipant(t, mod)
	ref := messageRef{Box: messaging.BoxInbox, ID: testID(1)}
	mustInsertInbox(t, mod, &messaging.StoredMessage{ID: ref.ID, Sender: astral.GenerateIdentity(), Recipient: owner, Content: "x"})

	pool, err := mod.db.DB.DB()
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	if err = pool.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	res, err := mod.readMessages(owner, readRequest{Refs: []messageRef{ref}})
	if err == nil || !strings.Contains(err.Error(), "database is closed") {
		t.Fatalf("err = %v, want the store's closed-database error", err)
	}
	if len(res.Messages) != 0 {
		t.Fatalf("messages = %v, want none", res.Messages)
	}
	// note: a store that cannot answer is not a miss (db_messages.go FindMany).
	if len(res.NotFound) != 0 {
		t.Fatalf("not found = %v, want none", res.NotFound)
	}
}
