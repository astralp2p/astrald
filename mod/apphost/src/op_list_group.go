package apphost

import (
	"slices"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
)

type opListGroupArgs struct {
	Name    string
	Purpose string
	Joined  bool
	Out     string
}

// OpListGroup streams the app groups of the swarm that match every filter given, the oldest first, then EOS. Joined
// keeps the groups the caller is a member of.
func (mod *Module) OpListGroup(ctx *astral.Context, query *routing.IncomingQuery, args opListGroupArgs) error {
	ch := query.Accept(channel.WithOutputFormat(args.Out))
	defer ch.Close()

	caller := query.Caller()
	if !mod.Auth.Authorize(ctx, &apphostapi.HostedIdentityRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(caller)}}) {
		return ch.Send(auth.ErrNotPermitted)
	}
	if mod.User == nil || mod.User.Identity() == nil {
		return ch.Send(astral.Err(ErrNoUser))
	}

	groups, err := mod.appGroups(ctx)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	groups = slices.DeleteFunc(groups, func(g *apphostapi.AppGroupInfo) bool {
		return args.Name != "" && string(g.Name) != args.Name || args.Purpose != "" && string(g.Purpose) != args.Purpose
	})
	if err = mod.addGroupMembers(ctx, groups); err != nil {
		return ch.Send(astral.Err(err))
	}
	for _, g := range groups {
		if args.Joined && !slices.ContainsFunc(g.Members, caller.IsEqual) {
			continue
		}
		if err = ch.Send(g); err != nil {
			return err
		}
	}
	return ch.Send(&astral.EOS{})
}
