package apphost

import (
	"fmt"
	"math"

	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/objects"
)

// maxAttachmentsSize is the largest Attachments a registration carries: what a
// bytes16 holds.
//
// why a check: the JSON decoder of a bytes16 takes any length.
const maxAttachmentsSize = math.MaxUint16

var errAttachmentsTooLarge = fmt.Errorf("attachments larger than %v bytes", maxAttachmentsSize)

// storeAttachments stores data, the Attachments of a registration, as one
// object and returns its ID, or nil when data is empty. It holds the object for
// this node until the request filed next times out; mint holds it for the app.
//
// note: the bytes are stored as they came. The node does not interpret them.
func (mod *Module) storeAttachments(ctx *astral.Context, data []byte) (*astral.ObjectID, error) {
	if len(data) == 0 {
		return nil, nil
	}
	w, err := mod.Objects.WriteDefault().Create(ctx, &objects.CreateOpts{Alloc: len(data)})
	if err != nil {
		return nil, err
	}
	defer w.Discard()

	if _, err = w.Write(data); err != nil {
		return nil, err
	}
	id, err := w.Commit()
	if err != nil {
		return nil, err
	}

	open := astral.Duration(userapi.RequestTimeout)
	if err = mod.db.HoldObject(mod.node.Identity(), id, &open); err != nil {
		return nil, err
	}
	return id, nil
}
