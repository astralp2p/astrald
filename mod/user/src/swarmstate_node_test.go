package user_test

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	nodesmod "github.com/astralp2p/astrald/mod/nodes"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// note: the tests here wait for ContractRequests that a node files as a member
// and adds through SwarmStoreForTest. Neither the legacy sync nor a push
// carries a request, so a node that did not file one holds it only through the
// SwarmState sync. No test writes a legacy config key.
// note: the nodes of a test run before the first link, and a node restarts
// only while no new link comes up: a start sets astrald.Default(), which a
// node reads when a link comes up (see the fixme in core/nodetest).

// TestRequestEntryConvergesWithLegacySyncDisabled: a request that node a files
// while node c is down reaches node b, and reaches c once c runs again. The
// legacy sync runs, but it carries no request, so the request converges as it
// would with the legacy sync disabled.
func TestRequestEntryConvergesWithLegacySyncDisabled(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b, c := runClaimed(t, string(claim.Mnemonic)), runClaimed(t, string(claim.Mnemonic))
	admitMember(t, a, b)
	admitMember(t, a, c)
	storeA, storeB, storeC := swarmStoreOf(t, a), swarmStoreOf(t, b), swarmStoreOf(t, c)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	// why: c restarts as a member that has synced, not as a node that joins.
	nodetest.WaitFor(t, "the three copies agree", func() bool {
		want := sortedIDs(storeA)
		return slices.Equal(sortedIDs(storeB), want) && slices.Equal(sortedIDs(storeC), want)
	})

	c.Stop()
	id := addEntry(t, ctx, storeA, requestOfNode(t, ctx, a))
	nodetest.WaitFor(t, "b holds the request of a", func() bool { return storeB.Has(id) })
	c.Restart()

	storeC = swarmStoreOf(t, c)
	nodetest.WaitFor(t, "c holds the request a filed while c was down", func() bool { return storeC.Has(id) })
}

// TestEntryReachesNodeWithoutDirectLink: node c receives a request of node a
// from node b, the only node c links to; a stops before c links to any node.
func TestEntryReachesNodeWithoutDirectLink(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b, c := runClaimed(t, string(claim.Mnemonic)), runClaimed(t, string(claim.Mnemonic))
	admitMember(t, a, b)
	storeA, storeB, storeC := swarmStoreOf(t, a), swarmStoreOf(t, b), swarmStoreOf(t, c)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	id := addEntry(t, ctx, storeA, requestOfNode(t, ctx, a))
	nodetest.WaitFor(t, "b holds the request of a", func() bool { return storeB.Has(id) })

	// why: a running node links to each member whose endpoint a linked
	// sibling knows, so only a stopped a keeps c from a link to a.
	a.Stop()
	admitMember(t, b, c)

	nodetest.WaitFor(t, "c holds the request of a", func() bool { return storeC.Has(id) })
}

// TestCopiesConvergeToUnionAfterRestart: node c files a request and restarts
// while it links to no node, and node a files one that node b receives. c
// then joins a; each of the three copies ends as the union of the three, each
// entry once, and adding an entry a copy holds changes nothing.
func TestCopiesConvergeToUnionAfterRestart(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b, c := runClaimed(t, string(claim.Mnemonic)), runClaimed(t, string(claim.Mnemonic))
	stores := []*swarmstate.Store{swarmStoreOf(t, a), swarmStoreOf(t, b), swarmStoreOf(t, c)}
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	addEntry(t, ctx, stores[2], requestOfNode(t, ctx, c))
	c.Restart()
	stores[2] = swarmStoreOf(t, c)
	request := requestOfNode(t, ctx, a)
	id := addEntry(t, ctx, stores[0], request)
	admitMember(t, a, b)
	nodetest.WaitFor(t, "b holds the request of a", func() bool { return stores[1].Has(id) })
	var union []string
	for _, store := range stores {
		union = append(union, sortedIDs(store)...)
	}
	slices.Sort(union)
	union = slices.Compact(union)

	admitMember(t, a, c)

	nodetest.WaitFor(t, "each copy is the union", func() bool {
		for _, store := range stores {
			if !slices.Equal(sortedIDs(store), union) {
				return false
			}
		}
		return true
	})
	head := stores[2].Head()
	if again, err := stores[2].Add(ctx, request); err != nil || !again.IsEqual(id) || stores[2].Head() != head {
		t.Errorf("add the request of a again on c = %v, %v with Head %v; want %v, nil with Head %v",
			again, err, stores[2].Head(), id, head)
	}
}

