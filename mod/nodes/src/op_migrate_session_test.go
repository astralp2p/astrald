package nodes

import (
	"io"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
)

// migrateSessionQuery names sess and the fixture's target link, without start.
func migrateSessionQuery(f *migrationFixture, sess *session) string {
	return "nodes.migrate_session?session_id=" + sess.Nonce.String() + "&link_id=" + f.targetLink.id.String()
}

// linkPeerSessions returns the open sessions on the fixture's old link, by kind.
// The fixture's own session names the link peer as its logical peer. The other
// two name an app: one relayed in for an app on the peer, recorded as at
// Mux.handleRelayQuery, and one routed out to an app target, recorded as at
// Mux.RouteQuery for a local caller.
func linkPeerSessions(t *testing.T, f *migrationFixture, app *astral.Identity) map[string]*session {
	t.Helper()
	peer := f.oldLink.mux.RemoteIdentity()
	sessions := map[string]*session{"peer": f.session}
	for name, s := range map[string]struct {
		source   *astral.Identity
		outbound bool
	}{
		"relayed app caller": {peer, false},
		"app target":         {nil, true},
	} {
		sess, ok := f.oldLink.mux.createSession(astral.NewNonce(), app, s.source, "svc", s.outbound, defaultBufferSize)
		if !ok {
			t.Fatalf("create %v session", name)
		}
		sess.setState(stateOpen)
		sessions[name] = sess
	}
	return sessions
}

// TestMigrateSessionRefusesAResponderOtherThanThePeer: without start the op runs
// the responder side for the initiator, the node across the session's link.
// Another caller holding MigrateSessionAction is refused, including the session's logical
// peer when that is an app, and the session stays open on its link.
func TestMigrateSessionRefusesAResponderOtherThanThePeer(t *testing.T) {
	f := newMigrationFixture(t)
	f.mod.Deps.Auth = &recordingAuth{verdict: true}
	app := astral.GenerateIdentity()

	for name, sess := range linkPeerSessions(t, f, app) {
		for caller, id := range map[string]*astral.Identity{"another node": astral.GenerateIdentity(), "the app": app} {
			w := newRecordingWriter()
			if err := route(t, f.mod.OpMigrateSession, id, migrateSessionQuery(f, sess), w); err != nil {
				t.Fatalf("%v session, %v: route: %v", name, caller, err)
			}
			if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
				t.Fatalf("%v session, %v: answered %q; want %q", name, caller, got, want)
			}
			if _, moved := f.targetLink.mux.sessions.Get(sess.Nonce); !sess.IsOpen() || moved {
				t.Fatalf("%v session, %v: a caller other than the link peer moved the session", name, caller)
			}
		}
	}
}

// TestMigrateSessionAdmitsThePeerAsResponder: the node across the session's link
// passes the ownership check for every kind of session and reaches the signal
// exchange. Its channel closes before the ready signal, so the op answers the
// unexpected EOF instead of a refusal.
func TestMigrateSessionAdmitsThePeerAsResponder(t *testing.T) {
	f := newMigrationFixture(t)
	f.mod.Deps.Auth = &recordingAuth{verdict: true}
	peer := f.oldLink.mux.RemoteIdentity()

	for name, sess := range linkPeerSessions(t, f, astral.GenerateIdentity()) {
		w := newRecordingWriter()
		op, err := routing.NewOp(f.mod.OpMigrateSession)
		if err != nil {
			t.Fatalf("new op: %v", err)
		}
		// why: closing the caller's side also closes the answer writer, so the op
		// has answered only once it returns.
		returned := make(chan struct{})
		op.LogFunc = func(*routing.Report) { close(returned) }

		ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
		toOp, err := op.RouteQuery(ctx, astral.Launch(query.New(peer, peer, migrateSessionQuery(f, sess), nil)), w)
		if err != nil {
			cancel()
			t.Fatalf("%v session: route: %v", name, err)
		}
		toOp.Close()

		select {
		case <-returned:
		case <-time.After(10 * time.Second):
			t.Fatalf("%v session: the op never returned", name)
		}
		cancel()

		if got, want := w.refusal(t), io.ErrUnexpectedEOF.Error(); got != want {
			t.Fatalf("%v session: answered the link peer %q; want %q", name, got, want)
		}
	}
}

