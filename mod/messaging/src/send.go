package messaging

import (
	"context"
	"errors"
	"fmt"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/messaging"
	"github.com/astralp2p/astral-go/astral"
)

// Delivery outcomes. errNotAdmitted is apart from errUnreachable because a turned-away sender must stop and a sender that found nobody must retry.
var (
	errNotAdmitted = errors.New("the recipient does not take messages from you")
	errUnreachable = errors.New("the recipient took nothing; they may not exist, or their node may be unreachable")
	errNotSent     = errors.New("the message did not leave this node")
	errRefused     = errors.New("the recipient's node refused it")
	errNoAnswer    = errors.New("the message left and nothing came back")
)

// SendMessage puts one message from the sender to the recipient the request
// names, and answers the id it is stored under.
func (mod *Module) SendMessage(_ context.Context, sender *astral.Identity, req *messaging.SendMessageRequest) (id messaging.MessageID, err error) {
	if !mod.hosts(sender) {
		return id, errNotParticipant
	}
	if req == nil {
		return id, errors.New("the request names no message")
	}

	return mod.sendMessage(sender, string(req.To), string(req.Content), req.ParentID)
}

// sendMessage puts one message to a recipient and records what became of it.
// It answers the id the message was stored under, which is also the value a
// later message names as its parent.
func (mod *Module) sendMessage(senderID *astral.Identity, to, content string, parent messaging.MessageID) (id messaging.MessageID, err error) {
	targetID, err := mod.resolveRecipient(senderID, to)
	if err != nil {
		return id, err
	}

	if len(content) > mod.config.MaxPayloadBytes {
		return id, fmt.Errorf("content is over %v bytes", mod.config.MaxPayloadBytes)
	}

	if err = mod.checkParent(senderID, parent); err != nil {
		return id, err
	}

	msg := &messaging.Message{
		ID:       messaging.NewMessageID(),
		Content:  astral.String32(content),
		ParentID: parent,
	}

	// why nothing above this writes a row: a stored refusal would tell a refusing recipient from a missing one.
	err = mod.whileIndexed(senderID, func() error {
		return mod.db.InsertOutbox(&messaging.StoredMessage{
			ID:        msg.ID,
			Sender:    senderID,
			Recipient: targetID,
			Content:   msg.Content,
			ParentID:  parent,
		})
	})
	if err != nil {
		return id, err
	}

	if err = mod.deliverMessage(senderID, targetID, msg); err != nil {
		mod.noteDeliveryFailed(senderID, msg.ID, err)

		// why one message for every case: the sent list holds which one happened.
		return id, fmt.Errorf("delivery failed: %v", err)
	}

	if err = mod.db.StampLanded(senderID, msg.ID); err != nil {
		mod.log.Error("outbox %v: stamping landed_at: %v", msg.ID, err)
	}

	return msg.ID, nil
}

// checkParent refuses a parent the sender does not hold, which the recipient's node would refuse after the outbox row is written.
func (mod *Module) checkParent(senderID *astral.Identity, parent messaging.MessageID) error {
	if parent.IsZero() {
		return nil
	}

	held, err := mod.db.Holds(senderID, parent)
	if err != nil {
		return err
	}
	if !held {
		return errors.New("cannot answer a message you do not hold")
	}
	return nil
}

// resolveRecipient answers who a name means, if this participant may reach
// them. All three refusals answer the same words, so existence does not leak.
func (mod *Module) resolveRecipient(senderID *astral.Identity, to string) (*astral.Identity, error) {
	unknown := fmt.Errorf("unknown recipient: %v", to)

	targetID, err := mod.Dir.ResolveIdentity(to)
	if err != nil {
		return nil, unknown
	}

	// why the empty name is refused here: ResolveIdentity answers the Anyone identity for an empty string rather than an error.
	if targetID.IsZero() {
		return nil, unknown
	}

	// why the sender's own side is asked: the recipient's side is asked where the delivery arrives.
	if !mod.Auth.Authorize(mod.ctx, &messaging.SendMessageAction{
		Check: auth.NewCheck(senderID),
		ToID:  targetID,
	}) {
		return nil, unknown
	}

	return targetID, nil
}

// noteDeliveryFailed records what became of a send that did not land.
// errNoAnswer stamps nothing, because an answer that never arrived proves nothing about the write.
func (mod *Module) noteDeliveryFailed(senderID *astral.Identity, id messaging.MessageID, cause error) {
	if errors.Is(cause, errNoAnswer) {
		return
	}

	if err := mod.db.StampFailed(senderID, id); err != nil {
		mod.log.Error("outbox %v: stamping failed_at: %v", id, err)
	}

	// why only these two leave words: they are the recipient's side saying no.
	if !errors.Is(cause, errRefused) && !errors.Is(cause, errNotAdmitted) {
		return
	}
	if err := mod.db.SetErr(senderID, id, cause.Error()); err != nil {
		mod.log.Error("outbox %v: recording the refusal: %v", id, err)
	}
}
