package user_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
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
	b := runMember(t, a, string(claim.Mnemonic))
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	store := swarmStoreOf(t, a)
	want := sortedIDs(store)

	ids, errp := clientTo(b, a).FollowSwarmState(ctx, true)

	var got []string
	eos := false
	for id := range ids {
		if id == nil {
			eos = true
			break
		}
		got = append(got, id.String())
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
	if id, ok := <-ids; !ok || !id.IsEqual(added) {
		t.Fatalf("the live ID = %v (open %v); want %v", id, ok, added)
	}
}

func TestReadEntryBatchOverRealLink(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b := runMember(t, a, string(claim.Mnemonic))
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	store := swarmStoreOf(t, a)
	if _, err := store.Add(ctx, membershipFrom(t, ctx, a, claim.Identity)); err != nil {
		t.Fatalf("Add a membership: %v", err)
	}
	unknown, err := astral.ResolveObjectID(astral.NewString8("not an entry"))
	if err != nil {
		t.Fatal(err)
	}

	known := store.IDs()
	ids := append(slices.Clone(known), unknown)
	var want []string
	for _, id := range known {
		want = append(want, id.String())
	}
	want = append(want, usersrc.ErrEntryNotFound.Error())

	var got []string
	err = clientTo(b, a).ReadSwarmStateEntries(ctx, ids, func(entry astral.Object, err error) {
		if err != nil {
			got = append(got, err.Error())
			return
		}
		id, err := astral.ResolveObjectID(entry)
		if err != nil {
			t.Errorf("resolve the ID of a %v: %v", entry.ObjectType(), err)
			return
		}
		got = append(got, id.String())
	})
	if err != nil {
		t.Fatalf("read the entries: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("answers = %v; want %v", got, want)
	}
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
// from both user.follow_swarm_state and user.read_swarm_state_entry of every
// entry it holds, over a link between the two.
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

	err := client.ReadSwarmStateEntries(ctx, swarmStoreOf(t, to).IDs(), func(entry astral.Object, _ error) {
		if entry != nil {
			t.Errorf("read on %v sent a %v", to.Identity(), entry.ObjectType())
		}
	})
	if !errors.Is(err, auth.ErrNotPermitted) {
		t.Errorf("read on %v = %v; want %v", to.Identity(), err, auth.ErrNotPermitted)
	}
	if !from.IsLinked(to.Identity()) {
		t.Errorf("%v was refused without a link to %v", from.Identity(), to.Identity())
	}
}

// runMember runs a node claimed with the words of the user of a, adds its
// active contract to the SwarmState of a, and gives it the tcp endpoint of a.
//
// why the add: a holds the contract of a sibling only after a sync, and the
// add puts it in the set of a at once, as a sync of SwarmState would; a then
// answers the node as a member.
func runMember(t *testing.T, a *nodetest.Node, words string) *nodetest.Node {
	t.Helper()

	store := swarmStoreOf(t, a)
	waitActiveContract(t, a)

	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	n.Bootstrap(words)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	if _, err := store.Add(ctx, n.Modules().Find("user").(*usersrc.Module).ActiveContract()); err != nil {
		t.Fatalf("add the active contract of %v: %v", n.Identity(), err)
	}
	n.AddEndpoint(a)
	return n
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
