package nodes

import (
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	authmod "github.com/astralp2p/astrald/mod/auth"
	"github.com/astralp2p/astrald/mod/nodes/frames"
)

// contractAuth permits the relay once the test indexes its contract, and
// signals each Authorize call on checks.
type contractAuth struct {
	authmod.Module
	indexed atomic.Bool
	calls   atomic.Int32
	checks  chan struct{}
	// holds counts HoldsContract calls.
	holds atomic.Uint64
	// held is a hosted_app contract the index holds and Authorize never
	// accepts, as a withdrawn or an expired one; nil holds none.
	held *heldContract
	// holdErr fails every HoldsContract call when set.
	holdErr error
	// indexOnHold runs in each HoldsContract call before its answer, as a
	// swarm-state sync that indexes a contract during the read; nil runs nothing.
	indexOnHold func()
	// only is the one caller whose relay the indexed contract permits; nil
	// permits every caller.
	only *astral.Identity
}

// heldContract is a hosted_app contract from issuer, the host, to subject,
// the app.
type heldContract struct {
	issuer, subject *astral.Identity
}

func newContractAuth() *contractAuth {
	return &contractAuth{checks: make(chan struct{}, 16)}
}

// HoldsContract counts the call, runs indexOnHold, and reports whether held is
// a hosted_app contract from issuer to subject.
func (a *contractAuth) HoldsContract(issuer, subject *astral.Identity, action astral.Object) (bool, error) {
	a.holds.Add(1)
	if a.holdErr != nil {
		return false, a.holdErr
	}
	if a.indexOnHold != nil {
		a.indexOnHold()
	}
	h := a.held
	isHosting := action.ObjectType() == apphost.HostedAppAction{}.ObjectType()
	return isHosting && h != nil && h.issuer.IsEqual(issuer) && h.subject.IsEqual(subject), nil
}

func (a *contractAuth) Authorize(_ *astral.Context, action authapi.ActionObject) bool {
	a.calls.Add(1)
	ok := a.indexed.Load()
	if a.only != nil {
		hosting, isHosting := action.(*apphost.HostedAppAction)
		ok = ok && isHosting && hosting.Actor().IsEqual(a.only)
	}
	select {
	case a.checks <- struct{}{}:
	default:
	}
	return ok
}

// awaitCheck waits for the next Authorize call.
func (a *contractAuth) awaitCheck(t *testing.T) {
	t.Helper()
	select {
	case <-a.checks:
	case <-time.After(effectTimeout):
		t.Fatal("the relay was never checked against the contracts")
	}
}

// relayAnswer is the Response code to one relayed query and the time it took.
type relayAnswer struct {
	code    astral.Uint8
	elapsed time.Duration
}

// graceMux returns a mux of mod for the relaying node remoteID with no read
// loop, the relaying end, and the router that receives the admitted queries.
func graceMux(t *testing.T, mod *Module, remoteID *astral.Identity) (*Mux, *channel.Channel, *answeringRouter) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })

	m := &Mux{
		mod:            mod,
		ch:             channel.New(a, channel.WithLockedWrites()),
		localIdentity:  mod.node.Identity(),
		remoteIdentity: remoteID,
		routerSet:      make(chan struct{}),
	}
	router := &answeringRouter{reply: "answer", routed: make(chan *astral.InFlightQuery, 1)}
	m.SetRouter(router)
	return m, channel.New(b, channel.WithLockedWrites()), router
}

// graceRelay runs a mux of mod for the relaying node remoteID, with its read
// loop, and returns the relaying end and the router that receives the
// admitted queries.
func graceRelay(t *testing.T, mod *Module, remoteID *astral.Identity) (*channel.Channel, *answeringRouter) {
	t.Helper()
	m, peer, router := graceMux(t, mod, remoteID)
	go func() {
		for {
			obj, err := m.ch.Receive()
			if err != nil || m.Handle(obj) != nil {
				return
			}
		}
	}()
	return peer, router
}