// TestOpMigrateSessionRefusesAnInvalidMove: the link peer asks to move a
// session with a bad argument or in a bad state. Each case answers its error
// and leaves the session on the old link.
func TestOpMigrateSessionRefusesAnInvalidMove(t *testing.T) {
	tests := []struct {
		name string
		// note: query may change the fixture before it returns the query string.
		query func(f *migrationFixture) string
		want  error
	}{
		{"unknown session", func(f *migrationFixture) string {
			return "nodes.migrate_session?session_id=" + astral.NewNonce().String() + "&link_id=" + f.targetLink.id.String()
		}, nodesmod.ErrSessionNotFound},
		{"session migrating", func(f *migrationFixture) string {
			f.session.setState(stateMigrating)
			return migrateSessionQuery(f, f.session)
		}, nodesmod.ErrInvalidSessionState},
		{"unknown target link", func(f *migrationFixture) string {
			return "nodes.migrate_session?session_id=" + f.session.Nonce.String() + "&link_id=" + astral.NewNonce().String()
		}, nodesmod.ErrLinkNotFound},
		{"target is the session's link", func(f *migrationFixture) string {
			return "nodes.migrate_session?session_id=" + f.session.Nonce.String() + "&link_id=" + f.oldLink.id.String()
		}, nodesmod.ErrSessionAlreadyOnLink},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newMigrationFixture(t)
			f.mod.Deps.Auth = &recordingAuth{verdict: true}
			peer := f.oldLink.mux.RemoteIdentity()

			w := newRecordingWriter()
			if err := route(t, f.mod.OpMigrateSession, peer, tt.query(f), w); err != nil {
				t.Fatalf("route: %v", err)
			}
			if got, want := w.refusal(t), tt.want.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}
			if _, ok := f.oldLink.mux.sessions.Get(f.session.Nonce); !ok || f.migrated() {
				t.Fatal("the session left the old link")
			}
		})
	}
}

// opMigrateSessionDuplex routes queryString from caller to nodes.migrate_session
// and returns the caller's end of the signalling channel and the op's result.
func opMigrateSessionDuplex(t *testing.T, f *migrationFixture, caller *astral.Identity, queryString string) (*migrationPeer, <-chan error) {
	t.Helper()
	op, err := routing.NewOp(f.mod.OpMigrateSession)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	result := make(chan error, 1)
	op.LogFunc = func(r *routing.Report) { result <- r.Err }

	fromOpR, fromOpW := io.Pipe()
	t.Cleanup(func() {
		fromOpW.Close()
		fromOpR.Close()
	})

	ctx, cancel := astral.NewContext(nil).WithTimeout(effectTimeout)
	defer cancel()
	toOp, err := op.RouteQuery(ctx, astral.Launch(query.New(caller, caller, queryString, nil)), fromOpW)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	t.Cleanup(func() { toOp.Close() })

	peer := &migrationPeer{
		out:      channel.New(channel.Join(eofReader{}, toOp)),
		outClose: toOp,
		received: make(chan astral.Object, 16),
	}
	go func() {
		recv := channel.NewReceiver(fromOpR)
		for {
			obj, err := recv.Receive()
			if err != nil {
				return
			}
			peer.received <- obj
		}
	}()
	return peer, result
}

// TestOpMigrateSessionMovesTheSessionAsResponder: the link peer runs the
// initiator side and sends every signal. The op returns nil and the session
// is on the target link's mux.
func TestOpMigrateSessionMovesTheSessionAsResponder(t *testing.T) {
	f := newMigrationFixture(t)
	f.mod.Deps.Auth = &recordingAuth{verdict: true}
	peer, result := opMigrateSessionDuplex(t, f, f.oldLink.mux.RemoteIdentity(), migrateSessionQuery(f, f.session))

	peer.send(t, nodes.MigrateSignalReady)
	peer.expect(t, nodes.MigrateSignalSwitched)
	peer.send(t, nodes.MigrateSignalResume)
	peer.expect(t, nodes.MigrateSignalDone)

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("op returned %v; want nil", err)
		}
	case <-time.After(effectTimeout):
		t.Fatal("the op never returned")
	}
	if !f.migrated() {
		t.Fatal("the session is not on the target link")
	}
	if !f.session.IsOpen() {
		t.Fatal("the session is not open after the migration")
	}
}
