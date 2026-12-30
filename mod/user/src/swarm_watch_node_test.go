package user_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// outsideLimit bounds the time from a change outside the store to its effect.
const outsideLimit = 5 * time.Second

// quietWait outlasts the rescans and the reopen of the watch that an earlier
// change started.
//
// why: such a rescan finds the next change too, so a dead watch would pass.
const quietWait = 4 * time.Second

// TestFilesChangedOutsideStoreReachIt: a node indexes an entry file written
// outside its store and writes back a removed one, also after the removal of
// every kind folder.
func TestFilesChangedOutsideStoreReachIt(t *testing.T) {
	n := runClaimed(t, "")
	requireOutsideChangesReachStore(t, n)

	removeFolders(t, n)
	requireOutsideChangesReachStore(t, n)
}

// TestWatchReopensAfterOverflow: the removal of a kind folder raises more events
// than the queue of the watch holds, so the node receives IN_Q_OVERFLOW in
// place of the removal of the folder.
func TestWatchReopensAfterOverflow(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "", "vfs": "watch_queue_limit: 24\n"})
	n.Bootstrap("")
	waitActiveContract(t, n)
	requireOutsideChangesReachStore(t, n)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	folder := addRequests(t, ctx, n, 25)
	time.Sleep(quietWait)

	removeOutside(t, n, folder)
	requireOutsideChangesReachStore(t, n)
}

// TestFileWrittenBeforeItsAnchorIsAdmitted: an entry file written before the
// entry it rests on is admitted once that entry arrives through the store.
func TestFileWrittenBeforeItsAnchorIsAdmitted(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := n.Bootstrap("")
	waitActiveContract(t, n)
	member := runClaimed(t, string(claim.Mnemonic))
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	store := swarmStoreOf(t, n)

	early := writeOutside(t, ctx, n, requestOfNode(t, ctx, member))
	time.Sleep(2 * time.Second)
	if store.Has(early) {
		t.Fatal("a request of a node that is no member was admitted")
	}

	addEntry(t, ctx, store, activeContractOf(member))
	requireSoon(t, "the request is admitted after its anchor", func() bool { return store.Has(early) })
}

// TestWatchReportsOnceEveryFolderIsWatched: a new watch reports without a
// change, so the changes made before it opened are found.
func TestWatchReportsOnceEveryFolderIsWatched(t *testing.T) {
	n := runClaimed(t, "")
	time.Sleep(quietWait)
	ctx, cancel := astral.NewContext(nil).WithCancel()
	defer cancel()

	reported := make(chan struct{}, 8)
	go n.Modules().Find("user").(*usersrc.Module).WatchSwarmFilesForTest(ctx, func() { reported <- struct{}{} })
	select {
	case <-reported:
	case <-time.After(outsideLimit):
		t.Fatal("a new watch reported nothing")
	}
}

// requireOutsideChangesReachStore writes a new entry file outside the store of
// n, then removes it, and requires each effect within outsideLimit.
func requireOutsideChangesReachStore(t *testing.T, n *nodetest.Node) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	store, files := swarmStoreOf(t, n), swarmFilesOf(t, n)

	entry := requestOfNode(t, ctx, n)
	time.Sleep(quietWait)
	id := writeOutside(t, ctx, n, entry)
	requireSoon(t, "a file written outside the store is indexed", func() bool { return store.Has(id) })

	name := swarmstate.Name(*id, entry)
	time.Sleep(quietWait)
	removeOutside(t, n, "/"+name)
	requireSoon(t, "a removed file is written back", func() bool {
		_, err := files.Read(ctx, name)
		return err == nil
	})
}

// addRequests adds count requests to the set of n and returns their kind folder.
func addRequests(t *testing.T, ctx *astral.Context, n *nodetest.Node, count int) string {
	t.Helper()
	for range count {
		addEntry(t, ctx, swarmStoreOf(t, n), requestOfNode(t, ctx, n))
	}
	return "/" + (&user.SignedContractRequest{}).ObjectType()
}

// removeFolders removes every folder of the VFS of n that holds its set.
func removeFolders(t *testing.T, n *nodetest.Node) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	folders, err := filesClientTo(n, n).Ls(ctx, n.Identity(), "/")
	if err != nil || len(folders) == 0 {
		t.Fatalf("list the folders of the set = %v, %v", folders, err)
	}
	for _, folder := range folders {
		removeOutside(t, n, "/"+string(folder.Name))
	}
}

// removeOutside removes the entry at path from the VFS of n that holds its set,
// as a root caller can.
func removeOutside(t *testing.T, n *nodetest.Node, path string) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	if err := filesClientTo(n, n).Remove(ctx, n.Identity(), path, true); err != nil {
		t.Fatalf("remove %v: %v", path, err)
	}
}

// requireSoon waits for cond and requires it within outsideLimit.
func requireSoon(t *testing.T, what string, cond func() bool) {
	t.Helper()
	took := nodetest.WaitFor(t, what, cond)
	if took > outsideLimit {
		t.Errorf("%v: after %v; want within %v", what, took, outsideLimit)
	}
	t.Logf("%v: after %v", what, took)
}