// relayFrame is a RelayQuery frame for caller to target with a fresh nonce.
func relayFrame(caller, target *astral.Identity) *frames.RelayQuery {
	return &frames.RelayQuery{
		CallerID: caller,
		TargetID: target,
		Query:    frames.Query{Nonce: astral.NewNonce(), Query: "ping"},
	}
}

// sendRelay sends one RelayQuery frame for caller over peer and returns the
// channel that receives its Response.
func sendRelay(t *testing.T, peer *channel.Channel, caller, target *astral.Identity) <-chan relayAnswer {
	t.Helper()
	return sendRelayFrame(t, peer, relayFrame(caller, target))
}

// sendRelayFrame sends f over peer and returns the channel that receives its
// Response.
func sendRelayFrame(t *testing.T, peer *channel.Channel, f *frames.RelayQuery) <-chan relayAnswer {
	t.Helper()
	answers := answersTo(peer, f.Query.Nonce)
	if err := peer.Send(f); err != nil {
		t.Fatalf("send relay query: %v", err)
	}
	return answers
}

// answersTo returns the channel that receives every Response to nonce that
// arrives over peer, with the time since the call.
func answersTo(peer *channel.Channel, nonce astral.Nonce) <-chan relayAnswer {
	start := time.Now()
	got := make(chan relayAnswer, 2)
	go func() {
		for {
			obj, err := peer.Receive()
			if err != nil {
				return
			}
			if r, ok := obj.(*frames.Response); ok && r.Nonce == nonce {
				got <- relayAnswer{code: astral.Uint8(r.ErrCode), elapsed: time.Since(start)}
			}
		}
	}()
	return got
}

// graceModule is a claimed node self whose swarm holds relayer, with auth and
// a relay-contract grace of grace.
func graceModule(self, relayer *astral.Identity, auth authmod.Module, grace time.Duration) *Module {
	return &Module{
		Deps:               Deps{Auth: auth, User: claimedBy(astral.GenerateIdentity(), self, relayer)},
		node:               &identityNode{id: self},
		log:                log.New(self),
		relayContractGrace: grace,
	}
}

