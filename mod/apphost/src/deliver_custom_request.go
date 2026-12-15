package apphost

import (
	"sync"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astrald/core"
)

// deliveryGrace is how long after an app request's Timeout this node still
// calls the app back with its outcome.
const deliveryGrace = 24 * time.Hour

// deliveryBackoff returns how long the delivery of an outcome waits after
// failed failed calls: 5 s, 15 s and 60 s after the first three, then 5 min.
func deliveryBackoff(failed int) time.Duration {
	switch failed {
	case 1:
		return 5 * time.Second
	case 2:
		return 15 * time.Second
	case 3:
		return 60 * time.Second
	}
	return 5 * time.Minute
}

// deliveries calls each app back with the outcome of the app requests this
// node filed for it (apphost.request_answered) until the app acks, while no
// stream of the app holds the request. One courier runs per undelivered
// request: it waits for the outcome in SwarmState, then calls the app with
// backoff until the grace ends.
//
// why a courier waits on SwarmAwait: the outcome is a result entry, which
// the custom_request reactor returns and the user module adds after it, or
// the Timeout, and SwarmAwait ends at either.
// why one courier per request: each owns the calls for its request, so no
// two calls deliver one outcome at once, and a slow app delays only its own
// requests.
type deliveries struct {
	mod *Module
	// note: nil now, after and call are the real clock and callApp; tests set
	// them.
	now   func() time.Time
	after func(time.Duration) <-chan time.Time
	call  func(ctx *astral.Context, app *astral.Identity, msg *apphostapi.RequestAnsweredMsg) bool

	mu       sync.Mutex
	ctx      *astral.Context // nil until run
	couriers map[astral.ObjectID]*courier
	streams  map[astral.ObjectID]int // request -> streams attached to it
}

// courier delivers the outcome of one app request to app.
type courier struct {
	app  *astral.Identity
	wake chan struct{}
}

func newDeliveries(mod *Module) *deliveries {
	return &deliveries{
		mod:      mod,
		couriers: map[astral.ObjectID]*courier{},
		streams:  map[astral.ObjectID]int{},
	}
}

// run starts the couriers of every app request this node filed whose
// outcome it has not delivered and whose grace has not ended, and lets start
// add more. The couriers end with ctx.
//
// why at run: deliveries are kept in the database and the requests in
// SwarmState, so a restart resumes every delivery it owes, an open request's
// included.
func (d *deliveries) run(ctx *astral.Context) {
	d.mu.Lock()
	d.ctx = ctx
	d.mu.Unlock()

	type filed struct {
		id  *astral.ObjectID
		req *apphostapi.CustomRequest
	}
	var owed []filed
	self, now := d.mod.node.Identity(), d.clock()
	err := d.mod.User.SwarmEach(ctx, func(id *astral.ObjectID, obj astral.Object) bool {
		r, ok := obj.(*apphostapi.SignedCustomRequest)
		if ok && !r.IsNil() && r.FiledBy.IsEqual(self) && now.Before(r.Timeout.Time().Add(deliveryGrace)) {
			owed = append(owed, filed{id, r.CustomRequest})
		}
		return true
	})
	if err != nil {
		if ctx.Err() == nil {
			d.mod.log.Error("list the app requests to deliver: %v", err)
		}
		return
	}
	for _, f := range owed {
		if delivered, err := d.mod.db.RequestDelivered(f.id); err == nil && delivered {
			continue
		}
		d.start(f.id, f.req)
	}
}

// start runs the courier of the app request id, stored as req, unless one
// runs or run has not started.
func (d *deliveries) start(id *astral.ObjectID, req *apphostapi.CustomRequest) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ctx == nil || d.couriers[*id] != nil {
		return
	}
	c := &courier{app: req.App, wake: make(chan struct{}, 1)}
	d.couriers[*id] = c
	go d.deliver(d.ctx, id, req, c)
}

// attach marks the app request id as held by a stream of its app, so its
// courier calls the app no more.
func (d *deliveries) attach(id *astral.ObjectID) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.streams[*id]++
}

// detach ends one stream's hold on the app request id and wakes its courier,
// which calls the app unless the stream delivered the outcome.
func (d *deliveries) detach(id *astral.ObjectID) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.streams[*id]--; d.streams[*id] <= 0 {
		delete(d.streams, *id)
	}
	if c := d.couriers[*id]; c != nil {
		c.poke()
	}
}

