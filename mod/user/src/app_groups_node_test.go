package user_test

import (
	"errors"
	"slices"
	"testing"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	apphostclient "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// apphostAs returns a client of the apphost ops of n that calls as app.
func apphostAs(n *nodetest.Node, app *astral.Identity) *apphostclient.Client {
	return apphostclient.New(n.Identity(), core.NewClientAs(n.Node, app))
}

// membersOn returns the members of the group with the name that n lists to app, or nil when it lists no such group.
func membersOn(t *testing.T, n *nodetest.Node, app *astral.Identity, name string) []*astral.Identity {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	groups, err := apphostAs(n, app).ListGroup(ctx, name, "", false)
	if err != nil {
		t.Fatalf("apphost.list_group on %v: %v", n.Identity(), err)
	}
	if len(groups) == 0 {
		return nil
	}
	return groups[0].Members
}

// joinGroup has app join the group with the name on host, and calls answer with the entry ID of the request.
func joinGroup(t *testing.T, host *nodetest.Node, app *astral.Identity, name string, answer func(id *astral.ObjectID)) *auth.SignedContract {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	contract, err := apphostAs(host, app).JoinGroup(ctx, name, nil, func(obj astral.Object) {
		if id, ok := obj.(*astral.ObjectID); ok {
			answer(id)
		}
	})
	if err != nil {
		t.Fatalf("apphost.join_group %v of %v on %v: %v", name, app, host.Identity(), err)
	}
	return contract
}

// TestAppGroupAcrossNodes: an app of the Member b creates a group that an app of the Member c finds by its purpose and
// joins once the owner's node a approves. b may not approve. The contract makes the app a member of that group alone,
// on every node, until its host is expelled.
func TestAppGroupAcrossNodes(t *testing.T) {
	a, b, c := runChainTrio(t)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	creator, joiner := provisionApp(t, b), provisionApp(t, c)

	before := len(sortedIDs(swarmStoreOf(t, c)))
	if _, err := apphostAs(c, joiner).JoinGroup(ctx, "Home wiki", nil, nil); !errors.Is(err, apphostapi.ErrAppGroupNotFound) {
		t.Fatalf("joining a group that does not exist: %v; want %v", err, apphostapi.ErrAppGroupNotFound)
	}
	if after := len(sortedIDs(swarmStoreOf(t, c))); after != before {
		t.Fatalf("the refused join left %d entries; want %d", after, before)
	}

	home, err := apphostAs(b, creator).CreateGroup(ctx, "Home wiki", "wiki")
	if err != nil {
		t.Fatalf("apphost.create_group: %v", err)
	}
	photos, err := apphostAs(b, creator).CreateGroup(ctx, "Photos", "photos")
	if err != nil {
		t.Fatalf("apphost.create_group: %v", err)
	}
	if _, err = apphostAs(b, creator).CreateGroup(ctx, "Home wiki", "notes"); !errors.Is(err, apphostapi.ErrAppGroupExists) {
		t.Fatalf("creating a group with a name in use: %v; want %v", err, apphostapi.ErrAppGroupExists)
	}

	nodetest.WaitFor(t, "c lists both groups with their creator", func() bool {
		return len(membersOn(t, c, joiner, "Home wiki")) == 1 && len(membersOn(t, c, joiner, "Photos")) == 1
	})
	groups, err := apphostAs(c, joiner).ListGroup(ctx, "", "wiki", false)
	if err != nil || len(groups) != 1 || !groups[0].ID.IsEqual(home) || !groups[0].Members[0].IsEqual(creator) {
		t.Fatalf("the groups with the purpose wiki are %v, %v; want %v with its creator", groups, err, home)
	}

	contract := joinGroup(t, c, joiner, "Home wiki", func(id *astral.ObjectID) {
		nodetest.WaitFor(t, "b holds the request", func() bool { return swarmStoreOf(t, b).Has(id) })
		if _, err := b.User(b.Identity()).AnswerRequest(ctx, id, true, "node"); err == nil || err.Error() != usermod.ErrNoPower.Error() {
			t.Errorf("the approval of a node that is no manager: %v; want %v", err, usermod.ErrNoPower)
		}
		answerAsUser(t, a, id)
	})
	if !contract.Issuer.IsEqual(a.Identity()) || !contract.Subject.IsEqual(joiner) || len(contract.Clauses) != 1 ||
		!contract.Clauses[0].Allows(&apphostapi.AppGroupMemberRole{GroupID: home}) || contract.Clauses[0].Allows(&apphostapi.AppGroupMemberRole{GroupID: photos}) {
		t.Fatalf("the join ended in %v → %v with %v; want %v → %v for the group %v alone", contract.Issuer, contract.Subject, contract.Clauses, a.Identity(), joiner, home)
	}
	if err = authOf(c).VerifyContract(contract); err != nil {
		t.Fatalf("the contract does not verify: %v", err)
	}
	for _, n := range []*nodetest.Node{a, b, c} {
		nodetest.WaitFor(t, "every node lists the joined app", func() bool {
			return slices.ContainsFunc(membersOn(t, n, n.Identity(), "Home wiki"), joiner.IsEqual)
		})
	}

	joined, err := apphostAs(c, joiner).ListGroup(ctx, "", "", true)
	if err != nil || len(joined) != 1 || !joined[0].ID.IsEqual(home) {
		t.Fatalf("the groups the app joined are %v, %v; want %v alone", joined, err, home)
	}
	for app, host := range map[*astral.Identity]*nodetest.Node{creator: b, joiner: c} {
		if _, err = apphostAs(host, app).JoinGroup(ctx, "Home wiki", nil, nil); !errors.Is(err, apphostapi.ErrAlreadyAppGroupMember) {
			t.Errorf("a member joining again: %v; want %v", err, apphostapi.ErrAlreadyAppGroupMember)
		}
	}

	if _, err = usersOf(a).Expel(ctx, c.Identity()); err != nil {
		t.Fatalf("expel %v: %v", c.Identity(), err)
	}
	nodetest.WaitFor(t, "b lists the app of the expelled host no more", func() bool {
		members := membersOn(t, b, creator, "Home wiki")
		return len(members) == 1 && members[0].IsEqual(creator)
	})
}

// TestAppGroupJoinAnsweredAsUser: on one node, the user declines a join, which gives no contract, and then approves it
// with the user key. The same request is answered both times, since the second call re-attaches to it.
func TestAppGroupJoinAnsweredAsUser(t *testing.T) {
	n := runClaimed(t, "")
	userID := activeContractOf(n).Issuer
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	creator, joiner := provisionApp(t, n), provisionApp(t, n)
	home, err := apphostAs(n, creator).CreateGroup(ctx, "Home wiki", "wiki")
	if err != nil {
		t.Fatalf("apphost.create_group: %v", err)
	}
	if _, err = apphostAs(n, joiner).JoinGroup(ctx, "Photos", home, nil); !errors.Is(err, apphostapi.ErrAppGroupNotFound) {
		t.Fatalf("joining a group by its ID and another name: %v; want %v", err, apphostapi.ErrAppGroupNotFound)
	}

	var declined *astral.ObjectID
	callCtx, stop := ctx.WithCancel()
	contract, err := apphostAs(n, joiner).JoinGroup(callCtx, "", home, func(obj astral.Object) {
		if id, ok := obj.(*astral.ObjectID); ok {
			declined = id
			if _, err := n.User(userID).AnswerRequest(ctx, id, false, "user"); err != nil {
				t.Errorf("decline: %v", err)
			}
			return
		}
		stop() // the decline
	})
	stop()
	if contract != nil || err == nil || declined == nil {
		t.Fatalf("a declined join answered %v, %v; want no contract", contract, err)
	}
	if members := membersOn(t, n, creator, "Home wiki"); len(members) != 1 {
		t.Fatalf("members %v after a decline; want the creator alone", members)
	}

	contract = joinGroup(t, n, joiner, "Home wiki", func(id *astral.ObjectID) {
		if !id.IsEqual(declined) {
			t.Errorf("a second call filed %v; want it to re-attach to %v", id, declined)
		}
		if _, err := n.User(userID).AnswerRequest(ctx, id, true, "user"); err != nil {
			t.Errorf("approve: %v", err)
		}
	})
	if !contract.Issuer.IsEqual(userID) || !contract.Subject.IsEqual(joiner) {
		t.Fatalf("the join ended in %v → %v; want %v → %v", contract.Issuer, contract.Subject, userID, joiner)
	}
	if members := membersOn(t, n, creator, "Home wiki"); !slices.ContainsFunc(members, joiner.IsEqual) {
		t.Fatalf("members %v; want the joined app among them", members)
	}
}