// awaitAdmitted fails unless answer is code 0 within effectTimeout and router
// receives the query as caller.
func awaitAdmitted(t *testing.T, answer <-chan relayAnswer, router *answeringRouter, caller *astral.Identity) {
	t.Helper()
	select {
	case a := <-answer:
		if a.code != 0 {
			t.Fatalf("response code %v; want 0, the query routed", a.code)
		}
	case <-time.After(effectTimeout):
		t.Fatal("no response to the relay query; want it admitted")
	}
	select {
	case q := <-router.routed:
		if !q.Caller.IsEqual(caller) {
			t.Fatalf("routed as %v; want the caller %v", q.Caller, caller)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the admitted relay query was never routed")
	}
}

// TestRelayAdmittedAtOnceNeverReadsTheGrace: a relay that the caller's indexed
// contract permits at arrival is routed with no HoldsContract read, since
// relayGrace runs only after a refusal.
func TestRelayAdmittedAtOnceNeverReadsTheGrace(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	auth.held = &heldContract{issuer: relayer, subject: app}
	auth.indexed.Store(true)
	mod := graceModule(self, relayer, auth, time.Minute)
	peer, router := graceRelay(t, mod, relayer)

	awaitAdmitted(t, sendRelay(t, peer, app, self), router, app)
	if n := auth.holds.Load(); n != 0 {
		t.Fatalf("HoldsContract called %d times for a relay admitted at once; want 0", n)
	}
}

// TestRelayAdmittedWhenTheContractArrivesBeforeTheGraceRead: the caller's
// hosted_app contract is indexed after the check at arrival and before the grace
// reads the index, so the grace finds it held and reports no wait; one more
// check admits the relay (D209, e2e app-contract-late-sibling).
func TestRelayAdmittedWhenTheContractArrivesBeforeTheGraceRead(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	mod := graceModule(self, relayer, auth, time.Minute)
	auth.indexOnHold = func() {
		auth.held = &heldContract{issuer: relayer, subject: app}
		auth.indexed.Store(true)
		mod.onContractIndexed(&authapi.SignedContract{})
	}
	peer, router := graceRelay(t, mod, relayer)

	awaitAdmitted(t, sendRelay(t, peer, app, self), router, app)
	if n := auth.calls.Load(); n != 2 {
		t.Fatalf("Authorize called %d times; want 2, the check at arrival and the one after the grace read", n)
	}
	if n := auth.holds.Load(); n != 1 {
		t.Fatalf("HoldsContract called %d times; want 1", n)
	}
}

// TestRelayAdmittedWhenTheContractArrivesDuringTheGrace: a member relays for
// an app whose hosted_app contract this node has not indexed yet; the contract is
// indexed during the grace, and the query is routed as the app before the
// grace ends (D205, e2e app-contract-late-sibling).
func TestRelayAdmittedWhenTheContractArrivesDuringTheGrace(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	mod := graceModule(self, relayer, auth, time.Minute)
	peer, router := graceRelay(t, mod, relayer)

	answer := sendRelay(t, peer, app, self)
	auth.awaitCheck(t)
	auth.indexed.Store(true)
	mod.onContractIndexed(&authapi.SignedContract{})

	awaitAdmitted(t, answer, router, app)
}

// TestRelayRefusedWhenTheGraceEndsWithoutAContract: a member's relay for a
// caller no contract permits is checked again after each index and refused
// with CodeRejected once the grace ends.
func TestRelayRefusedWhenTheGraceEndsWithoutAContract(t *testing.T) {
	const grace = time.Second
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	mod := graceModule(self, relayer, auth, grace)
	peer, _ := graceRelay(t, mod, relayer)

	answer := sendRelay(t, peer, app, self)
	auth.awaitCheck(t)
	// note: an index of some other contract wakes the wait and changes no verdict.
	mod.onContractIndexed(&authapi.SignedContract{})
	auth.awaitCheck(t)

	select {
	case a := <-answer:
		if a.code != astral.Uint8(frames.CodeRejected) {
			t.Fatalf("response code %v; want CodeRejected %v", a.code, frames.CodeRejected)
		}
		if a.elapsed < grace {
			t.Fatalf("refused after %v; want the grace of %v waited out", a.elapsed, grace)
		}
	case <-time.After(effectTimeout):
		t.Fatal("no response to the relay query after the grace")
	}
	if n := auth.calls.Load(); n != 2 {
		t.Fatalf("Authorize called %d times; want 2, once at arrival and once after the index", n)
	}
}

// TestRelayFromANonMemberIsRefusedWithoutTheGrace: a relayer that is not a
// swarm member is refused at once, with no contract check and no wait.
func TestRelayFromANonMemberIsRefusedWithoutTheGrace(t *testing.T) {
	self, stranger, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	mod := graceModule(self, astral.GenerateIdentity(), auth, time.Minute)
	peer, _ := graceRelay(t, mod, stranger)

	awaitRefusal(t, sendRelay(t, peer, app, self))
	if n := auth.calls.Load(); n != 0 {
		t.Fatalf("Authorize called %d times for a non-member relayer; want 0", n)
	}
}

// awaitRefusal fails unless answer is CodeRejected within effectTimeout, a
// fraction of the 1 min grace.
func awaitRefusal(t *testing.T, answer <-chan relayAnswer) {
	t.Helper()
	select {
	case a := <-answer:
		if a.code != astral.Uint8(frames.CodeRejected) {
			t.Fatalf("response code %v; want CodeRejected %v", a.code, frames.CodeRejected)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the relay waited; want an immediate refusal")
	}
}

// awaitImmediateRefusal fails unless answer is CodeRejected within
// effectTimeout after two Authorize calls: the check at arrival and the one
// after the grace reported no wait.
func awaitImmediateRefusal(t *testing.T, answer <-chan relayAnswer, auth *contractAuth) {
	t.Helper()
	awaitRefusal(t, answer)
	if n := auth.calls.Load(); n != 2 {
		t.Fatalf("Authorize called %d times; want 2, the check at arrival and the one after the grace read", n)
	}
}

// TestRelayOnAnUnclaimedNodeIsRefusedWithoutTheGrace: an unclaimed node
// admits every relayer but follows no SwarmState, so no hosted_app contract can
// arrive; a relay no contract permits is refused with no wait, under a 1 min
// grace.
func TestRelayOnAnUnclaimedNodeIsRefusedWithoutTheGrace(t *testing.T) {
	self, stranger, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	for name, user := range map[string]swarmView{
		"unclaimed node": claimedBy(nil),
		"no user module": nil,
	} {
		t.Run(name, func(t *testing.T) {
			auth := newContractAuth()
			mod := graceModule(self, stranger, auth, time.Minute)
			mod.User = user
			peer, _ := graceRelay(t, mod, stranger)

			awaitImmediateRefusal(t, sendRelay(t, peer, app, self), auth)
		})
	}
}

// TestRelayForTheUserThisNodeOrAMemberIsRefusedWithoutTheGrace: the auth
// index never indexes a hosted_app contract to the user, this node or a
// member (mod/user/src/relay_admission.go admitToIndex), so a member's
// relay for one of them is refused with no wait, under a 1 min grace.
func TestRelayForTheUserThisNodeOrAMemberIsRefusedWithoutTheGrace(t *testing.T) {
	self, relayer := astral.GenerateIdentity(), astral.GenerateIdentity()
	user, member := astral.GenerateIdentity(), astral.GenerateIdentity()
	for name, caller := range map[string]*astral.Identity{
		"the user":  user,
		"this node": self,
		"a member":  member,
	} {
		t.Run(name, func(t *testing.T) {
			auth := newContractAuth()
			mod := graceModule(self, relayer, auth, time.Minute)
			// note: self is left out of the members, so "this node" exercises its own check.
			mod.User = claimedBy(user, relayer, member)
			peer, _ := graceRelay(t, mod, relayer)

			awaitImmediateRefusal(t, sendRelay(t, peer, caller, self), auth)
		})
	}
}

// TestRelayGraceIsZeroForAFormerMember: a node whose Membership expired, or
// that the user expelled, still anchors in SwarmState, and the auth index
// refuses a hosted_app contract issued to it as to a member
// (mod/user/src/relay_admission.go admitToIndex), so a member's relay for it
// is refused with no wait, under a 1 min grace (c8_member).
// note: mod/user TestHeldMembershipOutlivesExpiryAndExpulsion pins that an
// expired and an expelled member both answer HeldMembership.
func TestRelayGraceIsZeroForAFormerMember(t *testing.T) {
	self, relayer, former := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	mod := graceModule(self, relayer, auth, time.Minute)
	mod.User = claimedBy(astral.GenerateIdentity(), self, relayer).withFormer(former)
	peer, _ := graceRelay(t, mod, relayer)

	awaitImmediateRefusal(t, sendRelay(t, peer, former, self), auth)
	if n := auth.holds.Load(); n != 0 {
		t.Fatalf("HoldsContract called %d times for a former member; want 0", n)
	}
}

// TestRelayForACallerWhoseContractArrivedIsRefusedWithoutTheGrace: this node
// already holds the relayer's hosted_app contract to the caller, as a withdrawn
// or an expired one, so no swarm-state sync is pending; a relay that contract no
// longer permits is refused with no wait, under a 1 min grace (D209, e2e
// route-outcomes relay_refused).
// note: mod/auth/src TestHoldsContractInAnyState pins that the index holds a
// withdrawn and an expired contract alike.
func TestRelayForACallerWhoseContractArrivedIsRefusedWithoutTheGrace(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	auth.held = &heldContract{issuer: relayer, subject: app}
	mod := graceModule(self, relayer, auth, time.Minute)
	peer, _ := graceRelay(t, mod, relayer)

	awaitImmediateRefusal(t, sendRelay(t, peer, app, self), auth)
}

// TestRelayForACallerWithAContractToAnotherRelayerWaits: the only hosted_app
// contract of the caller this node holds names another host, so this relayer's
// contract to it may still be in flight; the relay waits and is
// admitted when that contract is indexed during the grace (D209).
func TestRelayForACallerWithAContractToAnotherRelayerWaits(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	auth.held = &heldContract{issuer: astral.GenerateIdentity(), subject: app}
	mod := graceModule(self, relayer, auth, time.Minute)
	peer, router := graceRelay(t, mod, relayer)

	answer := sendRelay(t, peer, app, self)
	auth.awaitCheck(t)
	auth.indexed.Store(true)
	mod.onContractIndexed(&authapi.SignedContract{})

	awaitAdmitted(t, answer, router, app)
}

// TestRelayRefusedWithoutTheGraceWhenTheContractLookupFails: a fault of the
// index read for the caller's hosted_app contract refuses the relay with no wait,
// as before the grace existed, under a 1 min grace (D209).
func TestRelayRefusedWithoutTheGraceWhenTheContractLookupFails(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	auth.holdErr = errors.New("index read failed")
	mod := graceModule(self, relayer, auth, time.Minute)
	peer, _ := graceRelay(t, mod, relayer)

	awaitImmediateRefusal(t, sendRelay(t, peer, app, self), auth)
}

// TestRelayWaitEndsAtTheCallersReset: the caller's node resets a relayed
// query that waits for its caller's hosted_app contract, as at the caller's
// deadline; the wait ends at once and the relay is refused, under a 1 min
// grace.
func TestRelayWaitEndsAtTheCallersReset(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	mod := graceModule(self, relayer, auth, time.Minute)
	peer, router := graceRelay(t, mod, relayer)

	f := relayFrame(app, self)
	answer := sendRelayFrame(t, peer, f)
	auth.awaitCheck(t)
	if err := peer.Send(&frames.Reset{Nonce: f.Query.Nonce}); err != nil {
		t.Fatalf("send reset: %v", err)
	}

	awaitRefusal(t, answer)
	if n := auth.calls.Load(); n != 1 {
		t.Fatalf("Authorize called %d times; want 1, the check at arrival", n)
	}
	select {
	case q := <-router.routed:
		t.Fatalf("a reset relay was routed as %v", q.Caller)
	default:
	}
}

// handleFrames hands each of fs to m.Handle in order, as its read loop does.
func handleFrames(t *testing.T, m *Mux, fs ...frames.Frame) {
	t.Helper()
	for _, f := range fs {
		if err := m.Handle(f); err != nil {
			t.Fatalf("handle %T: %v", f, err)
		}
	}
}

// TestRelayResetRightAfterTheQueryEndsTheWait: the read loop hands a
// RelayQuery and its Reset to Handle back to back, before the query's own
// goroutine runs. Handle starts the Reset watch on the read loop, so the
// Reset finds the wait and the relay is refused long before the 1 min grace
// ends.
func TestRelayResetRightAfterTheQueryEndsTheWait(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := graceModule(self, relayer, newContractAuth(), time.Minute)
	m, peer, _ := graceMux(t, mod, relayer)

	f := relayFrame(app, self)
	answer := answersTo(peer, f.Query.Nonce)
	handleFrames(t, m, f, &frames.Reset{Nonce: f.Query.Nonce})

	awaitRefusal(t, answer)
}

// TestRelayResetOfADuplicateNonceEndsTheFirstWait: two relayed queries share
// one nonce. The second gets no Reset watch of its own (watchRelayReset), so
// the caller's Reset ends the wait of the first, whose end removes the watch
// of the nonce, and the second waits on until its caller's contract arrives.
func TestRelayResetOfADuplicateNonceEndsTheFirstWait(t *testing.T) {
	self, relayer := astral.GenerateIdentity(), astral.GenerateIdentity()
	first, second := astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	// note: only the second caller's contract arrives, so its admission shows which wait the Reset left.
	auth.only = second
	mod := graceModule(self, relayer, auth, time.Minute)
	m, peer, router := graceMux(t, mod, relayer)

	nonce := astral.NewNonce()
	answers := answersTo(peer, nonce)
	for _, caller := range []*astral.Identity{first, second} {
		f := relayFrame(caller, self)
		f.Query.Nonce = nonce
		handleFrames(t, m, f)
		auth.awaitCheck(t)
	}
	handleFrames(t, m, &frames.Reset{Nonce: nonce})

	awaitRefusal(t, answers)
	if n := m.relayResets.Len(); n != 0 {
		t.Fatalf("%d Reset watches after the first wait ended; want 0", n)
	}

	auth.indexed.Store(true)
	mod.onContractIndexed(&authapi.SignedContract{})
	awaitAdmitted(t, answers, router, second)
	if n := m.relayResets.Len(); n != 0 {
		t.Fatalf("%d Reset watches after both waits ended; want 0", n)
	}
}

// relayerConn is the end of a pipe link from the relaying node remote at the
// node local.
type relayerConn struct {
	keepaliveConn
	local, remote *astral.Identity
}

func (c relayerConn) LocalIdentity() *astral.Identity  { return c.local }
func (c relayerConn) RemoteIdentity() *astral.Identity { return c.remote }

// TestRelayWaitEndsWhenTheLinkCloses: a member's relay that waits for its
// caller's hosted_app contract stops waiting when its link closes, under a 1 min
// grace.
func TestRelayWaitEndsWhenTheLinkCloses(t *testing.T) {
	self, relayer, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	auth := newContractAuth()
	mod := graceModule(self, relayer, auth, time.Minute)
	local, remote := net.Pipe()
	t.Cleanup(func() { local.Close(); remote.Close() })
	conn := relayerConn{keepaliveConn{pipeIdentityConn{local}, quietKeepalive}, self, relayer}
	link := newLink(mod, conn, astral.NewNonce(), false)
	t.Cleanup(func() { link.Close() })
	mux := link.GetMux()

	sendRelay(t, channel.New(remote, channel.WithLockedWrites()), app, self)
	auth.awaitCheck(t)
	if n := mux.relayResets.Len(); n != 1 {
		t.Fatalf("%d relayed queries wait; want 1", n)
	}

	remote.Close()
	waitDone(t, link, effectTimeout, "link after its peer closed")
	// note: the watch of a relayed query ends when its wait ends (handleRelayQuery).
	eventually(t, "the end of the relay wait after the link closed", func() bool {
		return mux.relayResets.Len() == 0
	})
	if n := auth.calls.Load(); n != 1 {
		t.Fatalf("Authorize called %d times; want 1, the check at arrival", n)
	}
}

// TestAuthorizeWithinEndsAtTheLinkCloseOrTheReset: a wait ends at once with
// the matching error when its link closes or its caller resets the query,
// under a 1 min grace.
func TestAuthorizeWithinEndsAtTheLinkCloseOrTheReset(t *testing.T) {
	for name, want := range map[string]error{
		"link closed": errRelayLinkClosed,
		"reset":       errRelayReset,
	} {
		t.Run(name, func(t *testing.T) {
			mod := &Module{}
			linkDone, reset := make(chan struct{}), make(chan struct{})
			stop := reset
			if want == errRelayLinkClosed {
				stop = linkDone
			}
			got := make(chan error, 1)
			go func() {
				_, err := mod.authorizeWithin(fixedGrace(time.Minute), linkDone, reset, func() bool {
					close(stop)
					return false
				})
				got <- err
			}()

			select {
			case err := <-got:
				if !errors.Is(err, want) {
					t.Fatalf("authorizeWithin ended with %v; want %v", err, want)
				}
			case <-time.After(effectTimeout):
				t.Fatal("the wait outlived its stop")
			}
		})
	}
}

// TestAuthorizeWithinSeesAnIndexDuringTheCheck: a contract indexed while a
// check runs, after the check read the index, wakes the wait for one more
// check, so the wait never sleeps past it.
func TestAuthorizeWithinSeesAnIndexDuringTheCheck(t *testing.T) {
	mod := &Module{}
	var calls int
	done := make(chan error, 1)
	go func() {
		_, err := mod.authorizeWithin(fixedGrace(time.Minute), nil, nil, func() bool {
			calls++
			if calls == 1 {
				mod.onContractIndexed(&authapi.SignedContract{})
				return false
			}
			return true
		})
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("authorizeWithin refused: %v; want the check after the index to pass", err)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the wait missed an index that landed during the check")
	}
}

// TestAuthorizeWithinReportsTheWait: a check that passes at once reports no
// wait, and one that passes after an index reports the time it waited.
func TestAuthorizeWithinReportsTheWait(t *testing.T) {
	mod := &Module{}
	if waited, err := mod.authorizeWithin(fixedGrace(time.Minute), nil, nil, func() bool { return true }); err != nil || waited != 0 {
		t.Fatalf("authorizeWithin = %v, %v; want 0, nil", waited, err)
	}

	// note: the first check, which fails, starts the index, so the wait always
	// follows the first check and precedes the pass.
	var passed atomic.Bool
	var calls int
	waited, err := mod.authorizeWithin(fixedGrace(effectTimeout), nil, nil, func() bool {
		calls++
		if calls == 1 {
			go func() {
				passed.Store(true)
				mod.onContractIndexed(&authapi.SignedContract{})
			}()
			return false
		}
		return passed.Load()
	})
	if err != nil || waited <= 0 {
		t.Fatalf("authorizeWithin = %v, %v; want a wait and nil", waited, err)
	}
}

// TestAuthorizeWithinChecksOnceMoreAtNoGrace: a contract indexed between the
// first check and the grace read makes the grace report no wait; one more
// check passes, and no wait is reported (D209).
func TestAuthorizeWithinChecksOnceMoreAtNoGrace(t *testing.T) {
	mod := &Module{}
	indexed := false
	grace := func() time.Duration { indexed = true; return 0 }
	waited, err := mod.authorizeWithin(grace, nil, nil, func() bool { return indexed })
	if err != nil || waited != 0 {
		t.Fatalf("authorizeWithin = %v, %v; want 0, nil", waited, err)
	}
}

// fixedGrace returns a grace func that always reports d.
func fixedGrace(d time.Duration) func() time.Duration {
	return func() time.Duration { return d }
}

// TestAuthorizeWithinAsksTheGraceOnlyAfterARefusal pins that a relay admitted
// at once never reads the grace, which costs an auth index read (relayGrace).
func TestAuthorizeWithinAsksTheGraceOnlyAfterARefusal(t *testing.T) {
	mod := &Module{}
	asked := 0
	grace := func() time.Duration { asked++; return 0 }

	if _, err := mod.authorizeWithin(grace, nil, nil, func() bool { return true }); err != nil {
		t.Fatalf("a pass at once ended with %v", err)
	}
	if asked != 0 {
		t.Fatalf("a pass at once asked the grace %d times; want 0", asked)
	}

	if _, err := mod.authorizeWithin(grace, nil, nil, func() bool { return false }); !errors.Is(err, errNoRelayContract) {
		t.Fatalf("a refusal with no grace ended with %v; want errNoRelayContract", err)
	}
	if asked != 1 {
		t.Fatalf("a refusal asked the grace %d times; want 1", asked)
	}
}
