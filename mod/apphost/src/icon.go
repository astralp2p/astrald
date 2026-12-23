package apphost

import (
	"fmt"
	"math"

	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/objects"
)

// maxIconSize is the largest Icon a registration carries: what a bytes16 holds.
//
// why a check: the JSON decoder of a bytes16 takes any length.
const maxIconSize = math.MaxUint16

var errIconTooLarge = fmt.Errorf("icon larger than %v bytes", maxIconSize)

// storeIcon stores icon as one object and returns its ID, or nil when icon is
// empty. It holds the object for this node until the request filed next times
// out; mint holds it for the app.
func (mod *Module) storeIcon(ctx *astral.Context, icon []byte) (*astral.ObjectID, error) {
	if len(icon) == 0 {
		return nil, nil
	}
	w, err := mod.Objects.WriteDefault().Create(ctx, &objects.CreateOpts{Alloc: len(icon)})
	if err != nil {
		return nil, err
	}
	defer w.Discard()

	if _, err = w.Write(icon); err != nil {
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
