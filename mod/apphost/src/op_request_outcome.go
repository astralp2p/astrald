package apphost

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// ErrNoAppRequest answers an apphost.request_outcome whose ID names no app
// request in SwarmState.
var ErrNoAppRequest = errors.New("no such app request")

// ackTimeout is how long this node waits for an app's ack of an outcome.
const ackTimeout = 5 * time.Second

type opRequestOutcomeArgs struct {
	ID  *astral.ObjectID `query:"required"`
	In  string
	Out string
}

// OpRequestOutcome re-attaches the app that filed the app request ID to it:
// it sends each answer to the request that SwarmState holds, then the
// outcome, waiting for it while the app stays connected, as
// apphost.request_approval does from the answers on. It answers at any time,
// after the Timeout and after a delivery too. An ack of the outcome within
// ackTimeout records the delivery.
//
// why: no named action guards this op; it answers only the app the request
// names, whose outcome it is, and the caller of an app query is the app's own
// identity.
//
// Spec: .ai/system/protocols/apphost/ops/apphost.request_outcome.md
func (mod *Module) OpRequestOutcome(ctx *astral.Context, query *routing.IncomingQuery, args opRequestOutcomeArgs) error {
	ch := query.Accept(channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	if mod.User == nil || mod.User.Identity() == nil {
		return ch.Send(astral.Err(ErrNoUser))
	}
	req, err := mod.findAppRequest(ctx, args.ID)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if !req.App.IsEqual(query.Caller()) {
		return ch.Send(auth.ErrNotPermitted)
	}

	w := watchAck(ctx, ch)
	defer w.stop()
	mod.deliveries.attach(args.ID)
	defer mod.deliveries.detach(args.ID)
	return mod.streamOutcome(w, ch, args.ID, req.App, viaPoll)
}

// findAppRequest returns the app request with the entry ID id, or
// ErrNoAppRequest.
func (mod *Module) findAppRequest(ctx *astral.Context, id *astral.ObjectID) (*apphostapi.CustomRequest, error) {
	// why SwarmEach first: it returns once the set is loaded, which SwarmGet
	// does not wait for, so an app that re-attaches right after a restart
	// finds its request.
	if err := mod.User.SwarmEach(ctx, func(*astral.ObjectID, astral.Object) bool { return false }); err != nil {
		return nil, err
	}
	obj, _ := mod.User.SwarmGet(id)
	req, ok := obj.(*apphostapi.SignedCustomRequest)
	if !ok || req.IsNil() {
		return nil, ErrNoAppRequest
	}
	return req.CustomRequest, nil
}

// streamOutcome sends on ch each answer to the app request id and its
// outcome, waiting for it while w's caller stays connected. When app acks the
// outcome within ackTimeout, it records the delivery via via.
//
// why a delivery only on an ack: the outcome may be lost on its way, and an
// app that did not ack hears it again (child 5 design).
func (mod *Module) streamOutcome(w *ackWatch, ch *channel.Channel, id *astral.ObjectID, app *astral.Identity, via string) error {
	res, err := mod.User.SwarmAwait(w.ctx, id, func(answer astral.Object) { _ = ch.Send(answer) })
	outcome, end, err := outcomeOf(res, err)
	if err != nil {
		if w.ctx.Err() != nil {
			// the caller left; nothing reaches it
			return nil
		}
		return ch.Send(astral.Err(err))
	}

	w.arm()
	if err = ch.Send(end); err != nil {
		return err
	}
	if !w.acked(ackTimeout) {
		return nil
	}
	if err = mod.db.RecordDelivery(id, app, outcome, via); err != nil {
		mod.log.Error("record the delivery of app request %v: %v", id, err)
	}
	return nil
}

// outcomeOf returns the outcome of an app request whose wait answered res and
// err, and the object that tells it to the app: the result, or
// apphost.ErrRequestExpired.
func outcomeOf(res astral.Object, err error) (apphostapi.RequestOutcome, astral.Object, error) {
	switch {
	case errors.Is(err, usermod.ErrRequestExpired):
		return apphostapi.OutcomeExpired, apphostapi.ErrRequestExpired, nil
	case err != nil:
		return "", nil, err
	}
	r, ok := res.(*apphostapi.SignedCustomRequestResult)
	if !ok || r.IsNil() {
		return "", nil, fmt.Errorf("unexpected result %v", res)
	}
	outcome, err := resultOutcome(r.CustomRequestResult)
	return outcome, r, err
}

// resultOutcome returns the outcome the result r tells.
func resultOutcome(r *apphostapi.CustomRequestResult) (apphostapi.RequestOutcome, error) {
	switch r.Verdict {
	case apphostapi.CustomApproved:
		return apphostapi.OutcomeApproved, nil
	case apphostapi.CustomDeclined:
		return apphostapi.OutcomeDeclined, nil
	}
	return "", fmt.Errorf("invalid verdict %q", r.Verdict)
}

// ackWatch reads what a caller sends once its input is over. Its ctx ends
// when the caller disconnects, and it counts an ack once armed.
type ackWatch struct {
	ctx   *astral.Context
	acks  chan struct{}
	armed atomic.Bool
	stop  func()
}

// watchAck starts reading ch until it fails. The op's close of ch closes its
// read half too, which ends the read.
//
// why not routing.UntilDisconnect: it discards what the caller sends, and the
// ack is part of it.
func watchAck(ctx *astral.Context, ch *channel.Channel) *ackWatch {
	ctx, cancel := ctx.WithCancel()
	w := &ackWatch{ctx: ctx, acks: make(chan struct{}, 1)}
	go func() {
		defer cancel()
		for {
			obj, err := ch.Receive()
			if err != nil {
				return
			}
			if _, ok := obj.(*astral.Ack); ok && w.armed.Load() {
				select {
				case w.acks <- struct{}{}:
				default:
				}
			}
		}
	}()
	w.stop = cancel
	return w
}

// arm makes w count the acks it reads from now on.
//
// why: only an ack sent after the outcome acks it.
func (w *ackWatch) arm() { w.armed.Store(true) }

// acked reports whether the caller acks within timeout.
func (w *ackWatch) acked(timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-w.acks:
		return true
	case <-timer.C:
		return false
	case <-w.ctx.Done():
		// why: the read queues an ack before it ends ctx, so the ack of a
		// caller that closed right after it is queued.
		select {
		case <-w.acks:
			return true
		default:
			return false
		}
	}
}
