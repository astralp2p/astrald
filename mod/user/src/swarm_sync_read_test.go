package user

import (
	"bytes"
	"io"
	"slices"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// fileNode is the local node; it answers vfs.read of a file it holds, by its
// path, with the raw bytes of the file, as the node VFS of a peer does, and
// rejects every other query, as vfs.read rejects a refused or missing file.
// It records each vfs.read it routes.
type fileNode struct {
	astral.Node
	id    *astral.Identity
	files map[string][]byte

	mu    sync.Mutex
	reads []fileRead
}

// fileRead is a vfs.read a fileNode routed.
type fileRead struct {
	caller, target *astral.Identity
	vfs, path      string
}

func (n *fileNode) Identity() *astral.Identity { return n.id }

func (n *fileNode) RouteQuery(_ *astral.Context, q *astral.InFlightQuery, w io.WriteCloser) (io.WriteCloser, error) {
	method, params := query.Parse(q.QueryString.String())
	if method != vfsapi.MethodRead {
		return query.Reject()
	}
	n.mu.Lock()
	n.reads = append(n.reads, fileRead{caller: q.Caller, target: q.Target, vfs: params["vfs"], path: params["path"]})
	data, ok := n.files[params["path"]]
	n.mu.Unlock()
	if !ok {
		return query.Reject()
	}

	return query.Accept(q, w, func(conn astral.Conn) {
		defer conn.Close()
		conn.Write(data)
	})
}

// refOfEntry returns the ref of obj and the canonical bytes of its file.
func refOfEntry(t *testing.T, obj astral.Object) (*user.SwarmStateRef, []byte) {
	t.Helper()
	data, err := astral.EncodeBytes(obj, astral.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	return &user.SwarmStateRef{Kind: obj.ObjectType(), ID: mustID(t, obj)}, data
}

// TestReadSwarmStateOfSkipsARefusedFile: the reader asks the peer's own VFS
// for each file of refs with vfs.read, as this node, in order, and hands got
// each entry it decodes. A file the peer refuses and a file whose content
// does not decode are skipped, and the read goes on.
func TestReadSwarmStateOfSkipsARefusedFile(t *testing.T) {
	peer := astral.GenerateIdentity()
	first, second := newKindRequest(astral.GenerateIdentity()), newKindRequest(astral.GenerateIdentity())
	firstRef, firstData := refOfEntry(t, first)
	secondRef, secondData := refOfEntry(t, second)
	refused := &user.SwarmStateRef{Kind: first.ObjectType(), ID: mustID(t, astral.NewString8("refused"))}
	garbled := &user.SwarmStateRef{Kind: first.ObjectType(), ID: mustID(t, astral.NewString8("garbled"))}
	node := &fileNode{id: astral.GenerateIdentity(), files: map[string][]byte{
		firstRef.Path():  firstData,
		garbled.Path():   []byte("not an entry"),
		secondRef.Path(): secondData,
	}}
	mod := &Module{node: node, log: log.New(nil)}

	var got []string
	err := mod.readSwarmStateOf(astral.NewContext(nil), peer, []*user.SwarmStateRef{firstRef, refused, garbled, secondRef}, func(obj astral.Object) {
		got = append(got, mustID(t, obj).String())
	})
	if err != nil {
		t.Fatalf("read: %v", err)
	}

	if want := []string{firstRef.ID.String(), secondRef.ID.String()}; !slices.Equal(got, want) {
		t.Errorf("got %v; want %v", got, want)
	}
	wantPaths := []string{firstRef.Path(), refused.Path(), garbled.Path(), secondRef.Path()}
	if len(node.reads) != len(wantPaths) {
		t.Fatalf("routed %d reads; want one per ref, %d", len(node.reads), len(wantPaths))
	}
	for i, r := range node.reads {
		if r.path != wantPaths[i] || r.vfs != peer.String() || !r.target.IsEqual(peer) || !r.caller.IsEqual(node.id) {
			t.Errorf("read %d = %+v; want %v of the VFS %v at the target %v, as the node %v", i, r, wantPaths[i], peer, peer, node.id)
		}
	}
}

// TestReadSwarmStateOfStopsWhenCtxEnds: once ctx ends, the reader asks no
// further file and returns the error of ctx.
func TestReadSwarmStateOfStopsWhenCtxEnds(t *testing.T) {
	entry := newKindRequest(astral.GenerateIdentity())
	ref, data := refOfEntry(t, entry)
	node := &fileNode{id: astral.GenerateIdentity(), files: map[string][]byte{ref.Path(): data}}
	mod := &Module{node: node, log: log.New(nil)}
	ctx, cancel := astral.NewContext(nil).WithCancel()

	var got int
	err := mod.readSwarmStateOf(ctx, astral.GenerateIdentity(), []*user.SwarmStateRef{ref, ref}, func(astral.Object) {
		got++
		cancel()
	})
	if err == nil || ctx.Err() == nil || got != 1 {
		t.Errorf("read returned %v after %d entries; want the error of ctx after one", err, got)
	}
}

// TestReadPeerFileCutsAnOversizedFile: the reader keeps no more than
// swarmstate.MaxEntrySize+1 bytes of a file.
func TestReadPeerFileCutsAnOversizedFile(t *testing.T) {
	const path = "/swarmstate/kind/big"
	node := &fileNode{id: astral.GenerateIdentity(), files: map[string][]byte{path: make([]byte, 2*swarmstate.MaxEntrySize)}}
	mod := &Module{node: node, log: log.New(nil)}

	data, err := mod.readPeerFile(astral.NewContext(nil), astral.GenerateIdentity(), path)
	if err != nil || len(data) != swarmstate.MaxEntrySize+1 {
		t.Errorf("read %d bytes, %v; want %d", len(data), err, swarmstate.MaxEntrySize+1)
	}
}

// TestDecodeEntryKeepsTheIDOfAnUnknownType: an entry of a type with no
// blueprint here decodes as an *astral.UnparsedObject whose ID is the ID of
// its file, and a known entry decodes as its own type.
func TestDecodeEntryKeepsTheIDOfAnUnknownType(t *testing.T) {
	unknown := astral.NewUnparsedObject("test.no_blueprint", []byte("an entry no node reads"))
	data, err := astral.EncodeBytes(unknown, astral.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	fileID, err := astral.Resolve(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}

	obj, err := decodeEntry(data)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := obj.(*astral.UnparsedObject); !ok {
		t.Fatalf("decoded a %T; want *astral.UnparsedObject", obj)
	}
	if id := mustID(t, obj); !id.IsEqual(fileID) {
		t.Errorf("the decoded entry has the ID %v; want the ID of its file, %v", id, fileID)
	}

	known := newKindRequest(astral.GenerateIdentity())
	_, data = refOfEntry(t, known)
	obj, err = decodeEntry(data)
	if err != nil || obj.ObjectType() != known.ObjectType() {
		t.Fatalf("decode a known entry = %T, %v; want a %v", obj, err, known.ObjectType())
	}
	if _, ok := obj.(*astral.UnparsedObject); ok {
		t.Error("decoded a known entry unparsed")
	}
	if !mustID(t, obj).IsEqual(mustID(t, known)) {
		t.Error("the decoded known entry has another ID")
	}

	if _, err := decodeEntry([]byte("not an entry")); err == nil {
		t.Error("decoded garbage")
	}
}
