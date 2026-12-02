package messaging

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/messaging"
)

// note: testMessagingModule wires a stubDir with no alias, and "ghost" does not
// parse as an identity, so the name resolves to nothing.
func TestQueryRefusesAnUnknownSender(t *testing.T) {
	mod := testMessagingModule(t)

	_, err := mod.query(messaging.ListMessagesRequest{List: messaging.ListInbox, From: "ghost"})

	var unknown *unknownPeerError
	if !errors.As(err, &unknown) {
		t.Fatalf("err = %v (%T), want *unknownPeerError", err, err)
	}
	if err.Error() != "unknown correspondent: ghost" {
		t.Fatalf("err = %q, want %q", err.Error(), "unknown correspondent: ghost")
	}
}

func TestQueryRefusesAnUnknownRecipient(t *testing.T) {
	mod := testMessagingModule(t)

	_, err := mod.query(messaging.ListMessagesRequest{List: messaging.ListOutbox, To: "ghost"})

	var unknown *unknownPeerError
	if !errors.As(err, &unknown) {
		t.Fatalf("err = %v (%T), want *unknownPeerError", err, err)
	}
	if err.Error() != "unknown correspondent: ghost" {
		t.Fatalf("err = %q, want %q", err.Error(), "unknown correspondent: ghost")
	}
}

func TestMessageRefValidateRefusesABoxThatIsNoDirection(t *testing.T) {
	err := messageRef{Box: "trash", ID: testID(1)}.validate()
	if err == nil || err.Error() != "box is inbox or outbox, not trash" {
		t.Fatalf("err = %v, want %q", err, "box is inbox or outbox, not trash")
	}
}

func TestMessageRefValidateAcceptsEitherDirection(t *testing.T) {
	for _, box := range []string{messaging.BoxInbox, messaging.BoxOutbox} {
		if err := (messageRef{Box: box, ID: testID(1)}).validate(); err != nil {
			t.Fatalf("box %v: err = %v, want nil", box, err)
		}
	}
}
