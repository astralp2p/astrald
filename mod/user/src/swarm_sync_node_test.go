package user_test

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
	authmod "github.com/astralp2p/astrald/mod/auth"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
)

// TestFollowOfMemberThatDidNotKnowThisNodeReopens: node a knows node b as a
// member, b does not know a, as after user.introduce. b refuses the first
// follow of a; a follows b again once b has learned a from its own follow of
// a, so an entry added on b reaches a.
//
// why not a membership as the entry: the legacy sync carries memberships, and
// it must not carry the entry this test waits for.
func TestFollowOfMemberThatDidNotKnowThisNodeReopens(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	claim := a.Bootstrap("")
	storeA := swarmStoreOf(t, a)
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	b.Bootstrap(string(claim.Mnemonic))
	storeB := swarmStoreOf(t, b)
	nodetest.WaitFor(t, "the active contracts in the swarm states", func() bool {
		return storeA.Head() == 1 && storeB.Head() == 1
	})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	if _, err := storeA.Add(ctx, activeContractOf(b)); err != nil {
		t.Fatalf("add the active contract of b on a: %v", err)
	}
	a.AddEndpoint(b)
	b.AddEndpoint(a)
	idA, err := astral.ResolveObjectID(activeContractOf(a))
	if err != nil {
		t.Fatal(err)
	}
	nodetest.WaitFor(t, "b holds the active contract of a", func() bool { return storeB.Has(idA) })

	added, err := storeB.Add(ctx, grantFrom(t, ctx, b, claim.Identity))
	if err != nil {
		t.Fatalf("add a grant on b: %v", err)
	}
	nodetest.WaitFor(t, "a holds the grant added on b", func() bool { return storeA.Has(added) })
}

func activeContractOf(n *nodetest.Node) *auth.SignedContract {
	return n.Modules().Find("user").(*usersrc.Module).ActiveContract()
}

// grantFrom returns a contract that userID issues to a new identity for
// SeeObjects. The node n holds the key of userID after its claim and signs as
// the issuer.
func grantFrom(t *testing.T, ctx *astral.Context, n *nodetest.Node, userID *astral.Identity) *auth.SignedContract {
	t.Helper()

	key := secp256k1.New()
	sc := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    userID,
		Subject:   secp256k1.Identity(secp256k1.PublicKey(key)),
		Permits:   []*auth.Permit{{Action: astral.String8(auth.SeeObjectsAction{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}}
	if _, err := n.Modules().Find("auth").(authmod.Module).SignIssuer(ctx, sc); err != nil {
		t.Fatalf("sign as the user: %v", err)
	}
	var err error
	if sc.SubjectSig, err = secp256k1sig.SignASN1(key, sc.SignableHash()); err != nil {
		t.Fatalf("sign as the subject: %v", err)
	}
	return sc
}
