package nodes

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
)

// migrationFixture is a module with one open mux session on oldLink and an
// empty targetLink to migrate it to.
type migrationFixture struct {
	mod        *Module
	session    *session
	oldLink    *Link
	targetLink *Link
}

func newMigrationFixture(t *testing.T) *migrationFixture {
	t.Helper()

	localID, remoteID := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := &Module{log: log.New(localID)}
	mod.linkPool = NewLinkPool(mod)

	newLink := func() *Link {
		ch := channel.New(&recordingLink{}, channel.WithLockedWrites())
		return &Link{id: astral.NewNonce(), mux: newMux(mod, ch, localID, remoteID, nil, nil)}
	}
	oldLink, targetLink := newLink(), newLink()
	if err := mod.linkPool.links.Add(oldLink, targetLink); err != nil {
		t.Fatalf("add links: %v", err)
	}

	sess, ok := oldLink.mux.createSession(astral.NewNonce(), remoteID, remoteID, "test", true, defaultBufferSize)
	if !ok {
		t.Fatal("create session")
	}
	sess.setState(stateOpen)

	// why: the old input buffer closes when the peer's migrate frame arrives.
	// Closed upfront, WaitClosed returns at once, so a signal read that wrongly
	// succeeds runs the migration to completion instead of timing out.
	sess.reader.(*muxSessionReader).Buf().Close()

	return &migrationFixture{mod: mod, session: sess, oldLink: oldLink, targetLink: targetLink}
}

// migrated reports whether the session now lives on the target link's mux.
func (f *migrationFixture) migrated() bool {
	_, ok := f.targetLink.mux.sessions.Get(f.session.Nonce)
	return ok
}

// migrationPeer is the far end of the signalling channel. It receives every
// object the local side sends, and closing its write side gives the local
// side EOF while local sends still succeed.
type migrationPeer struct {
	out      *channel.Channel
	outClose io.Closer
	received chan astral.Object
}

// newMigrationPeer answers the local side's channel and its peer.
func newMigrationPeer(t *testing.T) (*channel.Channel, *migrationPeer) {
	t.Helper()

	toLocalR, toLocalW := io.Pipe()
	toPeerR, toPeerW := io.Pipe()
	t.Cleanup(func() {
		toLocalW.Close()
		toPeerR.Close()
	})

	peer := &migrationPeer{
		out:      channel.New(channel.Join(eofReader{}, toLocalW)),
		outClose: toLocalW,
		received: make(chan astral.Object, 16),
	}
	go func() {
		recv := channel.NewReceiver(toPeerR)
		for {
			obj, err := recv.Receive()
			if err != nil {
				return
			}
			peer.received <- obj
		}
	}()

	return channel.New(channel.Join(toLocalR, toPeerW)), peer
}

// eofReader is the peer's unused read side; the peer reads through received.
type eofReader struct{}

func (eofReader) Read([]byte) (int, error) { return 0, io.EOF }

func (p *migrationPeer) expect(t *testing.T, signal astral.String8) {
	t.Helper()
	select {
	case obj := <-p.received:
		sig, ok := obj.(*nodes.MigrateSignal)
		if !ok || sig.Signal != signal {
			t.Errorf("peer received %v; want the %v signal", obj, signal)
		}
	case <-time.After(effectTimeout):
		t.Errorf("peer never received the %v signal", signal)
	}
}

func (p *migrationPeer) send(t *testing.T, signal astral.String8) {
	t.Helper()
	if err := p.out.Send(&nodes.MigrateSignal{Signal: signal, Buffer: defaultBufferSize}); err != nil {
		t.Errorf("peer send %v: %v", signal, err)
	}
}

func (p *migrationPeer) close() { p.outClose.Close() }

