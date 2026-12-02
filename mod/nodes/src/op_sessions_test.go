package nodes

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
)

// opSessionsInfos runs nodes.sessions on the fixture's module and returns the
// session_info answers, failing unless the answer ends with EOS.
func opSessionsInfos(t *testing.T, f *migrationFixture) []*nodes.SessionInfo {
	t.Helper()
	f.mod.Deps.Auth = &recordingAuth{verdict: true}

	w := newRecordingWriter()
	if err := route(t, f.mod.OpSessions, astral.GenerateIdentity(), "nodes.sessions", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	got := w.answers(t)
	if len(got) == 0 {
		t.Fatal("the op answered nothing; want session_info objects and EOS")
	}
	if _, ok := got[len(got)-1].(*astral.EOS); !ok {
		t.Fatalf("last answer is %v; want EOS", got[len(got)-1])
	}

	infos := make([]*nodes.SessionInfo, 0, len(got)-1)
	for i, obj := range got[:len(got)-1] {
		info, ok := obj.(*nodes.SessionInfo)
		if !ok {
			t.Fatalf("answer %d is %v; want a session_info", i, obj)
		}
		infos = append(infos, info)
	}
	return infos
}

// TestOpSessionsSkipsSessionsNotOpen: the old link's mux holds the fixture's
// open session and a session still routing. nodes.sessions answers only the
// open session, on the old link.
func TestOpSessionsSkipsSessionsNotOpen(t *testing.T) {
	f := newMigrationFixture(t)
	peer := f.oldLink.mux.RemoteIdentity()
	pending, ok := f.oldLink.mux.createSession(astral.NewNonce(), peer, peer, "pending", true, defaultBufferSize)
	if !ok {
		t.Fatal("create routing session")
	}
	if pending.getState() != stateRouting {
		t.Fatalf("new session state %v; want stateRouting", pending.getState())
	}

	infos := opSessionsInfos(t, f)
	if len(infos) != 1 {
		t.Fatalf("answered %d sessions; want only the open one", len(infos))
	}
	if infos[0].ID != f.session.Nonce {
		t.Errorf("answered session %v; want %v", infos[0].ID, f.session.Nonce)
	}
	if infos[0].LinkID != f.oldLink.id {
		t.Errorf("answered link %v; want %v", infos[0].LinkID, f.oldLink.id)
	}
}

// TestOpSessionsAnswersSessionsInCreationOrder: the older of two open sessions
// sits on the target link and the newer on the old link. nodes.sessions answers
// the older session first, each with its own link.
func TestOpSessionsAnswersSessionsInCreationOrder(t *testing.T) {
	f := newMigrationFixture(t)
	peer := f.targetLink.mux.RemoteIdentity()
	older, ok := f.targetLink.mux.createSession(astral.NewNonce(), peer, peer, "older", true, defaultBufferSize)
	if !ok {
		t.Fatal("create older session")
	}
	older.setState(stateOpen)
	// note: set before the op runs, so the op's read of createdAt follows this write.
	older.createdAt = f.session.createdAt.Add(-time.Minute)

	infos := opSessionsInfos(t, f)
	want := []struct {
		id   astral.Nonce
		link astral.Nonce
	}{
		{older.Nonce, f.targetLink.id},
		{f.session.Nonce, f.oldLink.id},
	}
	if len(infos) != len(want) {
		t.Fatalf("answered %d sessions; want %d", len(infos), len(want))
	}
	for i, w := range want {
		if infos[i].ID != w.id || infos[i].LinkID != w.link {
			t.Errorf("answer %d is session %v on link %v; want session %v on link %v",
				i, infos[i].ID, infos[i].LinkID, w.id, w.link)
		}
	}
}
