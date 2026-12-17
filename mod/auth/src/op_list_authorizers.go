package auth

import (
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

type opListAuthorizersArgs struct {
	Out string
}

// OpListAuthorizers sends every persisted external authorizer assignment, then
// EOS. A token value is never sent; a token file or variable is sent by name.
func (mod *Module) OpListAuthorizers(ctx *astral.Context, q *routing.IncomingQuery, args opListAuthorizersArgs) error {
	ch := channel.New(q.AcceptRaw(), channel.WithOutputFormat(args.Out))
	defer ch.Close()

	if !mod.Authorize(authmod.WithQueryOrigin(ctx, q.Origin()), &authapi.AdminManageAppsAction{Action: authapi.NewAction(q.Caller())}) {
		return ch.Send(authapi.ErrNotPermitted)
	}

	for _, a := range mod.listedAssignments() {
		if err := ch.Send(a); err != nil {
			return err
		}
	}

	return ch.Send(&astral.EOS{})
}

// listedAssignments returns copies of the persisted assignments without their
// token values.
func (mod *Module) listedAssignments() []*authapi.AuthorizerAssignment {
	var list []*authapi.AuthorizerAssignment
	for _, a := range mod.assignments() {
		listed := *a
		listed.TokenValue = ""
		list = append(list, &listed)
	}
	return list
}
