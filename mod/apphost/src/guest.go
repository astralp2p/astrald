package apphost

import (
	"context"
	"errors"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"io"
	"net"
	"strings"
	"sync/atomic"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/streams"
)

// Mode is the wire format used by a Guest connection.
type Mode int

const (
	ModeBinary Mode = iota
	ModeJSON
)

// Guest represents an active connection with a guest.
type Guest struct {
	*channel.Channel
	mod       *Module
	mode      Mode
	guestID   *astral.Identity
	conn      io.ReadWriteCloser
	webOrigin string      // browser Origin header for WS guests; "" for TCP/unix/memu
	donated   atomic.Bool // set when the conn has been donated to a routing goroutine
}

type queryEnRoute struct {
	query  *astral.InFlightQuery
	cancel context.CancelCauseFunc
	owner  *astral.Identity // session that launched the query; nil for a token-less session
}

// NewGuest creates a binary-mode Guest over a net.Conn. Used by TCP/unix/memu listeners.
//
// why: the writes are locked, as they are on the WS path. A guest that registers a
// service is sent an IncomingQueryMsg per inbound query, each from that query's own
// routing goroutine (see ServiceHandler.RouteQuery), and a binary frame is two writes —
// unlocked, two deliveries at once interleave into a stream that never re-syncs.
func NewGuest(mod *Module, conn net.Conn) *Guest {
	return NewGuestFromChannel(mod, channel.New(conn, channel.WithLockedWrites()), conn, ModeBinary)
}

// NewGuestFromChannel creates a Guest over a pre-built channel. The closer is what
// gets closed when Serve returns; in the WS path it's the same object that backs the channel.
func NewGuestFromChannel(mod *Module, ch *channel.Channel, conn io.ReadWriteCloser, mode Mode) *Guest {
	return &Guest{
		mod:     mod,
		conn:    conn,
		Channel: ch,
		mode:    mode,
	}
}

// Serve handles the guest connection.
func (guest *Guest) Serve(ctx *astral.Context) (err error) {
	// write a welcome message
	err = guest.Send(&apphostapi.HostInfoMsg{
		Identity: ctx.Identity(),
		Alias:    astral.String8(guest.mod.Dir.DisplayName(ctx.Identity())),
	})
	if err != nil {
		return
	}

	// message read loop
	var msg astral.Object
	for {
		msg, err = guest.Receive()

		// check err
		switch {
		case err == nil:
		case errors.Is(err, io.EOF):
			return nil
		case strings.Contains(err.Error(), "use of closed network connection"):
			return nil
		case strings.Contains(err.Error(), "received close frame"):
			// Normal WS termination by the peer.
			return nil
		default:
			guest.mod.log.Logv(2, "error reading from client: %v", err)
			return err
		}

		// handle message
		switch msg := msg.(type) {
		case *apphostapi.AuthTokenMsg:
			err = guest.onAuthTokenMsg(ctx, msg)
		case *apphostapi.RouteQueryMsg:
			err = guest.onRouteQueryMsg(ctx, msg)
		case *apphostapi.RegisterServiceMsg:
			err = guest.onRegisterServiceMsg(ctx, msg)
		case *apphostapi.AttachQueryMsg:
			err = guest.onAttachQueryMsg(ctx, msg)
		case *apphostapi.RejectIncomingMsg:
			err = guest.onRejectIncomingMsg(ctx, msg)
		default:
			guest.mod.log.Logv(1, "protocol error: invalid message: %v", msg.ObjectType())
			return guest.Send(&apphostapi.ErrorMsg{Code: apphostapi.ErrCodeProtocolError})
		}

		if err != nil {
			return
		}

		if guest.donated.Load() {
			// per-query attach donated the conn to the routing goroutine;
			// stop reading on it from Serve.
			return nil
		}
	}
}

func (guest *Guest) onAuthTokenMsg(ctx *astral.Context, msg *apphostapi.AuthTokenMsg) (err error) {
	// fetch info about the token from the database
	guest.guestID, err = guest.mod.AuthenticateToken(string(msg.Token))
	if err != nil {
		guest.mod.log.Errorv(3, "token authentication failed")
		return guest.Send(&apphostapi.ErrorMsg{Code: apphostapi.ErrCodeAuthFailed})
	}
	guest.mod.log.Infov(3, "%v authenticated using token", guest.guestID)

	return guest.Send(&apphostapi.AuthSuccessMsg{
		GuestID: guest.guestID,
	})
}

