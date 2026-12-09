package user_test

import (
	"bytes"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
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
func TestJoinCompletesAcrossThreeNodes(t *testing.T) {
	keyNode := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	keyNode.Bootstrap("")
	waitActiveContract(t, keyNode)
	carrier := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	carrier.AddEndpoint(keyNode)
	joinWhileUserAnswers(t, carrier, keyNode, keyNode)

	joiner := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	joiner.AddEndpoint(carrier)
	m := joinWhileUserAnswers(t, joiner, carrier, keyNode)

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

// joinWhileUserAnswers runs user.join on joiner through carrier at the
// trusted tier, approves the join request as the user on keyNode, which holds
// the user key, while the join blocks, and returns the membership the join
// answers. It fails unless that membership carries the user's answer.
func joinWhileUserAnswers(t *testing.T, joiner, carrier, keyNode *nodetest.Node) *auth.SignedContract {
	t.Helper()

	ctx, cancel := netContext()
	defer cancel()
	type joined struct {
		m   *auth.SignedContract
		err error
	}
	result := make(chan joined, 1)
	go func() {
		m, err := joiner.User(joiner.Identity()).Join(ctx, carrier.Identity().String(), user.TierTrusted)
		result <- joined{m, err}
	}()

	userID := activeContractOf(keyNode).Issuer
	answer, ok := keyNode.AnswerAsUser(userID, joiner.Identity(), user.TierTrusted, true).(*user.ContractSignature)
	if !ok {
		t.Fatalf("the user answered %v; want a signature", answer)
	}
	r := <-result
	if r.err != nil {
		t.Fatalf("user.join on %v through %v: %v", joiner.Identity(), carrier.Identity(), r.err)
	}
	if !r.m.Issuer.IsEqual(userID) || !r.m.Subject.IsEqual(joiner.Identity()) || !user.TierOnly(r.m.Contract, user.TierTrusted) {
		t.Fatalf("joined with %v; want a trusted membership of %v issued by %v", r.m, joiner.Identity(), userID)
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
		sc, ok := obj.(*auth.SignedContract)
		if ok && !sc.IsNil() && sc.Subject.IsEqual(id) {
			if _, ok := user.ContractTier(sc.Contract); ok {
				n++
			}
		}
		return true
	})
	return n
}
