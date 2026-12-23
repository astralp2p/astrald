package messaging

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
)

// Every refusal of a recipient reads the same, so a sender cannot tell a name
// nobody holds from a name it may not reach.
func TestResolveRecipientRefusesWithOneAnswer(t *testing.T) {
	for _, c := range []struct {
		name  string
		to    string
		setup func(mod *Module)
	}{
		{"a name the directory does not hold", "nobody", func(*Module) {}},
		{"a name that resolves to the zero identity", "anyone", func(mod *Module) {
			mod.Dir.(*stubDir).aliases["anyone"] = &astral.Identity{}
		}},
		{"a name the sender may not reach", "peer", func(mod *Module) {
			mod.Dir.(*stubDir).aliases["peer"] = astral.GenerateIdentity()
			mod.Auth = &fakeAuth{Module: authorityOf(mod), allow: false}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod := testMessagingModule(t)
			sender := hostedParticipant(t, mod)
			c.setup(mod)

			target, err := mod.resolveRecipient(sender, c.to)

			if target != nil {
				t.Fatalf("resolved %v, want no identity", target)
			}
			if want := "unknown recipient: " + c.to; err == nil || err.Error() != want {
				t.Fatalf("got %v, want %q", err, want)
			}
		})
	}
}

// A recipient the sender may reach resolves, and the sender's own side is the
// one asked: the action names the sender and the recipient.
func TestResolveRecipientAsksTheSendersSide(t *testing.T) {
	mod := testMessagingModule(t)
	sender, peer := hostedParticipant(t, mod), astral.GenerateIdentity()
	mod.Dir.(*stubDir).aliases["peer"] = peer
	auth := &fakeAuth{Module: authorityOf(mod), allow: true}
	mod.Auth = auth

	target, err := mod.resolveRecipient(sender, "peer")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !target.IsEqual(peer) {
		t.Fatalf("resolved %v, want %v", target, peer)
	}

	auth.mu.Lock()
	defer auth.mu.Unlock()
	for _, asked := range auth.asked {
		if a, ok := asked.(*messaging.SendMessageAction); ok && a.ToID.IsEqual(peer) && a.Actor().IsEqual(sender) {
			return
		}
	}
	t.Fatalf("the sender's side was asked %v, want a send of the sender to the peer", auth.asked)
}

// A send that cannot be taken is turned away before any row is written, so a
// refusal never shows up in the sent list.
func TestASendRefusedUpFrontWritesNoRow(t *testing.T) {
	mod := testMessagingModule(t)
	sender, outsider, peer := hostedParticipant(t, mod), astral.GenerateIdentity(), hostedParticipant(t, mod)
	mod.Dir.(*stubDir).aliases["peer"] = peer

	for _, c := range []struct {
		name   string
		sender *astral.Identity
		req    *messaging.SendMessageRequest
		want   string
	}{
		{"no request", sender, nil, "the request names no message"},
		{"a sender that is no participant", outsider,
			&messaging.SendMessageRequest{To: "peer", Content: "hi"}, errNotParticipant.Error()},
		{"content over the limit", sender,
			&messaging.SendMessageRequest{To: "peer", Content: astral.String32(strings.Repeat("x", mod.config.MaxPayloadBytes+1))},
			fmt.Sprintf("content is over %v bytes", mod.config.MaxPayloadBytes)},
		{"a parent the sender does not hold", sender,
			&messaging.SendMessageRequest{To: "peer", Content: "hi", ParentID: messaging.NewMessageID()},
			"cannot answer a message you do not hold"},
	} {
		t.Run(c.name, func(t *testing.T) {
			id, err := mod.SendMessage(context.Background(), c.sender, c.req)

			if err == nil || err.Error() != c.want {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			if !id.IsZero() {
				t.Fatalf("answered id %v with the refusal", id)
			}
			if n := countOwned(t, mod.db, sender); n != 0 {
				t.Fatalf("the sender holds %v rows, want none", n)
			}
		})
	}
}

// What the sent list shows follows what the delivery proved. A lost answer
// proves nothing and stamps nothing; a recipient found nowhere is a failure
// with no words; a refusal is a failure that keeps the recipient's words.
func TestNoteDeliveryFailedStampsWhatTheCauseProves(t *testing.T) {
	refused := fmt.Errorf("%w: full", errRefused)

	for _, c := range []struct {
		name    string
		cause   error
		failed  bool
		wantErr string
	}{
		{"an answer that never came", fmt.Errorf("%w: eof", errNoAnswer), false, ""},
		{"a recipient nobody took", errUnreachable, true, ""},
		{"a refusal", refused, true, refused.Error()},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod := testMessagingModule(t)
			sender, recipient := hostedParticipant(t, mod), astral.GenerateIdentity()
			id := messaging.NewMessageID()
			mustInsertOutbox(t, mod, &messaging.StoredMessage{ID: id, Sender: sender, Recipient: recipient, Content: "hi"})

			mod.noteDeliveryFailed(sender, id, c.cause)

			row := mustReadOwn(t, mod, sender, messageRef{Box: messaging.BoxOutbox, ID: id})
			if got := row.FailedAt != nil; got != c.failed {
				t.Fatalf("failed_at set is %v, want %v", got, c.failed)
			}
			switch {
			case c.wantErr == "" && row.Err != nil:
				t.Fatalf("err is %q, want none", *row.Err)
			case c.wantErr != "" && (row.Err == nil || string(*row.Err) != c.wantErr):
				t.Fatalf("err is %v, want %q", row.Err, c.wantErr)
			}
		})
	}
}

