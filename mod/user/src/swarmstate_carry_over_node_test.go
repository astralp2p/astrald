package user_test

import (
	"testing"

	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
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

	n.Restart()
	store, files := swarmStoreOf(t, n), swarmFilesOf(t, n)
	for i, id := range ids {
		if !store.Has(id) {
			t.Errorf("after the start the set lacks the %v", old[i].ObjectType())
		}
		if _, err := files.Read(ctx, swarmstate.Name(*id, old[i])); err != nil {
			t.Errorf("the vfs of the set lacks the %v: %v", old[i].ObjectType(), err)
		}
	}
	if n.InSwarm(member.Subject) {
		t.Error("the expelled member is in the swarm")
	}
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
