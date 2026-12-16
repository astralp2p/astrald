package vfs

import (
	"io"
	"testing"

	apiauth "github.com/astralp2p/astral-go/api/auth"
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

// The node's evaluator passes a read of the node's VFS to the user module, with the ObjectID of the file at the
// path, or nil for a folder; it refuses a read of another VFS and a node without the user module.
func TestNodeEvaluatorAsksTheUserModule(t *testing.T) {
	mod := testModule(t)
	vol := createVFS(t, mod, mod.identity)
	kind := addFolder(t, mod, vol, vol.RootID, "kind")
	file := addFile(t, mod, vol, kind.ID, "entry", "content")
	u := &swarmReadUser{allow: true}
	mod.User = u
	reader := astral.GenerateIdentity()
	read := func(vfsID *astral.Identity, path string) bool {
		return mod.allowsNodeVFSRead(testContext(), &vfsapi.ReadAction{Action: apiauth.NewAction(reader), VFSID: vfsID, Path: astral.String16(path)})
	}

	if !read(mod.identity, "/kind/entry") || u.path != "/kind/entry" || u.fileID == nil || !u.fileID.IsEqual(file.ObjectID) {
		t.Fatalf("a file read asked %q with %v; want the path and the file's ObjectID", u.path, u.fileID)
	}
	if !read(mod.identity, "/kind") || u.fileID != nil {
		t.Fatalf("a folder read asked with %v; want no ObjectID", u.fileID)
	}

	u.asked = 0
	if read(astral.GenerateIdentity(), "/kind/entry") || read(mod.identity, "kind") || u.asked != 0 {
		t.Fatalf("another VFS or an invalid path reached the user module %d times", u.asked)
	}

	mod.User = nil
	if read(mod.identity, "/kind/entry") {
		t.Fatal("a node without the user module allowed a read")
	}
}

// vfs.authorize rejects every caller but the node, and answers the node a refusal for an action that is not a read.
func TestNodeEvaluatorServesOnlyTheNode(t *testing.T) {
	mod := testModule(t)
	createVFS(t, mod, mod.identity)
	mod.User = &swarmReadUser{allow: true}

	op, err := routing.NewOp(mod.OpAuthorize)
	if err != nil {
		t.Fatal(err)
	}
	stranger := astral.GenerateIdentity()
	q := astral.Launch(query.New(stranger, mod.identity, vfsapi.MethodAuthorize, nil))
	_, out := io.Pipe()
	if _, err := op.RouteQuery(testContext(), q, out); err == nil {
		t.Fatal("vfs.authorize accepted a caller other than the node")
	}

	for action, want := range map[apiauth.ActionObject]string{
		&vfsapi.ReadAction{Action: apiauth.NewAction(stranger), VFSID: mod.identity, Path: "/swarmstate"}:  (&astral.Ack{}).ObjectType(),
		&vfsapi.WriteAction{Action: apiauth.NewAction(stranger), VFSID: mod.identity, Path: "/swarmstate"}: "error_message",
	} {
		c := manageOpen(t, mod.OpAuthorize, mod.identity, vfsapi.MethodAuthorize, "")
		if err := c.ch.Send(action); err != nil {
			t.Fatal(err)
		}
		obj, err := c.next(t)
		if err != nil || obj.ObjectType() != want {
			t.Fatalf("%v answered %v, %v; want %v", action.ObjectType(), obj, err, want)
		}
	}
}