// A send the recipient's node refused in-band comes back to the sender as a
// failed delivery, and the sent row keeps both the stamp and the words.
func TestASendTheRecipientRefusedIsStampedFailedWithItsWords(t *testing.T) {
	mod, _ := deliveryTo(t, answerWith(astral.NewError("mailbox full")))
	sender, peer := hostedParticipant(t, mod), astral.GenerateIdentity()
	mod.Dir.(*stubDir).aliases["peer"] = peer

	_, err := mod.sendMessage(sender, "peer", "hi", messaging.MessageID{})

	if err == nil || !strings.HasPrefix(err.Error(), "delivery failed: ") {
		t.Fatalf("got %v, want a failed delivery", err)
	}

	rows := listOutbox(t, mod, sender)
	if len(rows) != 1 {
		t.Fatalf("the sender holds %v outbox rows, want 1", len(rows))
	}
	row := rows[0]
	if row.FailedAt == nil || row.LandedAt != nil {
		t.Fatalf("failed_at %v landed_at %v, want a failed row", row.FailedAt, row.LandedAt)
	}
	if row.Err == nil || !strings.Contains(string(*row.Err), "mailbox full") {
		t.Fatalf("err is %v, want the recipient's words", row.Err)
	}
}

// A send whose answer is lost may have been stored, so the sent row is left as
// it was written: neither landed nor failed.
func TestASendWhoseAnswerIsLostIsLeftUnstamped(t *testing.T) {
	mod, _ := deliveryTo(t, answerWith(nil))
	sender, peer := hostedParticipant(t, mod), astral.GenerateIdentity()
	mod.Dir.(*stubDir).aliases["peer"] = peer

	_, err := mod.sendMessage(sender, "peer", "hi", messaging.MessageID{})

	if err == nil || !strings.Contains(err.Error(), errNoAnswer.Error()) {
		t.Fatalf("got %v, want the lost answer named", err)
	}

	rows := listOutbox(t, mod, sender)
	if len(rows) != 1 {
		t.Fatalf("the sender holds %v outbox rows, want 1", len(rows))
	}
	if row := rows[0]; row.FailedAt != nil || row.LandedAt != nil || row.Err != nil {
		t.Fatalf("failed_at %v landed_at %v err %v, want a row stamped with nothing", row.FailedAt, row.LandedAt, row.Err)
	}
}

// listOutbox answers the owner's outbox rows as the sender sees them.
func listOutbox(t *testing.T, mod *Module, owner *astral.Identity) []*messaging.StoredMessage {
	t.Helper()

	var rows []dbMessage
	if err := mod.db.Where("owner = ? AND box = ?", owner, messaging.BoxOutbox).Find(&rows).Error; err != nil {
		t.Fatalf("list outbox: %v", err)
	}

	out := make([]*messaging.StoredMessage, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].stored())
	}
	return out
}
