package user_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestJoinCompletesAcrossThreeNodes: a joiner joins through a carrier that
// does not hold the user key, and the user approves on a third node that
// holds it. The join blocks until the user answers, returns the membership
// the answer signed, and claims the joiner with it; each of the three sets
// holds that one membership of the joiner, and the joiner pulls the
// carrier's set.
//
// note: the carrier joins through the key node first, so the key node is the
// carrier of that join and the first join needs no sync.
// note: the key node holds every power, so the carrier's membership is the key
// node's own, and the joiner, whose carrier is node-admitted, receives the
// key node's membership first and a membership the user issued.
func TestJoinCompletesAcrossThreeNodes(t *testing.T) {
	keyNode := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	userID := keyNode.Bootstrap("").Identity
	waitActiveContract(t, keyNode)
	carrier := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	carrier.AddEndpoint(keyNode)
	joinWhileUserAnswers(t, carrier, keyNode, keyNode)
	if issuer := activeContractOf(carrier).Issuer; !issuer.IsEqual(keyNode.Identity()) {
		t.Fatalf("the carrier's membership is issued by %v; want the key node %v", issuer, keyNode.Identity())
	}

	joiner := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	joiner.AddEndpoint(carrier)
	m := joinWhileUserAnswers(t, joiner, carrier, keyNode)
	if !m.Issuer.IsEqual(userID) {
		t.Fatalf("the joiner's membership is issued by %v; want the user %v", m.Issuer, userID)
	}
	if got := joiner.Modules().Find("user").(usermod.Module).Identity(); !got.IsEqual(userID) {
		t.Fatalf("the joiner's user is %v; want %v", got, userID)
	}

	if active := activeContractOf(joiner); !resolveID(t, active).IsEqual(resolveID(t, m)) {
		t.Fatalf("the joiner's active contract is %v; want the membership the join returned", active)
	}
	for _, n := range []*nodetest.Node{joiner, carrier, keyNode} {
		store := swarmStoreOf(t, n)
		nodetest.WaitFor(t, "the membership of the joiner in the set of "+n.Identity().String(), func() bool {
			return store.Has(resolveID(t, m))
		})
		if got := membershipsOf(store, joiner.Identity()); got != 1 {
			t.Errorf("the set of %v holds %d memberships of the joiner; want one", n.Identity(), got)
		}
	}
	joinerStore := swarmStoreOf(t, joiner)
	nodetest.WaitFor(t, "the joiner pulls the membership of the carrier", func() bool {
		return joinerStore.Has(resolveID(t, activeContractOf(carrier)))
	})
}

// joinWhileUserAnswers runs user.join for powers on joiner through carrier,
// approves the join request as the user on keyNode, which holds the user key,
// while the join blocks, and returns the membership the join answers. It
// fails unless that membership carries the user's answer.
func joinWhileUserAnswers(t *testing.T, joiner, carrier, keyNode *nodetest.Node, powers ...string) *authapi.SignedContract {
	t.Helper()

	ctx, cancel := netContext()
	defer cancel()
	type joined struct {
		m   *authapi.SignedContract
		err error
	}
	result := make(chan joined, 1)
	go func() {
		m, err := joiner.User(joiner.Identity()).Join(ctx, carrier.Identity().String(), strings.Join(powers, ","))
		result <- joined{m, err}
	}()

	userID := activeContractOf(keyNode).Issuer
	answer, ok := keyNode.AnswerAsUser(userID, joiner.Identity(), true).(*userapi.ContractSignature)
	if !ok {
		t.Fatalf("the user answered %v; want a signature", answer)
	}
	r := <-result
	if r.err != nil {
		t.Fatalf("user.join on %v through %v: %v", joiner.Identity(), carrier.Identity(), r.err)
	}
	// note: the key node holds every power, so it issues the membership of a join for no more than
	// manage_user_data itself, and the user does for any other.
	if !r.m.Issuer.IsEqual(answer.Signer) || !r.m.Subject.IsEqual(joiner.Identity()) || !userapi.IsMembership(r.m.Contract) || len(r.m.Permits) != 1+len(powers) {
		t.Fatalf("joined with %v; want a Membership of %v issued by %v with the powers %v", r.m, joiner.Identity(), answer.Signer, powers)
	}
	// why: the membership carries the user's answer, so the join waited for it.
	if r.m.IssuerSig == nil || !bytes.Equal(r.m.IssuerSig.Data, answer.Sig.Data) {
		t.Fatal("the membership does not carry the signature the user answered with")
	}
	return r.m
}