// TestMigrationFailsWhenPeerClosesBeforeASignal closes the peer before each of
// the four signal reads of a session migration. Each case must fail the
// migration with io.ErrUnexpectedEOF and leave the session off the target
// link, rather than read the missing signal as received.
func TestMigrationFailsWhenPeerClosesBeforeASignal(t *testing.T) {
	type side func(*migrationFixture, *astral.Context, *channel.Channel) error
	initiator := func(f *migrationFixture, ctx *astral.Context, ch *channel.Channel) error {
		return f.mod.initiateMigration(ctx, ch, f.session, f.targetLink)
	}
	responder := func(f *migrationFixture, ctx *astral.Context, ch *channel.Channel) error {
		return f.mod.acceptMigration(ctx, ch, f.session, f.targetLink)
	}

	tests := []struct {
		name string
		side side
		peer func(*testing.T, *migrationPeer)
	}{
		{"initiator before switched", initiator, func(t *testing.T, p *migrationPeer) {
			p.expect(t, nodes.MigrateSignalReady)
			p.close()
		}},
		{"initiator before done", initiator, func(t *testing.T, p *migrationPeer) {
			p.expect(t, nodes.MigrateSignalReady)
			p.send(t, nodes.MigrateSignalSwitched)
			p.expect(t, nodes.MigrateSignalResume)
			p.close()
		}},
		{"responder before ready", responder, func(t *testing.T, p *migrationPeer) {
			p.close()
		}},
		{"responder before resume", responder, func(t *testing.T, p *migrationPeer) {
			p.send(t, nodes.MigrateSignalReady)
			p.expect(t, nodes.MigrateSignalSwitched)
			p.close()
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newMigrationFixture(t)
			ch, peer := newMigrationPeer(t)

			peerDone := make(chan struct{})
			go func() {
				defer close(peerDone)
				tt.peer(t, peer)
			}()

			ctx, cancel := astral.NewContext(nil).WithTimeout(effectTimeout)
			defer cancel()

			err := tt.side(f, ctx, ch)
			<-peerDone

			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("migration err = %v; want %v", err, io.ErrUnexpectedEOF)
			}
			if f.migrated() {
				t.Error("the session moved to the target link without the peer's signal")
			}
		})
	}
}

// TestMigrationCompletesWhenPeerSendsEverySignal is the control for the test
// above: with every signal delivered, both sides move the session to the
// target link and return nil.
func TestMigrationCompletesWhenPeerSendsEverySignal(t *testing.T) {
	t.Run("initiator", func(t *testing.T) {
		f := newMigrationFixture(t)
		ch, peer := newMigrationPeer(t)
		peerDone := make(chan struct{})
		go func() {
			defer close(peerDone)
			peer.expect(t, nodes.MigrateSignalReady)
			peer.send(t, nodes.MigrateSignalSwitched)
			peer.expect(t, nodes.MigrateSignalResume)
			peer.send(t, nodes.MigrateSignalDone)
		}()

		ctx, cancel := astral.NewContext(nil).WithTimeout(effectTimeout)
		defer cancel()
		if err := f.mod.initiateMigration(ctx, ch, f.session, f.targetLink); err != nil {
			t.Fatalf("migration err = %v; want nil", err)
		}
		<-peerDone
		if !f.migrated() {
			t.Fatal("the session is not on the target link")
		}
	})

	t.Run("responder", func(t *testing.T) {
		f := newMigrationFixture(t)
		ch, peer := newMigrationPeer(t)
		peerDone := make(chan struct{})
		go func() {
			defer close(peerDone)
			peer.send(t, nodes.MigrateSignalReady)
			peer.expect(t, nodes.MigrateSignalSwitched)
			peer.send(t, nodes.MigrateSignalResume)
			peer.expect(t, nodes.MigrateSignalDone)
		}()

		ctx, cancel := astral.NewContext(nil).WithTimeout(effectTimeout)
		defer cancel()
		if err := f.mod.acceptMigration(ctx, ch, f.session, f.targetLink); err != nil {
			t.Fatalf("migration err = %v; want nil", err)
		}
		<-peerDone
		if !f.migrated() {
			t.Fatal("the session is not on the target link")
		}
	})
}

