package user_test

import (
	"errors"
	"path"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/api/vfs"
	vfsClient "github.com/astralp2p/astral-go/api/vfs/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
)

// note: these tests run whole nodes in one process (core/nodetest). The caller
// dials the serving node at the tcp endpoint AddEndpoint gives it, so each op
// answers over a real link, as it answers a syncing peer.

func TestFollowOverRealLinkStreamsAdmittedThenEos(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b := runClaimed(t, string(claim.Mnemonic))
	admitMember(t, a, b)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	store := swarmStoreOf(t, a)
	want := sortedIDs(store)

	refs, errp := clientTo(b, a).FollowSwarmState(ctx, true)

	var got []string
	eos := false
	for ref := range refs {
		if ref == nil {
			eos = true
			break
		}
		got = append(got, ref.ID.String())
	}
	if !eos {
		t.Fatalf("the stream ended before eos: %v", *errp)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("IDs before eos = %v; want %v", got, want)
	}
	if !b.IsLinked(a.Identity()) {
		t.Fatal("b follows a without a link to it")
	}

	added, err := store.Add(ctx, membershipFrom(t, ctx, a, claim.Identity))
	if err != nil {
		t.Fatalf("Add a membership: %v", err)
	}
	if ref, ok := <-refs; !ok || !ref.ID.IsEqual(added) {
		t.Fatalf("the live ref = %v (open %v); want %v", ref, ok, added)
	}
}

// TestMemberReadsEveryEntryOverRealLink: a member that is no trusted member
// reads each entry a lists with user.read_swarm_state_entry, one at a time and
// in a batch.
func TestMemberReadsEveryEntryOverRealLink(t *testing.T) {
	a, b := joinedPair(t)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := clientTo(b, a)
	ids := usersrc.SwarmIDsForTest(swarmStoreOf(t, a))

	requireEntry := func(id *astral.ObjectID, entry astral.Object, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("read %v: %v", id, err)
		}
		if got, err := astral.ResolveObjectID(entry); err != nil || !got.IsEqual(id) {
			t.Fatalf("read %v = %v, %v; want the entry", id, got, err)
		}
	}
	for _, id := range ids {
		entry, err := client.ReadSwarmStateEntry(ctx, id)
		requireEntry(id, entry, err)
	}
	n := 0
	err := client.ReadSwarmStateEntries(ctx, ids, func(entry astral.Object, err error) {
		requireEntry(ids[n], entry, err)
		n++
	})
	if err != nil || n != len(ids) || n == 0 {
		t.Fatalf("the batch answered %v of %v entries and ended with %v", n, len(ids), err)
	}
}

// TestMemberSyncsFromPeerThatRefusesItsWatch: a member gets the entries of a
// peer that refuses it vfs.watch, so the sync opens none.
func TestMemberSyncsFromPeerThatRefusesItsWatch(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.Bootstrap("")
	waitActiveContract(t, a)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	before := addEntry(t, ctx, swarmStoreOf(t, a), requestOfNode(t, ctx, a))
	b := joinMember(t, a)
	store := swarmStoreOf(t, b)
	requireSoon(t, "the member holds the entry added before the link", func() bool { return store.Has(before) })
	if got := vfsAnswer(t, ctx, b, a, vfs.MethodWatch, "/"); got != vfs.ErrNotPermitted.Error() {
		t.Fatalf("vfs.watch of the peer = %q; want %q", got, vfs.ErrNotPermitted)
	}

	after := addEntry(t, ctx, swarmStoreOf(t, a), requestOfNode(t, ctx, a))
	requireSoon(t, "the member holds the entry added while it follows", func() bool { return store.Has(after) })
}

// joinedPair returns a claimed node a and a node b that joined its swarm as a
// member that is no trusted member.
func joinedPair(t *testing.T) (a, b *nodetest.Node) {
	t.Helper()
	a = nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.Bootstrap("")
	waitActiveContract(t, a)
	return a, joinMember(t, a)
}

// joinMember returns a node that joined the swarm of the claimed node a as a
// member that is no trusted member.
func joinMember(t *testing.T, a *nodetest.Node) *nodetest.Node {
	t.Helper()
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	b.AddEndpoint(a)
	joinWhileUserAnswers(t, b, a, a)
	settleJoins(t, a, b)
	return b
}

