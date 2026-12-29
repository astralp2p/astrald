package user_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// followedFiles is a follow of the SwarmState files of one node by another.
type followedFiles struct {
	t    *testing.T
	ctx  *astral.Context
	refs chan *user.SwarmStateRef
	end  chan error
}

// followFiles opens a follow of to by from, of the kinds of from and of more.
func followFiles(t *testing.T, ctx *astral.Context, from, to *nodetest.Node, more ...string) *followedFiles {
	t.Helper()
	f := &followedFiles{t: t, ctx: ctx, refs: make(chan *user.SwarmStateRef), end: make(chan error, 1)}
	mod := from.Modules().Find("user").(*usersrc.Module)
	go func() {
		// note: a loaded machine can miss the time limit of the evaluator, which
		// refuses the opening or a listing, before any ref.
		err := mod.FollowSwarmStateForTest(ctx, to.Identity(), f.refs, more...)
		for errors.Is(err, auth.ErrNotPermitted) && ctx.Err() == nil {
			err = mod.FollowSwarmStateForTest(ctx, to.Identity(), f.refs, more...)
		}
		f.end <- err
	}()
	return f
}

// next returns the next ref of the follow, nil at the end of the snapshot.
func (f *followedFiles) next() *user.SwarmStateRef {
	f.t.Helper()
	select {
	case ref := <-f.refs:
		return ref
	case err := <-f.end:
		f.t.Fatalf("the follow ended: %v", err)
	case <-f.ctx.Done():
		f.t.Fatal("the follow sent no ref")
	}
	return nil
}

// snapshot returns the IDs of the refs before the nil ref, in their order.
func (f *followedFiles) snapshot() (ids []string) {
	f.t.Helper()
	for ref := f.next(); ref != nil; ref = f.next() {
		ids = append(ids, ref.ID.String())
	}
	return ids
}

// requireLost requires the follow to end because it may miss an entry.
func (f *followedFiles) requireLost() {
	f.t.Helper()
	for {
		select {
		case <-f.refs:
		case err := <-f.end:
			if err == nil || err.Error() != usersrc.ErrSwarmWatchLostForTest.Error() {
				f.t.Fatalf("the follow ended with %v; want %v", err, usersrc.ErrSwarmWatchLostForTest)
			}
			return
		case <-f.ctx.Done():
			f.t.Fatal("the follow stayed open")
		}
	}
}

// joinedPair returns a claimed node a and a node b that joined its swarm as a
// member that is no trusted member.
func joinedPair(t *testing.T, config nodetest.Config) (a, b *nodetest.Node) {
	t.Helper()
	a = nodetest.Run(t, config)
	a.Bootstrap("")
	waitActiveContract(t, a)
	b = nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	b.AddEndpoint(a)
	joinWhileUserAnswers(t, b, a, a)
	settleJoins(t, a, b)
	return a, b
}