// TestFetchOnlyMissing: node c holds some entries of node a before the two
// link. user.follow_swarm_state of a lists every entry, and c asks a with
// user.read_swarm_state_entry for the entries it lacks and for no other.
//
// why two nodes: c could ask a second peer for an entry while the answer of
// the first is on its way, so the count would depend on timing.
func TestFetchOnlyMissing(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	waitActiveContract(t, a)
	c := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	var mu sync.Mutex
	var read []string
	c.Modules().Find("user").(*usersrc.Module).ObserveSwarmReadsForTest(func(_ *astral.Identity, ids []*astral.ObjectID) {
		mu.Lock()
		defer mu.Unlock()
		for _, id := range ids {
			read = append(read, id.String())
		}
	})
	c.Bootstrap(string(claim.Mnemonic))
	waitActiveContract(t, c)
	storeA, storeC := swarmStoreOf(t, a), swarmStoreOf(t, c)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	held := requestOfNode(t, ctx, a)
	addEntry(t, ctx, storeA, held)
	addEntry(t, ctx, storeC, activeContractOf(a))
	addEntry(t, ctx, storeC, held)
	var lacked []string
	for range 2 {
		lacked = append(lacked, addEntry(t, ctx, storeA, requestOfNode(t, ctx, a)).String())
	}
	admitMember(t, a, c)

	nodetest.WaitFor(t, "c holds every entry of a", func() bool {
		return slices.Equal(sortedIDs(storeC), sortedIDs(storeA))
	})
	mu.Lock()
	defer mu.Unlock()
	slices.Sort(read)
	slices.Sort(lacked)
	if !slices.Equal(read, lacked) {
		t.Errorf("c read %v; want only the entries it lacked, %v", read, lacked)
	}
}

// TestNonMemberRefusedByBothOps: a node claimed by another user is no member
// of the swarm of node a, and the two refuse each other both SwarmState ops.
func TestNonMemberRefusedByBothOps(t *testing.T) {
	a, outsider := runClaimed(t, ""), runClaimed(t, "")
	outsider.AddEndpoint(a)

	requireSwarmOpsRefused(t, outsider, a)
	requireSwarmOpsRefused(t, a, outsider)
}

// TestLegacyAdoptedMembersAppearInEveryStore: an owner adopts two nodes with
// user.adopt, the legacy path, and the swarm state of each of the three holds
// the same three memberships (settleAdoption).
func TestLegacyAdoptedMembersAppearInEveryStore(t *testing.T) {
	owner, first := runAdoptPair(t)
	userID := owner.Bootstrap("").Identity
	adopt(t, owner, first, userID)
	// why: user.adopt asks the node it adopts through astrald.Default(), the
	// node started last, so second runs once the adoption of first settled.
	settleAdoption(t, owner, first)

	second := nodetest.Run(t, nodetest.Config{"user": "policies:\n  swarm_invite: accept_all\n", "apphost": ""})
	adopt(t, owner, second, userID)

	settleAdoption(t, owner, first, second)
}

// TestRelayForOfRegisteredAppReachesSiblingStore: an app registered on node a
// by the legacy path enters the swarm state of a through the mirror of its
// host. Node b pulls its relay-for contract into its swarm state and its auth
// index, and routes a query to the app through a.
//
// note: the legacy push can bring the contract to the index of b too, but only
// a SwarmState pull adds to b's swarm state a relay-for contract whose subject
// is another node (onContractIndexed mirrors only this node's own), so b's
// swarm state proves the pull. LEG-1a and LEG-1b remove the route-miss pull and
// the push on this proof.
func TestRelayForOfRegisteredAppReachesSiblingStore(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b := runClaimed(t, string(claim.Mnemonic))
	admitMember(t, a, b)
	storeB := swarmStoreOf(t, b)

	app := provisionApp(t, a)

	nodetest.WaitFor(t, "b's swarm state holds the relay-for contract of the app", func() bool {
		return holdsRelayFor(storeB, app)
	})
	nodetest.WaitFor(t, "b indexes the relay-for contract of the app", func() bool {
		return indexHoldsRelayFor(t, b, app)
	})
	q := core.NewQueryModifier(astral.Launch(astral.NewQuery(b.Identity(), app, "ping")))
	if err := b.Modules().Find("apphost").(core.QueryPreprocessor).PreprocessQuery(q); err != nil {
		t.Fatalf("preprocess a query to the app on b: %v", err)
	}
	relays, _ := q.Query().Extra.Get(nodesmod.ExtraRelayVia)
	if via, _ := relays.([]*astral.Identity); !slices.ContainsFunc(via, a.Identity().IsEqual) {
		t.Errorf("b relays a query to the app via %v; want a", relays)
	}
}

