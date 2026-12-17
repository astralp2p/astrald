package nearby

import (
	nearbyapi "github.com/astralp2p/astral-go/api/nearby"
	"github.com/astralp2p/astral-go/astral"
	nearbymod "github.com/astralp2p/astrald/mod/nearby"
)

const MaxAttachmentSize = 4 * 1024 // 4 KiB

var _ nearbymod.Composition = &Composition{}

// Composition is the mutable context passed to each Composer during status construction,
// scoping attachments to a specific receiver and enforcing the size limit.
type Composition struct {
	receiver *astral.Identity
	s        *nearbyapi.StatusMessage
}

func (c *Composition) Receiver() *astral.Identity {
	return c.receiver
}

// Attach appends an object to the status message. It refuses a StatusProof, which only
// the nearby module appends, and an object whose serialized size exceeds MaxAttachmentSize.
func (c *Composition) Attach(o astral.Object) error {
	if _, ok := o.(*nearbyapi.StatusProof); ok {
		return nearbymod.ErrStatusProofAttached
	}
	objectID, _ := astral.ResolveObjectID(o)
	if objectID.Size > MaxAttachmentSize {
		return nearbymod.ErrObjectTooLarge
	}
	return c.s.Attachments.Append(o)
}