// TestInitiatorAttachesSessionBeforeResume checks the order the responder
// relies on: it writes on the target link as soon as it reads Resume, so the
// initiator's session must already be on the target link's mux by then.
func TestInitiatorAttachesSessionBeforeResume(t *testing.T) {
	f := newMigrationFixture(t)
	ch, peer := newMigrationPeer(t)
	attached := make(chan bool, 1)
	peerDone := make(chan struct{})
	go func() {
		defer close(peerDone)
		peer.expect(t, nodes.MigrateSignalReady)
		peer.send(t, nodes.MigrateSignalSwitched)
		peer.expect(t, nodes.MigrateSignalResume)
		attached <- f.migrated()
		peer.send(t, nodes.MigrateSignalDone)
	}()

	ctx, cancel := astral.NewContext(nil).WithTimeout(effectTimeout)
	defer cancel()
	if err := f.mod.initiateMigration(ctx, ch, f.session, f.targetLink); err != nil {
		t.Fatalf("migration err = %v; want nil", err)
	}
	<-peerDone
	if !<-attached {
		t.Fatal("the session was not on the target link's mux when the peer read Resume")
	}
	if !f.session.IsOpen() {
		t.Fatal("the session is not open after the migration")
	}
}

// TestMigrationResponderIsTheLinkPeer: the initiator addresses the node across
// the session's link for every kind of session, including a session relayed in
// for an app, whose logical peer is the app.
func TestMigrationResponderIsTheLinkPeer(t *testing.T) {
	f := newMigrationFixture(t)
	peer := f.oldLink.mux.RemoteIdentity()

	for name, sess := range linkPeerSessions(t, f, astral.GenerateIdentity()) {
		got, err := f.mod.migrationResponder(sess)
		if err != nil {
			t.Fatalf("%v session: %v", name, err)
		}
		if !got.IsEqual(peer) {
			t.Fatalf("%v session: responder %v; want the link peer %v", name, got, peer)
		}
	}
}

// TestMigrationResponderAnswersLinkNotFoundForAnUnlinkedSession: a session on
// no pooled link has no responder.
func TestMigrationResponderAnswersLinkNotFoundForAnUnlinkedSession(t *testing.T) {
	f := newMigrationFixture(t)
	peer := f.oldLink.mux.RemoteIdentity()
	unlinked := newSession(astral.NewNonce(), peer, peer, "unlinked", true)

	got, err := f.mod.migrationResponder(unlinked)
	if !errors.Is(err, nodesmod.ErrLinkNotFound) {
		t.Fatalf("err = %v; want %v", err, nodesmod.ErrLinkNotFound)
	}
	if got != nil {
		t.Fatalf("responder = %v; want nil", got)
	}
}

// migrateSessionSilentChannel returns a signalling channel whose peer sends
// nothing, and the writer that records what the local side sends.
func migrateSessionSilentChannel() (*channel.Channel, *recordingWriter) {
	w := newRecordingWriter()
	return channel.New(channel.Join(eofReader{}, w)), w
}

// TestInitiateMigrationRefusesASessionNotOpen: a session already migrating
// fails Begin. initiateMigration returns ErrInvalidSessionState, sends no
// signal, and leaves the session migrating on the old link.
func TestInitiateMigrationRefusesASessionNotOpen(t *testing.T) {
	f := newMigrationFixture(t)
	f.session.setState(stateMigrating)
	ch, w := migrateSessionSilentChannel()

	ctx, cancel := astral.NewContext(nil).WithTimeout(effectTimeout)
	defer cancel()
	err := f.mod.initiateMigration(ctx, ch, f.session, f.targetLink)
	if !errors.Is(err, nodesmod.ErrInvalidSessionState) {
		t.Fatalf("err = %v; want %v", err, nodesmod.ErrInvalidSessionState)
	}
	if n := w.written(); n != 0 {
		t.Errorf("sent %d bytes to the peer; want none", n)
	}
	if state := f.session.getState(); state != stateMigrating {
		t.Errorf("session state %v; want stateMigrating", state)
	}
	if _, ok := f.oldLink.mux.sessions.Get(f.session.Nonce); !ok || f.migrated() {
		t.Error("the session left the old link")
	}
}

