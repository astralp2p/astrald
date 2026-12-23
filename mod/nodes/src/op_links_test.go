package nodes

import (
	"bytes"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
)

// answers waits for the op to close the connection and decodes every object it
// answered, in order, until EOF.
func (w *recordingWriter) answers(t *testing.T) []astral.Object {
	t.Helper()
	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the connection")
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	recv := channel.NewReceiver(bytes.NewReader(w.buf.Bytes()))
	var objs []astral.Object
	for {
		obj, err := recv.Receive()
		if errors.Is(err, io.EOF) {
			return objs
		}
		if err != nil {
			t.Fatalf("decode answer %d: %v", len(objs), err)
		}
		objs = append(objs, obj)
	}
}

// opLinksModule returns a module with an empty link pool whose auth admits every caller.
func opLinksModule() *Module {
	mod := &Module{log: log.New(astral.GenerateIdentity())}
	mod.linkPool = NewLinkPool(mod)
	mod.Deps.Auth = &recordingAuth{verdict: true}
	return mod
}

// opLinksPooledLink adds a link created at createdAt to mod's pool.
//
// why not newLink: newLink stamps createdAt itself and starts loops that read it,
// so a test could not set the creation order without a race.
// note: the far end discards every frame, so a close notice never blocks.
func opLinksPooledLink(t *testing.T, mod *Module, createdAt time.Time) *Link {
	t.Helper()
	local, remote := net.Pipe()
	t.Cleanup(func() {
		local.Close()
		remote.Close()
	})
	go io.Copy(io.Discard, remote)

	conn := pipeIdentityConn{local}
	ch := channel.New(conn, channel.WithLockedWrites())
	link := &Link{
		Channel:   ch,
		id:        astral.NewNonce(),
		conn:      conn,
		createdAt: createdAt,
		done:      make(chan struct{}),
		wakeCh:    make(chan struct{}, 1),
	}
	link.mux = newMux(mod, ch, conn.LocalIdentity(), conn.RemoteIdentity(), nil, nil)

	if err := mod.linkPool.links.Add(link); err != nil {
		t.Fatalf("add link: %v", err)
	}
	return link
}

// TestOpLinksAnswersLinksInCreationOrder: the pool holds two links added
// newer-first. nodes.links answers the older link's info, then the newer
// link's, then EOS.
func TestOpLinksAnswersLinksInCreationOrder(t *testing.T) {
	mod := opLinksModule()
	created := time.Now()
	newer := opLinksPooledLink(t, mod, created.Add(time.Minute))
	older := opLinksPooledLink(t, mod, created)

	w := newRecordingWriter()
	if err := route(t, mod.OpLinks, astral.GenerateIdentity(), "nodes.links", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	got := w.answers(t)
	if len(got) != 3 {
		t.Fatalf("answered %d objects (%v); want 2 link_info and EOS", len(got), got)
	}
	for i, want := range []*Link{older, newer} {
		info, ok := got[i].(*nodes.LinkInfo)
		if !ok {
			t.Fatalf("answer %d is %v; want a link_info", i, got[i])
		}
		if info.ID != want.id {
			t.Errorf("answer %d names link %v; want %v", i, info.ID, want.id)
		}
	}
	if _, ok := got[2].(*astral.EOS); !ok {
		t.Errorf("last answer is %v; want EOS", got[2])
	}
}