// TestForeignAnchorEntryDroppedAndNotServed: a request filed by a key that is
// neither the user nor a member is refused by Add on node a, and skipped when
// it is written straight into the files of a. a does not serve it, and node
// b, which follows a, never receives it, while it receives the request a
// files as a member after it. A request whose signature is not its filer's is
// refused too.
func TestForeignAnchorEntryDroppedAndNotServed(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	b := runMember(t, a, string(claim.Mnemonic))
	a.AddEndpoint(b)
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	outsider := secp256k1.New()
	foreign := filedRequest(t, secp256k1.Identity(secp256k1.PublicKey(outsider)), outsider)
	if _, err := storeA.Add(ctx, foreign); !errors.Is(err, swarmstate.ErrNotYet) {
		t.Fatalf("Add a request of an outsider: %v; want %v", err, swarmstate.ErrNotYet)
	}
	foreignID := plantEntry(t, ctx, a, foreign)
	if storeA.Has(foreignID) {
		t.Fatal("a admitted the request of an outsider written into its files")
	}
	forged := filedRequest(t, a.Identity(), outsider)
	if _, err := storeA.Add(ctx, forged); !errors.Is(err, swarmstate.ErrRejected) {
		t.Errorf("Add a request a did not sign: %v; want %v", err, swarmstate.ErrRejected)
	}

	memberID, err := storeA.Add(ctx, requestOfNode(t, ctx, a))
	if err != nil {
		t.Fatalf("Add the request of a: %v", err)
	}
	nodetest.WaitFor(t, "b holds the request of a", func() bool { return storeB.Has(memberID) })
	if storeB.Has(foreignID) {
		t.Error("b holds the request of an outsider")
	}

	var answers []string
	err = clientTo(b, a).ReadSwarmStateEntries(ctx, []*astral.ObjectID{foreignID}, func(entry astral.Object, err error) {
		if entry != nil {
			t.Errorf("a served the request of an outsider as a %v", entry.ObjectType())
		}
		if err != nil {
			answers = append(answers, err.Error())
		}
	})
	if err != nil || len(answers) != 1 || answers[0] != usersrc.ErrEntryNotFound.Error() {
		t.Errorf("read the request of an outsider = %v, %v; want [%v]", answers, err, usersrc.ErrEntryNotFound)
	}
}

// filedRequest returns a request for a SeeObjects permit that filer files and
// key signs.
func filedRequest(t *testing.T, filer *astral.Identity, key *crypto.PrivateKey) *user.SignedContractRequest {
	t.Helper()

	r := user.NewContractRequest(filer, astral.GenerateIdentity(),
		[]*auth.Permit{{Action: astral.String8(auth.SeeObjectsAction{}.ObjectType())}})
	sig, err := secp256k1sig.SignASN1(key, r.SignableHash())
	if err != nil {
		t.Fatal(err)
	}
	return &user.SignedContractRequest{ContractRequest: r, FiledBySig: sig}
}

// requestOfNode returns a request that the node n files and signs with its
// own key.
func requestOfNode(t *testing.T, ctx *astral.Context, n *nodetest.Node) *user.SignedContractRequest {
	t.Helper()

	signed := filedRequest(t, n.Identity(), secp256k1.New())
	var err error
	signed.FiledBySig, err = n.Modules().Find("crypto").(cryptomod.Module).
		Sign(ctx, secp256k1.FromIdentity(n.Identity()), signed.ContractRequest)
	if err != nil {
		t.Fatalf("sign as %v: %v", n.Identity(), err)
	}
	return signed
}

// plantEntry writes obj into the files of the SwarmState of n, as a root
// caller of its VFS can, rescans the set and returns the ID of obj.
func plantEntry(t *testing.T, ctx *astral.Context, n *nodetest.Node, obj astral.Object) *astral.ObjectID {
	t.Helper()

	data, err := astral.EncodeBytes(obj, astral.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := swarmFilesOf(t, n).Write(ctx, id.String(), data); err != nil {
		t.Fatalf("write %v into the files: %v", id, err)
	}
	if err := swarmStoreOf(t, n).Rescan(ctx); err != nil {
		t.Fatalf("rescan: %v", err)
	}
	return id
}

// runClaimed runs a node claimed with words, or with generated words when
// words is empty, and waits until its SwarmState holds its active contract.
func runClaimed(t *testing.T, words string) *nodetest.Node {
	t.Helper()

	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	n.Bootstrap(words)
	waitActiveContract(t, n)
	return n
}

// admitMember gives host and the claimed node n the tcp endpoint of each
// other, then adds the active contract of n to the SwarmState of host, so host
// links to n at once and answers it as a member.
//
// why the endpoints first: the contract starts the link task of host for n,
// and a task that dials before it knows an endpoint waits out a backoff.
func admitMember(t *testing.T, host, n *nodetest.Node) {
	t.Helper()

	host.AddEndpoint(n)
	n.AddEndpoint(host)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	addEntry(t, ctx, swarmStoreOf(t, host), activeContractOf(n))
}
