package apphost

import (
	"errors"
	"fmt"
	"slices"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
)

// ErrTooManyAppGroups answers an apphost.create_group of an app that has created as many groups as it may.
var ErrTooManyAppGroups = errors.New("too many app groups")

// maxAppGroupsPerApp is the groups one app may create.
//
// why a cap: no one approves a group, SwarmState is grow-only and every member keeps every group.
const maxAppGroupsPerApp = 16

type opCreateGroupArgs struct {
	Name    string `query:"required"`
	Purpose string `query:"required"`
	In      string
	Out     string
}

// OpCreateGroup creates an app group for an app this node hosts and sends its ID. The app is its first member.
func (mod *Module) OpCreateGroup(ctx *astral.Context, query *routing.IncomingQuery, args opCreateGroupArgs) error {
	// why: read the web origin before accepting - EnRouteQueryExtras only
	// resolves while the query is en route, and Accept removes that entry.
	webOrigin, _ := mod.EnRouteQueryExtras(query.Nonce())[apphostmod.ExtraOriginWeb].(string)

	ch := query.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if refusal := mod.refuseAppCaller(ctx, query.Caller(), query.Origin(), webOrigin); refusal != nil {
		return ch.Send(refusal)
	}
	id, err := mod.createAppGroup(ctx, &apphostapi.AppGroup{
		Host:      mod.node.Identity(),
		CreatedBy: query.Caller(),
		CreatedAt: astral.Now(),
		Name:      astral.String8(args.Name),
		Purpose:   astral.String8(args.Purpose),
	})
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(id)
}

// createAppGroup signs body as this node and adds the group to SwarmState, unless a group has its name.
//
// why mu: two calls would each find the name free.
func (mod *Module) createAppGroup(ctx *astral.Context, body *apphostapi.AppGroup) (*astral.ObjectID, error) {
	if !body.ValidBody() {
		return nil, apphostapi.ErrInvalidAppGroup
	}
	mod.mu.Lock()
	defer mod.mu.Unlock()

	groups, err := mod.appGroups(ctx)
	if err != nil {
		return nil, err
	}
	if appGroupNamed(groups, string(body.Name)) != nil {
		return nil, apphostapi.ErrAppGroupExists
	}
	groups = slices.DeleteFunc(groups, func(g *apphostapi.AppGroupInfo) bool { return !g.CreatedBy.IsEqual(body.CreatedBy) })
	if len(groups) >= maxAppGroupsPerApp {
		return nil, ErrTooManyAppGroups
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(body.Host), body)
	if err != nil {
		return nil, fmt.Errorf("sign the app group: %w", err)
	}
	id, err := mod.User.SwarmAdd(ctx, &apphostapi.SignedAppGroup{AppGroup: body, HostSig: sig})
	if err != nil {
		return nil, fmt.Errorf("add the app group: %w", err)
	}
	return id, nil
}