// TestFollowListsEntriesThenStreamsNewOnes: a member follows the files of a
// peer: a ref for each entry in the order the peer added them, the end of the
// snapshot, then a ref for each new entry. It gets no ref for a file whose name is not the ID of its content.
func TestFollowListsEntriesThenStreamsNewOnes(t *testing.T) {
	a, b := joinedPair(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	store, files := swarmStoreOf(t, a), swarmFilesOf(t, a)
	for range 5 {
		addEntry(t, ctx, store, requestOfNode(t, ctx, a))
	}
	var want []string
	for _, id := range usersrc.SwarmIDsForTest(store) {
		want = append(want, id.String())
	}
	kind := (&user.SignedContractRequest{}).ObjectType()
	plant := func(name string) {
		t.Helper()
		if _, err := files.Write(ctx, kind+"/"+name, []byte("no entry")); err != nil {
			t.Fatalf("write %v: %v", name, err)
		}
	}
	plant("note")
	plant(want[0])

	f := followFiles(t, ctx, b, a)
	if got := f.snapshot(); !slices.Equal(got, want) {
		t.Fatalf("the snapshot lists %v; want %v", got, want)
	}

	plant("note2")
	plant(want[1])
	entry := requestOfNode(t, ctx, a)
	id := addEntry(t, ctx, store, entry)
	if ref := f.next(); ref == nil || !ref.ID.IsEqual(id) || string(ref.Kind) != entry.ObjectType() {
		t.Fatalf("the live ref = %v; want %v of %v", ref, id, entry.ObjectType())
	}
}

// TestFollowEndsAtTooManyFiles: a listing ends once the peer sends more files
// than the follow may take, whatever they are named.
func TestFollowEndsAtTooManyFiles(t *testing.T) {
	a, b := joinedPair(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	const kind = "mod.test.many"
	for _, name := range []string{"one", "two", "three"} {
		if _, err := swarmFilesOf(t, a).Write(ctx, kind+"/"+name, []byte(name)); err != nil {
			t.Fatal(err)
		}
	}

	mod := b.Modules().Find("user").(*usersrc.Module)
	if err := mod.ListSwarmFolderForTest(ctx, a.Identity(), kind, 3); err != nil {
		t.Errorf("a listing of 3 files with room for 3 = %v", err)
	}
	if err := mod.ListSwarmFolderForTest(ctx, a.Identity(), kind, 2); !errors.Is(err, usersrc.ErrTooManyFilesForTest) {
		t.Errorf("a listing of 3 files with room for 2 = %v; want %v", err, usersrc.ErrTooManyFilesForTest)
	}
}

// TestFollowMissesNoEntryWrittenWhileItOpens: entries added while follows open
// are each in the snapshot or after it.
func TestFollowMissesNoEntryWrittenWhileItOpens(t *testing.T) {
	a, b := joinedPair(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	store := swarmStoreOf(t, a)

	for range 10 {
		entries := make([]*user.SignedContractRequest, 12)
		for i := range entries {
			entries[i] = requestOfNode(t, ctx, a)
		}
		followCtx, end := ctx.WithCancel()
		f := followFiles(t, followCtx, b, a)

		added := make(chan string, len(entries))
		go func() {
			for _, entry := range entries {
				id, err := store.Add(ctx, entry)
				if err != nil {
					t.Errorf("Add: %v", err)
					id = &astral.ObjectID{}
				}
				added <- id.String()
			}
		}()
		seen := map[string]bool{}
		for range entries {
			for id := <-added; !seen[id]; {
				if ref := f.next(); ref != nil {
					seen[ref.ID.String()] = true
				}
			}
		}
		end()
	}
}

// TestFollowEndsWhenItMayMissAnEntry: a follow of a peer that lacks a kind
// folder opens, and ends once the peer has the folder; it also ends once a
// watched folder is removed.
func TestFollowEndsWhenItMayMissAnEntry(t *testing.T) {
	a, b := joinedPair(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	const lacking = "mod.test.lacking"
	f := followFiles(t, ctx, b, a, lacking)
	f.snapshot()
	ch, err := core.NewClientAs(a.Node, a.Identity()).QueryChannel(ctx, vfs.MethodMkdir,
		query.Args{"path": user.SwarmStateDir + "/" + lacking})
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	f.requireLost()

	f = followFiles(t, ctx, b, a)
	f.snapshot()
	removeOutside(t, a, user.SwarmStateDir+"/"+(&user.SignedContractRequest{}).ObjectType())
	f.requireLost()

	nodetest.WaitFor(t, "a has every folder again", func() bool {
		_, err := swarmFilesOf(t, a).List(ctx)
		return err == nil && followOpens(ctx, b, a)
	})
	f = followFiles(t, ctx, b, a)
	f.snapshot()
	removeOutside(t, a, user.SwarmStateDir)
	f.requireLost()
}

// TestFollowEndsAfterAnOverflow: the removal of /swarmstate raises more events
// than the queue of the follow holds, so an overflow takes the place of the
// removals of the watched folders.
func TestFollowEndsAfterAnOverflow(t *testing.T) {
	a, b := joinedPair(t, nodetest.Config{"user": "", "apphost": "", "vfs": "watch_queue_limit: 16\n"})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	f := followFiles(t, ctx, b, a)
	f.snapshot()
	removeOutside(t, a, user.SwarmStateDir)
	f.requireLost()
}

// followOpens reports whether a follow of to by from reaches the end of its
// snapshot.
func followOpens(ctx *astral.Context, from, to *nodetest.Node) bool {
	ctx, cancel := ctx.WithCancel()
	defer cancel()
	refs, end := make(chan *user.SwarmStateRef), make(chan struct{})
	mod := from.Modules().Find("user").(*usersrc.Module)
	go func() {
		defer close(end)
		mod.FollowSwarmStateForTest(ctx, to.Identity(), refs)
	}()
	for {
		select {
		case ref := <-refs:
			if ref == nil {
				return true
			}
		case <-end:
			return false
		}
	}
}

// TestMemberSyncsAgainAfterPeerLostItsFolders: a member that follows a peer
// gets the entries added after the removal of /swarmstate on the peer.
func TestMemberSyncsAgainAfterPeerLostItsFolders(t *testing.T) {
	a, b := joinedPair(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	id := addEntry(t, ctx, swarmStoreOf(t, a), requestOfNode(t, ctx, a))
	requireSoon(t, "the member holds the entry", func() bool { return swarmStoreOf(t, b).Has(id) })

	removeOutside(t, a, user.SwarmStateDir)
	entry := requestOfNode(t, ctx, a)
	id = addEntry(t, ctx, swarmStoreOf(t, a), entry)
	requireSoon(t, "the member holds the entry added after the removal", func() bool { return swarmStoreOf(t, b).Has(id) })
	if _, err := swarmFilesOf(t, b).Read(ctx, swarmstate.Name(*id, entry)); err != nil {
		t.Errorf("the member has no file of the entry: %v", err)
	}
}
