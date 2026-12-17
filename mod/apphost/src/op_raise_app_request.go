package apphost

import (
	"errors"
	"fmt"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
)

// ErrInvalidAppRequest answers an apphost.raise_app_request whose subject or
// intent ValidBody refuses.
var ErrInvalidAppRequest = errors.New("invalid app request")

// ErrTooManyOpenAppRequests answers an apphost.raise_app_request while the
// calling app holds as many requests whose Timeout has not passed as it may.
var ErrTooManyOpenAppRequests = errors.New("too many open app requests")

// maxOpenAppRequestsPerApp is the AppRequests whose Timeout has not passed,
// answered or not, that one app may file.
//
// why a cap per app and none per node: SwarmState is grow-only and every
// member keeps every request, and the cap bounds one app.
const maxOpenAppRequestsPerApp = 64

type opRaiseAppRequestArgs struct {
	Subject *astral.Identity `query:"required"`
	Intent  string           `query:"required"`
	In      string
	Out     string
}

// OpRaiseAppRequest files an AppRequest of an app this node hosts: FiledBy the
// caller, for the subject and the intent, signed with the app's key, and sends
// the entry ID. The op waits for no answer; the app reads the answers from
// SwarmState (user.follow_swarm_state).
//
// why the gates of apphost.request_contract: the request speaks for the app,
// so a caller off a link or a web page, which cannot be told from the app,
// files none.
func (mod *Module) OpRaiseAppRequest(ctx *astral.Context, query *routing.IncomingQuery, args opRaiseAppRequestArgs) error {
	// why: read the web origin before accepting - EnRouteQueryExtras only
	// resolves while the query is en route, and Accept removes that entry.
	webOrigin, _ := mod.EnRouteQueryExtras(query.Nonce())[apphostmod.ExtraOriginWeb].(string)

	ch := channel.New(query.AcceptRaw(), channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if query.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(query.Origin()))
	}
	if webOrigin != "" {
		return ch.Send(astral.NewErrOriginNotAllowed(webOrigin))
	}
	app := query.Caller()
	// why: this node would sign the request with its own key (core/router.go promotes a caller-less local query).
	if app.IsEqual(mod.node.Identity()) {
		return ch.Send(auth.ErrNotPermitted)
	}
	if !mod.Auth.Authorize(ctx, &apphostapi.HostedIdentityRole{RoleCheck: auth.RoleCheck{Check: auth.NewCheck(app)}}) {
		return ch.Send(auth.ErrNotPermitted)
	}
	if mod.User == nil || mod.User.Identity() == nil {
		return ch.Send(astral.Err(ErrNoUser))
	}

	body := apphostapi.NewAppRequest(app, args.Subject, args.Intent)
	if !body.ValidBody() {
		return ch.Send(astral.Err(ErrInvalidAppRequest))
	}
	id, err := mod.raiseAppRequest(ctx, body)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(id)
}

// raiseAppRequest signs body with the key of its filer, which this node holds
// since it minted the app, and adds the request to SwarmState within the cap.
//
// why mu: two calls would each count the same open requests and file one over
// the cap.
func (mod *Module) raiseAppRequest(ctx *astral.Context, body *apphostapi.AppRequest) (*astral.ObjectID, error) {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	open, err := mod.openAppRequests(ctx, body.FiledBy)
	switch {
	case err != nil:
		return nil, err
	case open >= maxOpenAppRequestsPerApp:
		return nil, ErrTooManyOpenAppRequests
	}

	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(body.FiledBy), body)
	if err != nil {
		return nil, fmt.Errorf("sign the app request: %w", err)
	}
	id, err := mod.User.SwarmAdd(ctx, &apphostapi.SignedAppRequest{AppRequest: body, FiledBySig: sig})
	if err != nil {
		return nil, fmt.Errorf("file the app request: %w", err)
	}
	return id, nil
}

// openAppRequests counts the AppRequests of app whose Timeout has not passed,
// as openContractRequests counts the contract requests of this node.
func (mod *Module) openAppRequests(ctx *astral.Context, app *astral.Identity) (open int, err error) {
	now := time.Now()
	err = mod.User.SwarmEach(ctx, func(_ *astral.ObjectID, obj astral.Object) bool {
		e, ok := obj.(*apphostapi.SignedAppRequest)
		if ok && !e.IsNil() && e.FiledBy.IsEqual(app) && now.Before(e.Timeout.Time()) {
			open++
		}
		return true
	})
	return open, err
}