func (guest *Guest) onRouteQueryMsg(ctx *astral.Context, msg *apphostapi.RouteQueryMsg) (err error) {
	var q = &astral.Query{
		Nonce:       msg.Nonce,
		Caller:      msg.Caller,
		Target:      msg.Target,
		QueryString: astral.String32(guest.prepareQueryString(string(msg.Query))),
	}

	// The gate admits the query by token presence, target and node state.
	if !guest.mod.gateAdmits(ctx, q, !guest.isAuthenticated()) {
		return guest.Send(&apphostapi.ErrorMsg{Code: apphostapi.ErrCodeDenied})
	}

	// why: core.Router names an empty caller the node. A session with a token
	// speaks as its own identity, so an empty caller is that identity.
	if q.Caller.IsZero() && guest.isAuthenticated() {
		q.Caller = guest.guestID
	}

	// check authorization if necessary
	switch {
	case q.Caller.IsZero():
	case q.Caller.IsEqual(guest.guestID):
	default:
		// why local: a guest session is a connection to this node's apphost.
		if !guest.mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, astral.OriginLocal), &shell.SudoAction{Check: auth.NewCheck(guest.guestID), AsID: q.Caller}) {
			return guest.Send(&apphostapi.ErrorMsg{Code: apphostapi.ErrCodeDenied})
		}
	}

	// set the zone
	ctx = ctx.WithZone(msg.Zone)

	// set the filters
	if len(msg.Filters) > 0 {
		var filters []string
		for _, name := range msg.Filters {
			filters = append(filters, string(name))
		}
		ctx = ctx.WithFilters(filters...)
	}

	// disable network for guests
	if !guest.isAuthenticated() {
		ctx = ctx.ExcludeZone(astral.ZoneNetwork)
	}

	// prepare query context
	qCtx, cancelQuery := ctx.WithCancelCause()
	defer cancelQuery(nil)

	// keep track of en route queries
	inFlight := astral.Launch(q)

	// Carry the browser Origin for queries arriving over the WebSocket endpoint
	// so an op can weigh it.
	if guest.webOrigin != "" {
		inFlight.Extra.Set(apphostmod.ExtraOriginWeb, guest.webOrigin)
	}

	// Flag queries from a token-less session - IPC or WebSocket alike - so ops
	// can tell an anonymous caller from the node itself once the core router
	// rewrites a nil caller to the node identity. Set only when true; absence
	// means the session was authenticated.
	if !guest.isAuthenticated() {
		inFlight.Extra.Set(apphostmod.ExtraAnonymous, true)
	}

	// why: the owner is the session's authenticated identity, not q.Caller - a
	// guest names its own caller, and the core router rewrites a missing one to
	// the node's identity. Only the token establishes ownership.
	enRoute := &queryEnRoute{query: inFlight, cancel: cancelQuery, owner: guest.guestID}

	// route the query
	// note: Set refuses to overwrite, so a nonce already en route keeps its first
	// owner. A colliding query is uncancellable rather than owning the entry,
	// and must not delete the first query's entry when it finishes.
	_, owned := guest.mod.enRoute.Set(q.Nonce, enRoute)
	conn, err := query.RouteInFlight(qCtx, guest.mod.node, inFlight)
	if owned {
		guest.mod.enRoute.Delete(q.Nonce)
	}

	// check error
	var rejected *astral.ErrRejected
	switch {
	case err == nil:
	case errors.As(err, &rejected):
		return guest.Send(&apphostapi.QueryRejectedMsg{Code: astral.Uint8(rejected.Code)})

	case errors.Is(err, &astral.ErrRouteNotFound{}):
		return guest.sendError(apphostapi.ErrCodeRouteNotFound)

	case errors.Is(err, context.Canceled):
		return guest.sendError(apphostapi.ErrCodeCanceled)

	case errors.Is(err, context.DeadlineExceeded):
		return guest.sendError(apphostapi.ErrCodeTimeout)

	case errors.Is(err, astral.ErrTargetNotAllowed):
		return guest.sendError(apphostapi.ErrCodeTargetNotAllowed)

	default:
		guest.mod.log.Logv(2, "unexpected error routing query %v: %v", q.Nonce, err)
		return guest.sendError(apphostapi.ErrCodeInternalError)
	}

	// write success response
	err = guest.Send(&apphostapi.QueryAcceptedMsg{})
	if err != nil {
		return err
	}

	// proxy the traffic
	_, _, err = streams.Join(guest.conn, conn)

	return
}

func (guest *Guest) sendError(code string) error {
	return guest.Send(&apphostapi.ErrorMsg{Code: astral.String8(code)})
}

