package apphost

import (
	"errors"
	"fmt"
	"slices"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
)

// ErrTooManyOpenJoinRequests answers an apphost.join_group that would file a request while the calling app holds as many
// requests to join a group whose Timeout has not passed as it may.
var ErrTooManyOpenJoinRequests = errors.New("too many open requests to join an app group")

// ErrNoGroupOfRequest answers the approval of a request to join a group that SwarmState does not hold.
var ErrNoGroupOfRequest = errors.New("swarm state holds no app group of this request")

// ErrAppNotHosted answers the approval of a request to join a group whose app no member of the swarm hosts now.
var ErrAppNotHosted = errors.New("no member hosts the app of this request")

// maxOpenJoinRequestsPerApp is the requests to join a group whose Timeout has not passed, answered or not, that one app
// may file.
const maxOpenJoinRequestsPerApp = 4

type opJoinGroupArgs struct {
	Name string
	ID   *astral.ObjectID
	In   string
	Out  string
}

// OpJoinGroup asks the swarm to let an app this node hosts into the group with the name and the ID, of which
// one may be left out. It files an
// AppGroupJoinRequest, or re-attaches to the open one of the app for the group, and sends its entry ID, each answer to it
// as it arrives, and its result: the contract that gives the app AppGroupMemberRole for the group.
func (mod *Module) OpJoinGroup(ctx *astral.Context, query *routing.IncomingQuery, args opJoinGroupArgs) error {
	// why: read the web origin before accepting - EnRouteQueryExtras only
	// resolves while the query is en route, and Accept removes that entry.
	webOrigin, _ := mod.EnRouteQueryExtras(query.Nonce())[apphostmod.ExtraOriginWeb].(string)

	conn := query.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	app := query.Caller()
	if refusal := mod.refuseAppCaller(ctx, app, query.Origin(), webOrigin); refusal != nil {
		return ch.Send(refusal)
	}
	groups, err := mod.appGroups(ctx)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	i := slices.IndexFunc(groups, func(g *apphostapi.AppGroupInfo) bool {
		return (args.Name == "" || string(g.Name) == args.Name) && (args.ID == nil || g.ID.IsEqual(args.ID))
	})
	if i < 0 || (args.Name == "" && args.ID == nil) {
		return ch.Send(apphostapi.ErrAppGroupNotFound)
	}
	group := groups[i]
	if mod.isGroupMember(ctx, app, group.ID) {
		return ch.Send(apphostapi.ErrAlreadyAppGroupMember)
	}

	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	id, err := mod.groupJoinRequest(waitCtx, app, group.ID)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if err = ch.Send(id); err != nil {
		return err
	}
	res, err := mod.User.SwarmAwait(waitCtx, id, func(answer astral.Object) { _ = ch.Send(answer) })
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(res)
}

// groupJoinRequest returns the entry ID of the open request of app to join the group that has no result, or files one
// within the cap, signed with the key of the app.
//
// why mu: two calls would each find no request and file one.
func (mod *Module) groupJoinRequest(ctx *astral.Context, app *astral.Identity, groupID *astral.ObjectID) (*astral.ObjectID, error) {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	match, open, err := mod.openJoinRequests(ctx, app, groupID)
	switch {
	case err != nil:
		return nil, err
	case match != nil:
		return match, nil
	case open >= maxOpenJoinRequestsPerApp:
		return nil, ErrTooManyOpenJoinRequests
	}

	body := apphostapi.NewAppGroupJoinRequest(app, groupID)
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(app), body)
	if err != nil {
		return nil, fmt.Errorf("sign the request to join the app group: %w", err)
	}
	id, err := mod.User.SwarmAdd(ctx, &apphostapi.SignedAppGroupJoinRequest{AppGroupJoinRequest: body, FiledBySig: sig})
	if err != nil {
		return nil, fmt.Errorf("file the request to join the app group: %w", err)
	}
	return id, nil
}

// openJoinRequests counts the requests of app to join a group whose Timeout has not passed, and finds the one for the
// group that has no result.
//
// why a request with a result matches nothing: the app is no member when it joins, so the contract of that request
// makes it none any more, and only a new request can.
func (mod *Module) openJoinRequests(ctx *astral.Context, app *astral.Identity, groupID *astral.ObjectID) (match *astral.ObjectID, open int, err error) {
	now := time.Now()
	var matches []*astral.ObjectID
	answered := map[astral.ObjectID]bool{}
	err = mod.User.SwarmEach(ctx, func(id *astral.ObjectID, obj astral.Object) bool {
		switch e := obj.(type) {
		case *authapi.SignedContract:
			if !e.IsNil() && e.RequestID != nil && e.Subject.IsEqual(app) {
				answered[*e.RequestID] = true
			}
		case *apphostapi.SignedAppGroupJoinRequest:
			if e.IsNil() || !e.FiledBy.IsEqual(app) || !now.Before(e.Timeout.Time()) {
				return true
			}
			open++
			if e.GroupID.IsEqual(groupID) {
				matches = append(matches, id)
			}
		}
		return true
	})
	for _, id := range matches {
		if !answered[*id] {
			return id, open, err
		}
	}
	return nil, open, err
}
