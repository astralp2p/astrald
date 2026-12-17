package auth

import (
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// todo: delete with auth.SudoAction once apphost asks shell.SudoAction.
func (mod *Module) AuthorizeSudo(_ *astral.Context, a *auth.SudoAction) bool {
	return !a.AsID.IsZero() && a.Actor().IsEqual(a.AsID)
}