func (guest *Guest) isAuthenticated() bool {
	return !guest.guestID.IsZero()
}

// onRegisterServiceMsg registers this connection as the notification channel for
// inbound queries targeting msg.Identity. Authorization mirrors RouteQueryMsg: caller
// must equal Identity or hold shell.SudoAction for it. Identity must hold RegisterHandlerAction
// and is never this node, as in apphost.register_handler.
func (guest *Guest) onRegisterServiceMsg(ctx *astral.Context, msg *apphostapi.RegisterServiceMsg) error {
	if !guest.isAuthenticated() {
		return guest.Send(&apphostapi.ErrorMsg{Code: apphostapi.ErrCodeDenied})
	}

	if msg.Identity.IsEqual(guest.mod.node.Identity()) {
		return guest.Send(&apphostapi.ErrorMsg{Code: apphostapi.ErrCodeDenied})
	}

	if !msg.Identity.IsEqual(guest.guestID) {
		if !guest.mod.Auth.Authorize(authmod.WithQueryOrigin(ctx, astral.OriginLocal), &shell.SudoAction{Check: auth.NewCheck(guest.guestID), AsID: msg.Identity}) {
			return guest.Send(&apphostapi.ErrorMsg{Code: apphostapi.ErrCodeDenied})
		}
	}

	// why: the action names the identity a handler answers for, so a sudo holder hosts only an identity that may host.
	if !guest.mod.Auth.Authorize(ctx, &apphostapi.RegisterHandlerAction{Check: auth.NewCheck(msg.Identity)}) {
		return guest.Send(&apphostapi.ErrorMsg{Code: apphostapi.ErrCodeDenied})
	}

	h := &ServiceHandler{
		Identity: msg.Identity,
		mod:      guest.mod,
		ch:       guest.Channel,
	}
	guest.mod.serviceHandlers.Add(h)
	guest.mod.log.Logv(3, "%v registered ws service handler for %v", guest.guestID, msg.Identity)

	// remove on disconnect
	go func() {
		<-ctx.Done()
		guest.mod.serviceHandlers.Remove(h)
	}()

	return guest.Send(&astral.Ack{})
}

// onAttachQueryMsg pairs this connection with a pending inbound query that was
// announced earlier via IncomingQueryMsg. On success the conn is "donated" to the
// routing goroutine inside ServiceHandler.RouteQuery, which then owns its lifecycle.
func (guest *Guest) onAttachQueryMsg(ctx *astral.Context, msg *apphostapi.AttachQueryMsg) error {
	pending, ok := guest.mod.pendingInboundQueries.Get(msg.QueryID)
	if !ok {
		return guest.sendError(apphostapi.ErrCodeRouteNotFound)
	}

	if err := guest.Send(&astral.Ack{}); err != nil {
		return err
	}

	// Donate the conn. The routing goroutine in ServiceHandler.RouteQuery is blocked on
	// pending.attach and will start using the conn as soon as it receives it.
	guest.donated.Store(true)
	select {
	case pending.attach <- guest.conn:
		return nil
	case <-ctx.Done():
		// donation didn't happen — clear the flag so the conn does get closed
		guest.donated.Store(false)
		return ctx.Err()
	}
}

// onRejectIncomingMsg signals to the matching pending inbound query that the registered
// handler refuses this query. The handler's RouteQuery returns ErrRejected with the
// provided code.
func (guest *Guest) onRejectIncomingMsg(ctx *astral.Context, msg *apphostapi.RejectIncomingMsg) error {
	pending, ok := guest.mod.pendingInboundQueries.Get(msg.QueryID)
	if !ok {
		// nothing to do — caller already moved on
		return nil
	}

	// why: a reject belongs to the registration connection that was told about
	// the query; from any other connection it is ignored like an unknown QueryID.
	if pending.notified != guest.Channel {
		return nil
	}

	select {
	case pending.reject <- uint8(msg.Code):
	default:
		// channel already has a value (caller raced); drop.
	}
	return nil
}

// prepareQueryString rewrites the query string for JSON-mode guests so the responder
// also speaks JSON. It sets out=json and in=json if not already present. For binary-mode
// guests it returns the string unchanged.
func (guest *Guest) prepareQueryString(s string) string {
	if guest.mode != ModeJSON {
		return s
	}

	path, params := query.Parse(s)
	if _, ok := params["out"]; !ok {
		params["out"] = "json"
	}
	if _, ok := params["in"]; !ok {
		params["in"] = "json"
	}

	encoded, err := query.Marshal(params)
	if err != nil || encoded == "" {
		return path
	}
	return path + "?" + encoded
}