// TestInitiateMigrationRefusesANonMuxSession: a session whose reader is not a
// mux session reader cannot migrate. initiateMigration returns
// ErrMigrationNotSupported before it sends a signal, and the session stays open.
func TestInitiateMigrationRefusesANonMuxSession(t *testing.T) {
	f := newMigrationFixture(t)
	peer := f.oldLink.mux.RemoteIdentity()
	sess := newSession(astral.NewNonce(), peer, peer, "plain", true)
	if err := sess.Setup(io.NopCloser(eofReader{}), nopWriteCloser{}); err != nil {
		t.Fatalf("setup: %v", err)
	}
	sess.setState(stateOpen)
	ch, w := migrateSessionSilentChannel()

	ctx, cancel := astral.NewContext(nil).WithTimeout(effectTimeout)
	defer cancel()
	err := f.mod.initiateMigration(ctx, ch, sess, f.targetLink)
	if !errors.Is(err, nodesmod.ErrMigrationNotSupported) {
		t.Fatalf("err = %v; want %v", err, nodesmod.ErrMigrationNotSupported)
	}
	if n := w.written(); n != 0 {
		t.Errorf("sent %d bytes to the peer; want none", n)
	}
	if !sess.IsOpen() {
		t.Error("the session is not open after the refusal")
	}
}

// TestInitiateMigrationClosesTheSessionWhenCancelledWhileDraining: the peer
// answers Switched, then the context ends while the old input buffer is still
// open. initiateMigration returns context.Canceled and closes the session.
func TestInitiateMigrationClosesTheSessionWhenCancelledWhileDraining(t *testing.T) {
	f := newMigrationFixture(t)
	peerID := f.oldLink.mux.RemoteIdentity()
	// why not f.session: the fixture closes its old input buffer upfront.
	sess, ok := f.oldLink.mux.createSession(astral.NewNonce(), peerID, peerID, "draining", true, defaultBufferSize)
	if !ok {
		t.Fatal("create session")
	}
	sess.setState(stateOpen)

	ch, peer := newMigrationPeer(t)
	ctx, cancel := astral.NewContext(nil).WithTimeout(effectTimeout)
	defer cancel()

	peerDone := make(chan struct{})
	go func() {
		defer close(peerDone)
		peer.expect(t, nodes.MigrateSignalReady)
		peer.send(t, nodes.MigrateSignalSwitched)
		cancel()
	}()

	err := f.mod.initiateMigration(ctx, ch, sess, f.targetLink)
	<-peerDone

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v; want %v", err, context.Canceled)
	}
	if state := sess.getState(); state != stateClosed {
		t.Errorf("session state %v; want stateClosed", state)
	}
	if _, onOld := f.oldLink.mux.sessions.Get(sess.Nonce); onOld {
		t.Error("the closed session is still on the old link")
	}
	if _, onTarget := f.targetLink.mux.sessions.Get(sess.Nonce); onTarget {
		t.Error("the closed session moved to the target link")
	}
}

// TestInitiateMigrationClosesTheSessionWhenReadyFails: the signalling channel
// fails the first send. initiateMigration returns the send error and closes
// the session it already began to move, off both links.
func TestInitiateMigrationClosesTheSessionWhenReadyFails(t *testing.T) {
	f := newMigrationFixture(t)
	errGone := errors.New("signalling channel gone")
	toPeerR, toPeerW := io.Pipe()
	toPeerR.CloseWithError(errGone)
	ch := channel.New(channel.Join(eofReader{}, toPeerW))

	ctx, cancel := astral.NewContext(nil).WithTimeout(effectTimeout)
	defer cancel()
	err := f.mod.initiateMigration(ctx, ch, f.session, f.targetLink)
	if !errors.Is(err, errGone) {
		t.Fatalf("err = %v; want %v", err, errGone)
	}
	if state := f.session.getState(); state != stateClosed {
		t.Errorf("session state %v; want stateClosed", state)
	}
	if _, onOld := f.oldLink.mux.sessions.Get(f.session.Nonce); onOld || f.migrated() {
		t.Error("the closed session is still on a link")
	}
}
