package vfs

import (
	"io"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
)

// swarmReadUser records what the vfs module asks AuthorizeSwarmStateRead and answers allow.
type swarmReadUser struct {
	fakeUser
	allow  bool
	path   string
	fileID *astral.ObjectID
	asked  int
}

func (u *swarmReadUser) AuthorizeSwarmStateRead(_ *astral.Context, _ *astral.Identity, path string, fileID *astral.ObjectID) bool {
	u.asked++
	u.path, u.fileID = path, fileID
	return u.allow
}

// askNode puts action to the node's vfs.authorize as the node and returns the type of the answer.
func askNode(t *testing.T, mod *Module, action auth.Authorizable) string {
	t.Helper()
	c := manageOpen(t, mod.OpAuthorize, mod.identity, vfsapi.MethodAuthorize, "")
	if err := c.ch.Send(action); err != nil {
		t.Fatal(err)
	}
	obj, err := c.next(t)
	if err != nil {
		t.Fatal(err)
	}
	return obj.ObjectType()
}

// The node's vfs.authorize passes a read of the node's VFS that holds SwarmState to the user module, with the ObjectID of the file at the
// path, or nil for a folder; it refuses a write, any other VFS, an invalid path and a node without the user
// module.
func TestNodeEvaluatorAsksTheUserModule(t *testing.T) {
	mod := testModule(t)
	vol := createNamedVFS(t, mod, mod.identity, userapi.SwarmStateVFS)
	kind := addFolder(t, mod, vol, vol.RootID, "kind")
	file := addFile(t, mod, vol, kind.ID, "entry", "content")
	u := &swarmReadUser{allow: true}
	mod.User = u
	reader := auth.NewCheck(astral.GenerateIdentity())
	read := func(vfsID *astral.Identity, path string) string {
		return askNode(t, mod, &vfsapi.ReadAction{Check: reader, VFSID: vfsID, Name: userapi.SwarmStateVFS, Path: astral.String16(path)})
	}
	ack, refused := (&astral.Ack{}).ObjectType(), "error_message"

	if read(mod.identity, "/kind/entry") != ack || u.path != "/kind/entry" || u.fileID == nil || !u.fileID.IsEqual(file.ObjectID) {
		t.Fatalf("a file read asked %q with %v; want the path and the file's ObjectID", u.path, u.fileID)
	}
	if read(mod.identity, "/kind") != ack || u.fileID != nil {
		t.Fatalf("a folder read asked with %v; want no ObjectID", u.fileID)
	}

	u.asked = 0
	write := &vfsapi.WriteAction{Check: reader, VFSID: mod.identity, Name: userapi.SwarmStateVFS, Path: "/kind/entry"}
	if askNode(t, mod, write) != refused || read(astral.GenerateIdentity(), "/kind/entry") != refused ||
		read(mod.identity, "kind") != refused || u.asked != 0 {
		t.Fatalf("a write, another VFS or an invalid path reached the user module %d times", u.asked)
	}

	// a read of another VFS of the node, by name, never reaches the user module
	createVFS(t, mod, mod.identity)
	createNamedVFS(t, mod, mod.identity, "other")
	for _, name := range []astral.String8{defaultName, "other", ""} {
		other := &vfsapi.ReadAction{Check: reader, VFSID: mod.identity, Name: name, Path: "/kind/entry"}
		if askNode(t, mod, other) != refused || u.asked != 0 {
			t.Fatalf("a read of the node's VFS %q reached the user module %d times", name, u.asked)
		}
	}

	mod.User = nil
	if read(mod.identity, "/kind/entry") != refused {
		t.Fatal("a node without the user module allowed a read")
	}
}

// vfs.authorize rejects every caller but the node.
func TestNodeEvaluatorServesOnlyTheNode(t *testing.T) {
	mod := testModule(t)
	op, err := routing.NewOp(mod.OpAuthorize)
	if err != nil {
		t.Fatal(err)
	}
	q := astral.Launch(query.New(astral.GenerateIdentity(), mod.identity, vfsapi.MethodAuthorize, nil))
	_, out := io.Pipe()
	if _, err := op.RouteQuery(testContext(), q, out); err == nil {
		t.Fatal("vfs.authorize accepted a caller other than the node")
	}
}
