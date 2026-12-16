package user_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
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

// TestMemberReadsSwarmStateOverRealLink: a member that holds no other read
// right on the node VFS of a reads each entry file of a with vfs.read and
// lists /swarmstate, through the evaluator of that VFS. It is refused a file
// whose content is not the entry its name names, and every path outside
// /swarmstate.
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
		data, err := filesClientTo(b, a).Read(ctx, a.Identity(), ref.Path(), 0)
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

	if got := vfsAnswer(t, ctx, b, a, vfsapi.MethodLs, user.SwarmStateDir); got != "" {
		t.Errorf("list %v = %v; want the kind folders", user.SwarmStateDir, got)
	}
	if got := vfsAnswer(t, ctx, b, a, vfsapi.MethodStat, "/"); got != vfsapi.ErrNotPermitted.Error() {
		t.Errorf("stat / = %q; want %q", got, vfsapi.ErrNotPermitted)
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
	if got, err := filesClientTo(b, a).Read(ctx, a.Identity(), user.SwarmStateDir+"/"+misnamed, 0); err == nil {
		t.Errorf("read the misnamed file = %d bytes; want refused", len(got))
	}
}

// vfsAnswer runs the vfs op method on path of the node VFS of to as the node
// from, and returns the error it answers first, or "" for an entry.
func vfsAnswer(t *testing.T, ctx *astral.Context, from, to *nodetest.Node, method, path string) string {
	t.Helper()
	ch, err := core.NewClientAs(from.Node, from.Identity()).WithTarget(to.Identity()).QueryChannel(ctx, method,
		query.Args{"vfs": to.Identity().String(), "path": path})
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
// from, over a real link.
func filesClientTo(from, to *nodetest.Node) *vfsClient.Client {
	return vfsClient.New(to.Identity(), core.NewClientAs(from.Node, from.Identity()))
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
// from both user.follow_swarm_state and vfs.read of every entry file it
// holds, over a link between the two.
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

	store := swarmStoreOf(t, to)
	for _, id := range usersrc.SwarmIDsForTest(store) {
		entry, _ := store.Get(id)
		path := (&user.SwarmStateRef{ID: id, Kind: astral.String8(entry.ObjectType())}).Path()
		if data, err := filesClientTo(from, to).Read(ctx, to.Identity(), path, 0); err == nil {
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
