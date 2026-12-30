package user_test

import (
	"slices"
	"strings"
	"testing"

	objectsapi "github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core/nodetest"
	objectsmod "github.com/astralp2p/astrald/mod/objects"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestNewNodeKeepsItsSetOutOfTheDefaultVFS: a new node writes its set to the VFS
// swarmstate, and nothing to its default VFS.
func TestNewNodeKeepsItsSetOutOfTheDefaultVFS(t *testing.T) {
	n := runClaimed(t, "")
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	if names, err := swarmFilesOf(t, n).List(ctx); err != nil || len(names) == 0 {
		t.Errorf("the vfs of the set holds %v, %v; want the active contract", names, err)
	}
	entries, err := filesClientTo(n, n).WithName(vfs.DefaultName).Ls(ctx, n.Identity(), "/")
	if err != nil || len(entries) != 0 {
		t.Errorf("the default vfs holds %v, %v; want nothing", entries, err)
	}
}

// TestNodeWithoutPeersKeepsTheEntriesOfTheOldFolder: a node with no peer holds,
// after a start, each entry in the folder that held the set before, an expulsion
// among them, and enforces the expulsion.
func TestNodeWithoutPeersKeepsTheEntriesOfTheOldFolder(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := n.Bootstrap("")
	waitActiveContract(t, n)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	member := membershipFrom(t, ctx, n, claim.Identity)
	old := []astral.Object{member, requestOfNode(t, ctx, n), expulsionOf(t, ctx, n, claim.Identity, member.Subject)}
	var ids []*astral.ObjectID
	for _, entry := range old {
		ids = append(ids, writeOld(t, ctx, n, entry))
	}

	// why no room at first: the entries must not wait for their copies.
	setInodeLimit(t, ctx, n, 1)
	n.Restart()
	store, files := swarmStoreOf(t, n), swarmFilesOf(t, n)
	waitActiveContract(t, n)
	for i, id := range ids {
		if !store.Has(id) {
			t.Errorf("after the start the set lacks the %v", old[i].ObjectType())
		}
	}
	if n.InSwarm(member.Subject) {
		t.Error("the expelled member is in the swarm")
	}

	setInodeLimit(t, ctx, n, 0)
	for i, id := range ids {
		nodetest.WaitFor(t, "the file of the "+old[i].ObjectType(), func() bool {
			_, err := files.Read(ctx, swarmstate.Name(*id, old[i]))
			return err == nil
		})
	}
}

// TestOldExpulsionReadableLateGetsItsFile: an expulsion whose old file cannot be
// read at the start is enforced once it can be, and its file is written, so the
// peers get it too.
func TestOldExpulsionReadableLateGetsItsFile(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := n.Bootstrap("")
	waitActiveContract(t, n)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	member := membershipFrom(t, ctx, n, claim.Identity)
	memberID := writeOld(t, ctx, n, member)
	ban := expulsionOf(t, ctx, n, claim.Identity, member.Subject)
	id := writeOld(t, ctx, n, ban)
	objects := func() objectsmod.Module { return n.Modules().Find("objects").(objectsmod.Module) }
	if err := objects().GetRepository(objectsapi.RepoLocal).Delete(ctx, id); err != nil {
		t.Fatal(err)
	}

	n.Restart()
	waitActiveContract(t, n)
	if swarmStoreOf(t, n).Has(id) {
		t.Fatal("the set holds an expulsion whose content is gone")
	}
	hasFile := func(id *astral.ObjectID, entry astral.Object) func() bool {
		return func() bool {
			names, err := swarmFilesOf(t, n).List(ctx)
			return err == nil && slices.Contains(names, swarmstate.Name(*id, entry))
		}
	}
	// why: the write of any other file brings a rescan too.
	nodetest.WaitFor(t, "the file of the membership", hasFile(memberID, member))
	if _, err := objects().Store(ctx, objects().WriteDefault(), ban); err != nil {
		t.Fatal(err)
	}
	nodetest.WaitFor(t, "the member is out of the swarm", func() bool { return !n.InSwarm(member.Subject) })
	nodetest.WaitFor(t, "the file of the expulsion", hasFile(id, ban))
}

// setInodeLimit sets the inode limit of n; 0 is no limit.
func setInodeLimit(t *testing.T, ctx *astral.Context, n *nodetest.Node, limit uint64) {
	t.Helper()
	ch, err := clientOn(n, n, n.Identity()).QueryChannel(ctx, vfs.MethodSetQuota, query.Args{"vfs": n.Identity(), "inodes": limit})
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	if err = ch.Switch(channel.ExpectAck, channel.PassErrors, channel.WithContext(ctx)); err != nil {
		t.Fatalf("set the inode limit: %v", err)
	}
}

// TestFilesInPlaceOfOldFoldersHideNoEntry: a file in place of one old kind folder
// does not hide the entries of the others, and one in place of the old folder
// does not keep the node from loading its set.
func TestFilesInPlaceOfOldFoldersHideNoEntry(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := n.Bootstrap("")
	waitActiveContract(t, n)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	ban := expulsionOf(t, ctx, n, claim.Identity, astral.GenerateIdentity())
	id := writeOld(t, ctx, n, ban)
	old := n.Modules().Find("user").(*usersrc.Module).OldSwarmFilesForTest()
	for _, kind := range swarmstate.UserKinds().Names() {
		if kind != ban.ObjectType() {
			if _, err := old.Write(ctx, kind, []byte("a file")); err != nil {
				t.Fatal(err)
			}
		}
	}
	n.Restart()
	waitActiveContract(t, n)
	if !swarmStoreOf(t, n).Has(id) {
		t.Error("the set lacks the expulsion of the old folder")
	}

	files := filesClientTo(n, n).WithName(vfs.DefaultName)
	if err := files.Remove(ctx, n.Identity(), "/swarmstate", true); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Write(ctx, n.Identity(), "/swarmstate", strings.NewReader("a file")); err != nil {
		t.Fatal(err)
	}
	n.Restart()
	waitActiveContract(t, n)
}

// TestNodeRefusesAForgedEntryOfTheOldFolder: an entry file in the old folder is
// checked as any other, so one whose signature is wrong stays out of the set.
func TestNodeRefusesAForgedEntryOfTheOldFolder(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := n.Bootstrap("")
	waitActiveContract(t, n)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	forged := expulsionOf(t, ctx, n, claim.Identity, astral.GenerateIdentity())
	forged.Subject = astral.GenerateIdentity()
	id := writeOld(t, ctx, n, forged)

	n.Restart()
	if swarmStoreOf(t, n).Has(id) {
		t.Error("the set holds an expulsion with a wrong signature")
	}
}

// writeOld writes obj to the folder that held the set of n before, and returns
// its ID. The set of n lacks it until the next start.
func writeOld(t *testing.T, ctx *astral.Context, n *nodetest.Node, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatal(err)
	}
	data, err := astral.EncodeBytes(obj, astral.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	old := n.Modules().Find("user").(*usersrc.Module).OldSwarmFilesForTest()
	written, err := old.Write(ctx, swarmstate.Name(*id, obj), data)
	if err != nil || !written.IsEqual(id) {
		t.Fatalf("write %v to the old folder = %v, %v", id, written, err)
	}
	return id
}