// membershipsOf returns how many memberships of id store holds.
func membershipsOf(store *swarmstate.Store, id *astral.Identity) (n int) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*authapi.SignedContract)
		if ok && !sc.IsNil() && sc.Subject.IsEqual(id) && userapi.IsMembership(sc.Contract) {
			n++
		}
		return true
	})
	return n
}

// runJoinedPair runs the key node a, claimed with generated words, and b,
// which joins the swarm of a through a for powers, and returns once the two
// settle (settleJoins) and both read the powers of b.
func runJoinedPair(t *testing.T, powers ...string) (a, b *nodetest.Node) {
	t.Helper()
	a = runClaimed(t, "")
	b = runJoiner(t, a, powers...)
	settleJoins(t, a, b)
	waitPowers(t, b.Identity(), powers, a, b)
	return a, b
}

// runJoiner runs a node that joins the swarm of keyNode through keyNode for
// powers while keyNode answers as the user.
func runJoiner(t *testing.T, keyNode *nodetest.Node, powers ...string) *nodetest.Node {
	t.Helper()
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	n.AddEndpoint(keyNode)
	joinWhileUserAnswers(t, n, keyNode, keyNode, powers...)
	return n
}

// waitPowers waits until each of nodes reads that id holds the management
// action of each of powers.
func waitPowers(t *testing.T, id *astral.Identity, powers []string, nodes ...*nodetest.Node) {
	t.Helper()
	for _, n := range nodes {
		for _, power := range powers {
			action, _ := userapi.PowerAction(power)
			nodetest.WaitFor(t, power+" of "+id.String()+" on "+n.Identity().String(), func() bool {
				return walkAllows(n, id, action)
			})
		}
	}
}

// walkAllows reports whether the auth walk of n allows id the management
// action.
func walkAllows(n *nodetest.Node, id *astral.Identity, action string) bool {
	a, _ := astral.New(action).(authapi.ActionObject)
	a.SetActor(id)
	return n.Modules().Find("auth").(authmod.Module).Authorize(astral.NewContext(nil), a)
}

// settleJoins waits until the swarm states of keyNode and of each joined node
// hold the same memberships, one per node, and keyNode links with each joined
// node.
//
// why: a node test that ends while a sync still runs stops the nodes under it,
// and the sync can reach the node of the next test while that one starts (see
// the fixme in core/nodetest).
func settleJoins(t *testing.T, keyNode *nodetest.Node, joined ...*nodetest.Node) {
	t.Helper()

	stores := []*swarmstate.Store{swarmStoreOf(t, keyNode)}
	for _, n := range joined {
		stores = append(stores, swarmStoreOf(t, n))
	}
	nodetest.WaitFor(t, "every swarm state holds the same memberships, one per node", func() bool {
		want := membershipIDs(stores[0])
		for _, store := range stores[1:] {
			if !slices.Equal(membershipIDs(store), want) {
				return false
			}
		}
		return len(want) == len(stores)
	})
	for _, n := range joined {
		nodetest.WaitFor(t, "the key node and a joined node link", func() bool {
			return keyNode.IsLinked(n.Identity()) && n.IsLinked(keyNode.Identity())
		})
	}
}

// membershipIDs returns the sorted IDs of the memberships in store.
func membershipIDs(store *swarmstate.Store) (ids []string) {
	store.Each(func(id *astral.ObjectID, obj astral.Object) bool {
		if sc, ok := obj.(*authapi.SignedContract); ok && userapi.IsMembership(sc.Contract) {
			ids = append(ids, id.String())
		}
		return true
	})
	slices.Sort(ids)
	return ids
}

// The management permits, for the tests.
var (
	manageSwarmAction    = userapi.ManageSwarmAction{}.ObjectType()
	manageUserDataAction = userapi.ManageUserDataAction{}.ObjectType()
)
