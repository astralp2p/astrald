package apphost

import (
	"bytes"
	"errors"
	"fmt"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/apphost"
)

// ErrInvalidApprover answers an apphost.request_approval whose approver is
// neither level.
var ErrInvalidApprover = errors.New("invalid approver: want user or manage_swarm")

// ErrTooManyOpenAppRequests answers an apphost.request_approval that would
// file an app request while the calling app, or this node, holds as many app
// requests whose Timeout has not passed as it may.
var ErrTooManyOpenAppRequests = errors.New("too many open app requests")

// The refusals of an apphost.request_approval whose input or arguments break
// a bound of apphost.CustomRequest.
var (
	ErrInvalidPayloadInput = errors.New("invalid input: want one blob, then eos")
	ErrInvalidDisplayText  = fmt.Errorf("invalid display text: want at most %d printable ASCII bytes", apphostapi.MaxCustomDisplayText)
	ErrPayloadTooLarge     = fmt.Errorf("payload too large: want at most %d bytes", apphostapi.MaxCustomPayload)
	ErrInvalidTimeout      = fmt.Errorf("invalid timeout: want above 0 and at most %v", user.RequestTimeout)
)

// The app requests this node files at most within one request hour
// (user.RequestTimeout), answered or not, whatever their Timeout: for one
// app, and for all its apps together. Contract
// requests count apart (maxOpenContractRequests).
//
// why caps, and one per app as well: as for contract requests, SwarmState is
// grow-only and every member keeps every request, and one app must not block
// the requests of the others it shares this node with (child 5 design).
const (
	maxOpenAppRequestsPerApp = 4
	maxOpenAppRequests       = 16
)

type opRequestApprovalArgs struct {
	Approver    string `query:"required"`
	DisplayText string
	Timeout     astral.Duration
	In          string
	Out         string
}

// OpRequestApproval files an app request, an apphost.CustomRequest, for an
// app this node hosts, and streams its outcome while the app stays connected.
// The app sends the payload as one blob, ended by eos. Approver names who may
// answer, DisplayText is the one line the approver reads, and Timeout is how
// long the request stays answerable, user.RequestTimeout when zero.
//
// The op re-attaches to the open app request this node filed for the app with
// the same approver, text and payload when SwarmState holds no result of it,
// and otherwise files one within the caps (openAppRequests), signed with the
// node key. It sends
// the request's entry ID, each answer to it as it arrives, and the outcome:
// this node's result, or apphost.ErrRequestExpired once the Timeout passes
// with no result. An ack of the outcome within ackTimeout records the
// delivery; while the stream lasts, no callback delivers it (deliveries).
//
// why: no named action guards this op; it answers only an app this node
// hosts, as apphost.request_contract does, and only an approver
// ApproveCustomRequestAction allows closes the request.
//
// Spec: .ai/system/protocols/apphost/ops/apphost.request_approval.md
func (mod *Module) OpRequestApproval(ctx *astral.Context, query *routing.IncomingQuery, args opRequestApprovalArgs) error {
	// why: read the web origin before accepting - EnRouteQueryExtras only
	// resolves while the query is en route, and Accept removes that entry.
	webOrigin, _ := mod.EnRouteQueryExtras(query.Nonce())[apphost.ExtraOriginWeb].(string)

	ch := query.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: an app asks its own host; a query off a link comes from a node
	// that relays for its caller.
	if query.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(query.Origin()))
	}
	// why: an app request records no origin, so its approver cannot tell a
	// page from the app.
	if webOrigin != "" {
		return ch.Send(astral.NewErrOriginNotAllowed(webOrigin))
	}
	app := query.Caller()
	if !mod.isHostedApp(ctx, app) {
		return ch.Send(auth.ErrNotPermitted)
	}
	if mod.User == nil || mod.User.Identity() == nil {
		return ch.Send(astral.Err(ErrNoUser))
	}
	approver := apphostapi.ApproverLevel(args.Approver)
	if !approver.IsValid() {
		return ch.Send(astral.Err(ErrInvalidApprover))
	}
	timeout, err := appRequestTimeout(args.Timeout)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if !validDisplayText(args.DisplayText) {
		return ch.Send(astral.Err(ErrInvalidDisplayText))
	}
	payload, err := receivePayload(ch)
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	// why after the payload: the watch reads the channel, so it starts once
	// the app has sent its input.
	w := watchAck(ctx, ch)
	defer w.stop()

	id, err := mod.appRequest(w.ctx, app, approver, args.DisplayText, payload, timeout)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	mod.deliveries.attach(id)
	defer mod.deliveries.detach(id)
	if err = ch.Send(id); err != nil {
		return err
	}
	return mod.streamOutcome(w, ch, id, app, viaStream)
}

// appRequestTimeout returns how long an app request asked with timeout stays
// answerable: user.RequestTimeout for zero, else timeout within the bound.
//
// why zero is the default: the client sends no timeout for zero, so the op
// cannot tell zero from none.
func appRequestTimeout(timeout astral.Duration) (time.Duration, error) {
	d := time.Duration(timeout)
	switch {
	case d == 0:
		return user.RequestTimeout, nil
	case d < 0, d > user.RequestTimeout:
		return 0, ErrInvalidTimeout
	}
	return d, nil
}

