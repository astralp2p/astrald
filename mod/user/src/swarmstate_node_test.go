package user_test

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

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
