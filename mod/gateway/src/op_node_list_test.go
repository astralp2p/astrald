package gateway

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/astralp2p/astral-go/api/gateway"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
)

// note: opNodeListAnswers decodes every object the op wrote to the caller.
func opNodeListAnswers(t *testing.T, w *recordingWriter) []astral.Object {
	t.Helper()

	w.mu.Lock()
	defer w.mu.Unlock()

	r := channel.NewReceiver(bytes.NewReader(w.buf.Bytes()))
	var objs []astral.Object
	for {
		obj, err := r.Receive()
		if errors.Is(err, io.EOF) {
			return objs
		}
		if err != nil {
			t.Fatalf("decode answer %d: %v", len(objs), err)
		}
		objs = append(objs, obj)
	}
}

// note: node_list streams the public registered nodes and skips the private ones.
func TestOpNodeListSkipsPrivateNodes(t *testing.T) {
	mod := &Module{}
	public, private := astral.GenerateIdentity(), astral.GenerateIdentity()
	for id, visibility := range map[*astral.Identity]gateway.Visibility{
		public:  gateway.VisibilityPublic,
		private: gateway.VisibilityPrivate,
	} {
		node := &registeredNode{Identity: id, Nonce: astral.NewNonce()}
		node.SetVisibility(visibility)
		mod.registeredNodes.Set(id.String(), node)
	}

	w := newRecordingWriter()
	if err := route(t, mod.OpNodeList, astral.GenerateIdentity(), "gateway.node_list", w); err != nil {
		t.Fatalf("gateway.node_list was refused: %v", err)
	}
	answered(t, w)

	objs := opNodeListAnswers(t, w)
	if len(objs) != 2 {
		t.Fatalf("gateway.node_list answered %d objects %v; want the public identity and EOS", len(objs), objs)
	}
	if id, ok := objs[0].(*astral.Identity); !ok || !id.IsEqual(public) {
		t.Fatalf("gateway.node_list answered %v first; want the public node %v", objs[0], public)
	}
	if _, ok := objs[1].(*astral.EOS); !ok {
		t.Fatalf("gateway.node_list ended with %v; want EOS", objs[1])
	}
}