// poke wakes the couriers of app, so they call it at once.
//
// why: a handler registration or a bound session of the app means the app
// may answer now, which a backoff would delay by up to 5 minutes.
func (d *deliveries) poke(app *astral.Identity) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.couriers {
		if c.app.IsEqual(app) {
			c.poke()
		}
	}
}

// poke wakes c unless a wake is pending.
func (c *courier) poke() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// attached reports whether a stream holds the app request id.
func (d *deliveries) attached(id *astral.ObjectID) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.streams[*id] > 0
}

// finish removes the courier of the app request id.
func (d *deliveries) finish(id *astral.ObjectID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.couriers, *id)
}

// deliver waits for the outcome of the app request id, stored as req, and
// calls its app with it until the app acks, a stream delivers it, or the
// grace ends. An ack records the delivery via callback.
func (d *deliveries) deliver(ctx *astral.Context, id *astral.ObjectID, req *apphostapi.CustomRequest, c *courier) {
	defer d.finish(id)

	res, err := d.mod.User.SwarmAwait(ctx, id, nil)
	outcome, _, err := outcomeOf(res, err)
	if err != nil {
		if ctx.Err() == nil {
			d.mod.log.Error("wait for the outcome of app request %v: %v", id, err)
		}
		return
	}
	msg := &apphostapi.RequestAnsweredMsg{RequestID: id, Outcome: outcome}
	if r, ok := res.(*apphostapi.SignedCustomRequestResult); ok {
		msg.Result = r
		msg.Answer, _ = d.mod.User.SwarmGet(r.AnswerID)
	}

	until := req.Timeout.Time().Add(deliveryGrace)
	for failed := 0; ; {
		// note: a failed read counts as not delivered; the app dedups.
		if delivered, err := d.mod.db.RequestDelivered(id); err == nil && delivered {
			return
		}
		now := d.clock()
		if !now.Before(until) {
			d.mod.log.Logv(1, "gave up delivering the outcome of app request %v to %v", id, req.App)
			return
		}
		wait := until.Sub(now)
		// why not while a stream holds it: the stream sends the outcome, and
		// its detach wakes c.
		if !d.attached(id) {
			if d.callApp(ctx, req.App, msg) {
				if err := d.mod.db.RecordDelivery(id, req.App, outcome, viaCallback); err != nil {
					d.mod.log.Error("record the delivery of app request %v: %v", id, err)
				}
				return
			}
			failed++
			wait = min(wait, deliveryBackoff(failed))
		}
		select {
		case <-c.wake:
		case <-d.wait(wait):
		case <-ctx.Done():
			return
		}
	}
}

// clock returns the current time.
func (d *deliveries) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

// wait returns a channel that receives once dur has passed.
func (d *deliveries) wait(dur time.Duration) <-chan time.Time {
	if d.after != nil {
		return d.after(dur)
	}
	return time.After(dur)
}

// callApp calls the app with msg.
func (d *deliveries) callApp(ctx *astral.Context, app *astral.Identity, msg *apphostapi.RequestAnsweredMsg) bool {
	if d.call != nil {
		return d.call(ctx, app, msg)
	}
	return d.mod.callApp(ctx, app, msg)
}

// callApp sends msg to astral://<app>:apphost.request_answered as this node
// and reports whether the app acked it within ackTimeout.
func (mod *Module) callApp(ctx *astral.Context, app *astral.Identity, msg *apphostapi.RequestAnsweredMsg) bool {
	ctx, cancel := ctx.WithTimeout(ackTimeout)
	defer cancel()

	ch, err := core.NewNodeClient(mod.node).WithTarget(app).QueryChannel(ctx, apphostapi.MethodRequestAnswered, nil)
	if err != nil {
		mod.log.Logv(2, "call %v back with app request %v: %v", app, msg.RequestID, err)
		return false
	}
	defer ch.Close()
	if err = ch.Send(msg); err != nil {
		return false
	}
	var ack *astral.Ack
	_ = ch.Switch(channel.Expect(&ack), channel.PassErrors, channel.WithContext(ctx))
	return ack != nil
}