// validDisplayText reports whether text keeps the bound of
// CustomRequest.DisplayText: at most MaxCustomDisplayText printable ASCII
// bytes.
func validDisplayText(text string) bool {
	if len(text) > apphostapi.MaxCustomDisplayText {
		return false
	}
	for i := 0; i < len(text); i++ {
		if text[i] < 0x20 || text[i] > 0x7e {
			return false
		}
	}
	return true
}

// receivePayload reads the input of an apphost.request_approval: one blob,
// then eos. It refuses any other input and a payload over MaxCustomPayload.
func receivePayload(ch *channel.Channel) ([]byte, error) {
	var payload *astral.Blob
	for {
		obj, err := ch.Receive()
		if err != nil {
			return nil, err
		}
		switch o := obj.(type) {
		case *astral.Blob:
			if payload != nil {
				return nil, ErrInvalidPayloadInput
			}
			payload = o
		case *astral.EOS:
			if payload == nil {
				return nil, ErrInvalidPayloadInput
			}
			if len(*payload) > apphostapi.MaxCustomPayload {
				return nil, ErrPayloadTooLarge
			}
			return *payload, nil
		default:
			return nil, ErrInvalidPayloadInput
		}
	}
}

// appRequestTally is what appRequest reads of the app requests this node
// filed within the last request hour (user.RequestTimeout).
type appRequestTally struct {
	// match is the entry ID of such a request for the app with the same
	// approver, text and payload, whose Timeout has not passed, and no result
	// yet, or nil.
	match  *astral.ObjectID
	forApp int
	total  int
}

// appRequest returns the entry ID of the open app request this node filed for
// app with the same approver, text and payload, or files one within the caps.
//
// why mu: two identical calls would each find no request and file one.
// why no cache of requests: the set holds them, and it survives a restart.
func (mod *Module) appRequest(ctx *astral.Context, app *astral.Identity, approver apphostapi.ApproverLevel, text string, payload []byte, timeout time.Duration) (*astral.ObjectID, error) {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	open, err := mod.openAppRequests(ctx, app, approver, text, payload)
	switch {
	case err != nil:
		return nil, err
	case open.match != nil:
		return open.match, nil
	case open.forApp >= maxOpenAppRequestsPerApp, open.total >= maxOpenAppRequests:
		return nil, ErrTooManyOpenAppRequests
	}
	return mod.fileAppRequest(ctx, apphostapi.NewCustomRequest(mod.node.Identity(), app, approver, text, payload, timeout))
}

// openAppRequests counts the app requests this node filed within the last
// request hour (user.RequestTimeout), whatever their Timeout, those for app
// among them, and finds the one for app with the same approver, text and
// payload whose Timeout has not passed and that has no result of this node.
//
// why a request with a result counts: the caps bound how many requests this
// node adds to the grow-only set per request hour, and an approver may
// answer at once.
// why by FiledAt and not by Timeout: a request with a timeout of a moment
// expires at once, so caps over requests whose Timeout has not passed would
// let an app file without bound.
// why no re-attach to a request with a result: its outcome was given, and
// the app asks again with a fresh request.
func (mod *Module) openAppRequests(ctx *astral.Context, app *astral.Identity, approver apphostapi.ApproverLevel, text string, payload []byte) (open appRequestTally, err error) {
	self, now := mod.node.Identity(), time.Now()
	since := now.Add(-user.RequestTimeout)
	var matches []*astral.ObjectID
	closed := map[astral.ObjectID]bool{}
	err = mod.User.SwarmEach(ctx, func(id *astral.ObjectID, obj astral.Object) bool {
		switch e := obj.(type) {
		case *apphostapi.SignedCustomRequestResult:
			if !e.IsNil() && e.RequestID != nil && e.Host.IsEqual(self) {
				closed[*e.RequestID] = true
			}
		case *apphostapi.SignedCustomRequest:
			if e.IsNil() || !e.FiledBy.IsEqual(self) || !e.FiledAt.Time().After(since) {
				return true
			}
			open.total++
			if e.App.IsEqual(app) {
				open.forApp++
				if !e.Expired(now) && e.Approver == approver && string(e.DisplayText) == text && bytes.Equal(e.Payload, payload) {
					matches = append(matches, id)
				}
			}
		}
		return true
	})
	for _, id := range matches {
		if !closed[*id] {
			open.match = id
			break
		}
	}
	return open, err
}

// fileAppRequest signs body with the node key, adds it to SwarmState, and
// returns its entry ID.
func (mod *Module) fileAppRequest(ctx *astral.Context, body *apphostapi.CustomRequest) (*astral.ObjectID, error) {
	// why: SwarmState refuses a request without it, and a refusal after the
	// signature tells the app less.
	if !body.ValidBody() {
		return nil, errors.New("invalid app request")
	}
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(body.FiledBy), body)
	if err != nil {
		return nil, fmt.Errorf("sign the app request: %w", err)
	}
	id, err := mod.User.SwarmAdd(ctx, &apphostapi.SignedCustomRequest{CustomRequest: body, FiledBySig: sig})
	if err != nil {
		return nil, fmt.Errorf("file the app request: %w", err)
	}
	mod.log.Logv(1, "filed app request %v for %v at level %v", id, body.App, body.Approver)
	mod.deliveries.start(id, body)
	return id, nil
}
