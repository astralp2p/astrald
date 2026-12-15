package user

import (
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// The management permits Holds reads.
var (
	manageSwarmAction    = user.ManageSwarmAction{}.ObjectType()
	manageUserDataAction = user.ManageUserDataAction{}.ObjectType()
)

// Holds reports whether id holds action, a management permit: an active
// management contract of action to id, id a member in force and not expelled,
// issued by the user. See usermod.Module.Holds.
//
// note: reads the auth index, as IsSwarmMember does.
// note: where a comment says a Privileged node, it means a holder of
// ManageSwarmAction, and a Trusted node a holder of ManageUserDataAction; the
// former tiers gave those names. The powers are independent: a Privileged node
// is Trusted only when it holds both.
func (mod *Module) Holds(id *astral.Identity, action string) bool {
	return mod.heldUntil(id, action).Time().After(time.Now())
}

// heldUntil returns the latest expiry among the active management contracts
// of action that the user issued to id, or the zero time. It is zero while id
// is no member in force or is expelled (IsSwarmMember), on an unclaimed node,
// for an action that is no management permit, and when the contracts cannot
// be read.
func (mod *Module) heldUntil(id *astral.Identity, action string) (until astral.Time) {
	swarmUser, proto := mod.Identity(), astral.New(action)
	if swarmUser.IsZero() || id.IsZero() || proto == nil || !mod.IsSwarmMember(id) {
		return until
	}
	contracts, err := mod.Auth.SignedContracts().WithIssuer(swarmUser).WithSubject(id).WithAction(proto).Find(mod.ctx)
	if err != nil {
		return until // why: a lookup fault holds nothing
	}
	for _, c := range contracts {
		if a, ok := user.ManagementOf(c.Contract); !ok || a != action {
			continue
		}
		if c.ExpiresAt.Time().After(until.Time()) {
			until = c.ExpiresAt
		}
	}
	return until
}
