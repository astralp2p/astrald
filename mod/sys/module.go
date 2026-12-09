package sys

import (
	"errors"

	"github.com/astralp2p/astral-go/astral"
)

const ModuleName = "sys"

// ErrPoliciesRemoved is the answer sys.register_manager sends to a request
// that names Policies: the node binds no policy delegate to the manager.
var ErrPoliciesRemoved = errors.New("policies are removed: send no Policies")

// Module is the public API surface of the sys module: the node's state and
// its manager. See .ai/system/protocols/sys/README.md.
type Module interface {
	// Manager returns the App identity sys.register_manager appointed, or nil.
	Manager() *astral.Identity

	// NodeState returns the node's state, one of user.StateFresh,
	// user.StateUnclaimed and user.StateClaimed.
	NodeState(ctx *astral.Context) string
}