// TestMemberIsRefusedTheSwarmStateVFS: a member that is no trusted member is
// refused vfs.ls, vfs.stat, vfs.read and vfs.watch of the VFS swarmstate of a,
// on the root, a kind folder and an entry file that a itself reads.
func TestMemberIsRefusedTheSwarmStateVFS(t *testing.T) {
	a, b := joinedPair(t)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	store := swarmStoreOf(t, a)
	id := usersrc.SwarmIDsForTest(store)[0]
	entry, _ := store.Get(id)
	file := (&user.SwarmStateRef{ID: id, Kind: astral.String8(entry.ObjectType())}).Path()

	for _, p := range []string{"/", path.Dir(file), file} {
		if got := vfsAnswer(t, ctx, a, a, vfs.MethodStat, p); got != "" {
			t.Fatalf("%v of %v by the node itself = %q; want the entry", vfs.MethodStat, p, got)
		}
		for _, method := range []string{vfs.MethodLs, vfs.MethodStat, vfs.MethodWatch} {
			if got := vfsAnswer(t, ctx, b, a, method, p); got != vfs.ErrNotPermitted.Error() {
				t.Errorf("%v of %v by the member = %q; want %q", method, p, got, vfs.ErrNotPermitted)
			}
		}
	}
	if data, err := filesClientTo(b, a).Read(ctx, a.Identity(), file, 0, 0); err == nil {
		t.Errorf("vfs.read of %v by the member = %d bytes; want refused", file, len(data))
	}
}

// vfsAnswer runs the vfs op method on path of the VFS swarmstate of to as the
// node from, and returns the error it answers first, or "" for any other answer.
func vfsAnswer(t *testing.T, ctx *astral.Context, from, to *nodetest.Node, method, path string) string {
	t.Helper()
	ch, err := core.NewClientAs(from.Node, from.Identity()).WithTarget(to.Identity()).QueryChannel(ctx, method,
		query.Args{"vfs": to.Identity().String(), "name": user.SwarmStateVFS, "path": path})
	if err != nil {
		t.Fatalf("%v %v: %v", method, path, err)
	}
	defer ch.Close()
	obj, err := ch.Receive()
	if err != nil {
		t.Fatalf("%v %v: %v", method, path, err)
	}
	if e, ok := obj.(astral.Error); ok {
		return e.Error()
	}
	return ""
}

// filesClientTo returns a vfs client that queries the node to as the node
// from, over a real link, about its VFS that holds SwarmState.
func filesClientTo(from, to *nodetest.Node) *vfsClient.Client {
	return vfsClient.New(to.Identity(), core.NewClientAs(from.Node, from.Identity())).WithName(user.SwarmStateVFS)
}

func TestNonMemberRefusedByBothOpsOverRealLink(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	a.Bootstrap("")
	waitActiveContract(t, a)
	outsider := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	outsider.AddEndpoint(a)

	requireSwarmOpsRefused(t, outsider, a)
}

// requireSwarmOpsRefused fails the test unless the node to refuses the node
// from user.follow_swarm_state, from vfs.watch of the VFS swarmstate, and from
// user.read_swarm_state_entry and vfs.read of every entry it holds, over a link
// between the two.
func requireSwarmOpsRefused(t *testing.T, from, to *nodetest.Node) {
	t.Helper()

	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := clientTo(from, to)

	ids, errp := client.FollowSwarmState(ctx, false)
	for id := range ids {
		t.Errorf("follow on %v sent %v", to.Identity(), id)
	}
	if !errors.Is(*errp, auth.ErrNotPermitted) {
		t.Errorf("follow on %v = %v; want %v", to.Identity(), *errp, auth.ErrNotPermitted)
	}

	if got := vfsAnswer(t, ctx, from, to, vfs.MethodWatch, "/"); got != vfs.ErrNotPermitted.Error() {
		t.Errorf("vfs.watch of %v on %v = %q; want refused", user.SwarmStateVFS, to.Identity(), got)
	}

	store := swarmStoreOf(t, to)
	for _, id := range usersrc.SwarmIDsForTest(store) {
		if got, err := client.ReadSwarmStateEntry(ctx, id); !errors.Is(err, auth.ErrNotPermitted) {
			t.Errorf("read entry %v on %v = %v, %v; want %v", id, to.Identity(), got, err, auth.ErrNotPermitted)
		}
		entry, _ := store.Get(id)
		path := (&user.SwarmStateRef{ID: id, Kind: astral.String8(entry.ObjectType())}).Path()
		if data, err := filesClientTo(from, to).Read(ctx, to.Identity(), path, 0, 0); err == nil {
			t.Errorf("read %v on %v = %d bytes; want refused", path, to.Identity(), len(data))
		}
	}
	if !from.IsLinked(to.Identity()) {
		t.Errorf("%v was refused without a link to %v", from.Identity(), to.Identity())
	}
}

// clientTo returns a user client that queries the node to as the node from.
// The query goes out through the router of from, so it travels a real link.
func clientTo(from, to *nodetest.Node) *userClient.Client {
	return userClient.New(to.Identity(), core.NewClientAs(from.Node, from.Identity()))
}

// waitActiveContract waits until the SwarmState of the claimed node n holds
// its active contract.
//
// why by ID: the set only grows, and entries added or synced before the
// active contract must not hide it.
func waitActiveContract(t *testing.T, n *nodetest.Node) {
	t.Helper()

	store := swarmStoreOf(t, n)
	id, err := astral.ResolveObjectID(activeContractOf(n))
	if err != nil {
		t.Fatalf("the active contract of %v: %v", n.Identity(), err)
	}
	nodetest.WaitFor(t, "the active contract in the swarm state", func() bool { return store.Has(id) })
}
