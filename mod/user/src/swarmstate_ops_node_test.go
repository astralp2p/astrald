package user_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/api/vfs"
	vfsClient "github.com/astralp2p/astral-go/api/vfs/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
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

// TestMemberSyncsFromPeerThatServesNoWatch: a member gets the entries of a peer
// whose own watch holds the one vfs.watch its VFS allows, so the sync opens no
// vfs.watch on the peer.
func TestMemberSyncsFromPeerThatServesNoWatch(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": "", "vfs": "watch_instance_limit: 1\n"})
	claim := a.Bootstrap("")
	b := runClaimed(t, string(claim.Mnemonic))
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	before := addEntry(t, ctx, swarmStoreOf(t, a), requestOfNode(t, ctx, a))
	admitMember(t, a, b)
	store := swarmStoreOf(t, b)
	requireSoon(t, "the member holds the entry added before the link", func() bool { return store.Has(before) })
	if got := watchAnswers(t, ctx, b, b.Identity(), a, user.SwarmStateVFS, "/"); len(got) != 1 || got[0] == "" {
		t.Fatalf("vfs.watch of the peer = %q; want refused", got)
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
	b = nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	b.AddEndpoint(a)
	joinWhileUserAnswers(t, b, a, a)
	settleJoins(t, a, b)
	return a, b
}

// TestMemberReadsSwarmStateOverRealLink: a member that holds no other read
// right on the VFSes of a reads each entry file of a with vfs.read and
// lists and watches its VFS swarmstate, through the evaluator of the node. It
// is refused a file whose content is not the entry its name names, and the
// default VFS.
func TestMemberReadsSwarmStateOverRealLink(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	waitActiveContract(t, a)
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	b.AddEndpoint(a)
	joinWhileUserAnswers(t, b, a, a)
	settleJoins(t, a, b)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	store := swarmStoreOf(t, a)

	refs, errp := clientTo(b, a).FollowSwarmState(ctx, false)
	n := 0
	for ref := range refs {
		data, err := filesClientTo(b, a).Read(ctx, a.Identity(), ref.Path(), 0, 0)
		if err != nil {
			t.Fatalf("read %v: %v", ref.Path(), err)
		}
		if id, err := astral.Resolve(bytes.NewReader(data)); err != nil || !id.IsEqual(ref.ID) {
			t.Fatalf("read %v = content %v; want the entry", ref.Path(), id)
		}
		n++
	}
	if *errp != nil || n == 0 || n != len(usersrc.SwarmIDsForTest(store)) {
		t.Fatalf("read %d entries, follow ended with %v; want every entry of a", n, *errp)
	}

	folder := "/" + (&auth.SignedContract{}).ObjectType()
	for _, path := range []string{"/", folder} {
		if got := vfsAnswer(t, ctx, b, a, vfs.MethodLs, user.SwarmStateVFS, path); got != "" {
			t.Errorf("list %v = %v; want its entries", path, got)
		}
		if got := vfsAnswer(t, ctx, b, a, vfs.MethodLs, vfs.DefaultName, path); got != vfs.ErrNotPermitted.Error() {
			t.Errorf("list %v of the default VFS = %q; want %q", path, got, vfs.ErrNotPermitted)
		}
	}

	refused := vfs.ErrNotPermitted.Error()
	if got := watchAnswers(t, ctx, b, b.Identity(), a, user.SwarmStateVFS, ""); !slices.Equal(got, []string{refused}) {
		t.Errorf("vfs.watch without a path = %q; want refused", got)
	}
	if got := watchAnswers(t, ctx, b, b.Identity(), a, vfs.DefaultName, "/"); !slices.Equal(got, []string{refused}) {
		t.Errorf("vfs.watch of the default VFS = %q; want refused", got)
	}
	noEntry := folder + "/no-entry"
	want := []string{"", "", "", refused}
	if got := watchAnswers(t, ctx, b, b.Identity(), a, user.SwarmStateVFS, "/", "/", folder, noEntry); !slices.Equal(got, want) {
		t.Errorf("vfs.watch of /, then a watch on /, %v and %v = %q; want %q", folder, noEntry, got, want)
	}

	entry := membershipFrom(t, ctx, a, claim.Identity)
	data, err := astral.EncodeBytes(entry, astral.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	other := usersrc.SwarmIDsForTest(store)[0]
	misnamed := entry.ObjectType() + "/" + other.String()
	if _, err := swarmFilesOf(t, a).Write(ctx, misnamed, data); err != nil {
		t.Fatalf("write %v: %v", misnamed, err)
	}
	if got, err := filesClientTo(b, a).Read(ctx, a.Identity(), "/"+misnamed, 0, 0); err == nil {
		t.Errorf("read the misnamed file = %d bytes; want refused", len(got))
	}
}

// TestExpelledNodeOpensNoWatch: a member that is expelled is refused vfs.watch of the VFS swarmstate, which it
// could open before.
// note: the query starts on a under the identity of b, because the expulsion closes the links of b.
func TestExpelledNodeOpensNoWatch(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b := runClaimed(t, string(claim.Mnemonic))
	admitMember(t, a, b)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	if got := watchAnswers(t, ctx, a, b.Identity(), a, user.SwarmStateVFS, "/"); !slices.Equal(got, []string{""}) {
		t.Fatalf("vfs.watch by a member = %q; want open", got)
	}
	addEntry(t, ctx, swarmStoreOf(t, a), expulsionOf(t, ctx, a, claim.Identity, b.Identity()))
	if got := watchAnswers(t, ctx, a, b.Identity(), a, user.SwarmStateVFS, "/"); !slices.Equal(got, []string{vfs.ErrNotPermitted.Error()}) {
		t.Errorf("vfs.watch by an expelled node = %q; want refused", got)
	}
}

// watchAnswers opens vfs.watch for path on the VFS of to named name, from the node from as caller, and adds a watch on
// each folder. It returns the error of each answer, or "" for an ack or a descriptor, up to a refused opening.
func watchAnswers(t *testing.T, ctx *astral.Context, from *nodetest.Node, caller *astral.Identity, to *nodetest.Node, name, path string, folders ...string) []string {
	t.Helper()
	ch, err := core.NewClientAs(from.Node, caller).WithTarget(to.Identity()).QueryChannel(ctx, vfs.MethodWatch,
		query.Args{"vfs": to.Identity().String(), "name": name, "path": path})
	if err != nil {
		t.Fatalf("%v: %v", vfs.MethodWatch, err)
	}
	defer ch.Close()

	var answers []string
	answer := func() bool {
		err := ch.Switch(
			channel.ExpectAck,
			func(*vfs.WatchDescriptor) error { return channel.ErrBreak },
			channel.PassErrors,
			channel.FailOnEOF(),
			channel.WithContext(ctx),
		)
		if err != nil {
			answers = append(answers, err.Error())
			return false
		}
		answers = append(answers, "")
		return true
	}
	if !answer() {
		return answers
	}
	for _, folder := range folders {
		if err := ch.Send(&vfs.AddWatch{Path: astral.String16(folder), Mask: vfs.InCloseWrite}); err != nil {
			t.Fatalf("add_watch %v: %v", folder, err)
		}
		answer()
	}
	return answers
}

// vfsAnswer runs the vfs op method on path of the VFS of to named name as the
// node from, and returns the error it answers first, or "" for an entry.
func vfsAnswer(t *testing.T, ctx *astral.Context, from, to *nodetest.Node, method, name, path string) string {
	t.Helper()
	ch, err := core.NewClientAs(from.Node, from.Identity()).WithTarget(to.Identity()).QueryChannel(ctx, method,
		query.Args{"vfs": to.Identity().String(), "name": name, "path": path})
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

	if got := watchAnswers(t, ctx, from, from.Identity(), to, user.SwarmStateVFS, "/"); !slices.Equal(got, []string{vfs.ErrNotPermitted.Error()}) {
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
