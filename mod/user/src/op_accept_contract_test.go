package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
)

// signedClaim is a Privileged membership from a fresh user to the fixture's node,
// signed by both. forgeSubject signs as subject with a key other than the
// node's, which fails validation.
func signedClaim(t *testing.T, f *bootstrapFixture, forgeSubject bool) (*auth.SignedContract, *astral.Identity) {
	t.Helper()

	userKey := secp256k1.New()
	userID := secp256k1.Identity(secp256k1.PublicKey(userKey))
	contract := membershipOf(t, userID, f.nodeID, user.TierPrivilegedMember, 24*time.Hour)

	sc := &auth.SignedContract{Contract: contract}
	var err error
	if sc.IssuerSig, err = secp256k1sig.SignASN1(userKey, sc.SignableHash()); err != nil {
		t.Fatalf("issuer sig: %v", err)
	}
	nodeKey := f.auth.nodeKey
	if forgeSubject {
		nodeKey = secp256k1.New()
	}
	if sc.SubjectSig, err = secp256k1sig.SignASN1(nodeKey, sc.SignableHash()); err != nil {
		t.Fatalf("subject sig: %v", err)
	}
	return sc, userID
}

// routeContract sends signed to user.accept_contract from caller with origin
// and answers what the op wrote. An empty origin leaves the query's own, and a
// nil signed sends nothing. The caller stays connected until the op returns, as
// astral-go's client does while it waits for the answer.
func routeContract(t *testing.T, f *bootstrapFixture, caller *astral.Identity, origin string, signed *auth.SignedContract) []astral.Object {
	t.Helper()

	op, err := routing.NewOp(f.mod.OpAcceptContract)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	reports := make(chan *routing.Report, 1)
	op.LogFunc = func(r *routing.Report) { reports <- r }

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	w := &answerWriter{}
	q := astral.Launch(query.New(caller, f.nodeID, user.OpAcceptContract, nil))
	if origin != "" {
		q.Extra.Set("origin", origin)
	}
	requester, err := op.RouteQuery(ctx, q, w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	defer requester.Close()
	if signed != nil {
		if err = channel.NewSender(requester).Send(signed); err != nil {
			t.Fatalf("send contract: %v", err)
		}
	}

	select {
	case <-reports:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never returned")
	}
	return w.objects(t)
}

func answeredAck(objs []astral.Object) bool {
	if len(objs) != 1 {
		return false
	}
	_, ok := objs[0].(*astral.Ack)
	return ok
}

// With no admission policy the subject-signature gate of validateActiveContract
// is the only decision: a contract the node signed claims it, and one signed
// by another key is refused with nothing stored or activated.
func TestAcceptContractWithoutPolicyKeepsSubjectSignatureGate(t *testing.T) {
	t.Run("signed by the node claims it", func(t *testing.T) {
		f := newBootstrapFixture()
		signed, userID := signedClaim(t, f, false)

		if objs := routeContract(t, f, astral.GenerateIdentity(), "", signed); !answeredAck(objs) {
			t.Fatalf("the op answered %v, want ack", objs)
		}
		if ac := f.mod.ActiveContract(); ac == nil || !ac.Issuer.IsEqual(userID) {
			t.Fatal("the contract was not activated")
		}
	})

	t.Run("signed by another key is refused", func(t *testing.T) {
		f := newBootstrapFixture()
		signed, _ := signedClaim(t, f, true)

		objs := routeContract(t, f, astral.GenerateIdentity(), "", signed)
		if len(objs) != 1 {
			t.Fatalf("the op answered %v, want the validation error", objs)
		}
		if _, ok := objs[0].(astral.Error); !ok {
			t.Fatalf("the op answered %v, want an error", objs[0])
		}
		checkUnchanged(t, f)
	})
}

// A network caller is refused before the op reads a contract: the op is the
// local-setup path, and a peer has no business on it. The caller sends nothing,
// so an op that read first would wait and the test would time out.
func TestAcceptContractRefusesANetworkCaller(t *testing.T) {
	f := newBootstrapFixture()

	objs := routeContract(t, f, astral.GenerateIdentity(), astral.OriginNetwork, nil)

	requireRefusal(t, objs, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error())
	checkUnchanged(t, f)
}
