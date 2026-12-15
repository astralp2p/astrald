package user_test

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	cryptoclient "github.com/astralp2p/astral-go/api/crypto/client"
	"github.com/astralp2p/astral-go/api/secp256k1"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	sysclient "github.com/astralp2p/astral-go/api/sys/client"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
	usersrc "github.com/astralp2p/astrald/mod/user/src"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// TestManagerApprovesContractRequestWithNodeKey: on a, which the user claimed
// and which so holds ManageSwarmAction, the appointed manager lists the
// ContractRequest that Member b filed for an app it hosts, and approves it
// with no as. a signs its Approval with the node key, and a, b and c each
// hold the host link a → b and the app link b → app, and list the request as
// fulfilled.
func TestManagerApprovesContractRequestWithNodeKey(t *testing.T) {
	a, manager := runManagedClaimed(t)
	b, c := runJoiner(t, a), runJoiner(t, a)
	settleJoins(t, a, b, c)

	app := provisionApp(t, b)
	id := fileContractRequest(t, b, app, seeObjects)
	awaitListed(t, a, manager, id, user.RequestOpen)

	answer, err := a.AnswerRequestAs(manager, id, true, "")
	approval, ok := answer.(*user.SignedApproval)
	if err != nil || !ok || approval.IsNil() || !approval.Issuer.IsEqual(a.Identity()) {
		t.Fatalf("the manager approved: %v, %v; want the Approval of a", answer, err)
	}

	stores := []*swarmstate.Store{swarmStoreOf(t, a), swarmStoreOf(t, b), swarmStoreOf(t, c)}
	awaitAppLink(t, id, app, stores...)
	for _, store := range stores {
		nodetest.WaitFor(t, "the host link a → b of "+id.String(), func() bool {
			return linkIn(store, id, a.Identity(), b.Identity()) != nil
		})
		chainOf(t, store, id, a.Identity(), b.Identity(), app)
	}
	for _, n := range []*nodetest.Node{a, b, c} {
		awaitListed(t, n, n.Identity(), id, user.RequestFulfilled)
	}
}

// TestManagerApprovesJoinWithBoundUserKey: on a node claimed through a signer
// binding of the manager, which alone holds the user key, as a Coldcard does,
// the manager approves a join as=user. The binding signs exactly one hash,
// the answer is the user's signature, and the join completes with the
// membership that carries it.
func TestManagerApprovesJoinWithBoundUserKey(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	manager := appointManager(t, n)
	managerClient := core.NewClientAs(n.Node, manager)
	ctx, cancel := netContext()
	defer cancel()

	signer := &hashSigner{key: secp256k1.New()}
	userKey := secp256k1.PublicKey(signer.key)
	userID := secp256k1.Identity(userKey)
	binding, err := cryptoclient.New(n.Identity(), managerClient).
		RegisterSigner(ctx, []*crypto.SignerKey{{Key: userKey, Scheme: crypto.SchemeASN1}}, signer)
	if err != nil {
		t.Fatalf("the manager binds the user key: %v", err)
	}
	defer binding.Close()
	if res, err := bootstrapWithKey(ctx, managerClient, n.Identity(), userID); err != nil || !res.Identity.IsEqual(userID) {
		t.Fatalf("user.bootstrap with the key of %v: %v, %v; want the user", userID, res, err)
	}
	waitActiveContract(t, n)

	joiner := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	joiner.AddEndpoint(n)
	type joined struct {
		m   *auth.SignedContract
		err error
	}
	result := make(chan joined, 1)
	go func() {
		m, err := joiner.User(joiner.Identity()).Join(ctx, n.Identity().String())
		result <- joined{m, err}
	}()

	var answer astral.Object
	var before int32
	nodetest.WaitFor(t, "the manager answers the join of "+joiner.Identity().String(), func() bool {
		id := openJoinRequestOn(t, n, manager, joiner.Identity())
		if id == nil {
			return false
		}
		before = signer.hashes.Load()
		var err error
		answer, err = n.AnswerRequestAs(manager, id, true, user.AnswerAsUser)
		switch {
		case err == nil:
			return true
		case usermod.IsNotYetAnswerable(err):
			return false
		}
		t.Fatalf("the manager's answer as=user: %v", err)
		return false
	})

	sig, ok := answer.(*user.ContractSignature)
	if !ok || !sig.Signer.IsEqual(userID) {
		t.Fatalf("the manager answered %v; want the user's signature", answer)
	}
	if got := signer.hashes.Load(); got != before+1 {
		t.Fatalf("the binding signed %d hashes for the answer; want one", got-before)
	}
	r := <-result
	if r.err != nil || !r.m.Issuer.IsEqual(userID) || r.m.IssuerSig == nil || string(r.m.IssuerSig.Data) != string(sig.Sig.Data) {
		t.Fatalf("user.join answered %v, %v; want the membership the user's answer signed", r.m, r.err)
	}
	settleJoins(t, n, joiner)
}

// TestManagerOnPlainMemberHasNoPower: on Member b, which holds neither
// ManageSwarmAction nor the user key, the manager's approval of a's
// ContractRequest with the node key answers "no power", and as=user fails
// with the key error; neither writes an answer. A link b → a planted for the
// request reaches a, which links no app from it, and the request stays open.
func TestManagerOnPlainMemberHasNoPower(t *testing.T) {
	a := runClaimed(t, "")
	userID := activeContractOf(a).Issuer
	b := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	manager := appointManager(t, b)
	b.AddEndpoint(a)
	joinWhileUserAnswers(t, b, a, a)
	settleJoins(t, a, b)

	app := provisionApp(t, a)
	id := fileContractRequest(t, a, app, seeObjects)
	awaitListed(t, b, manager, id, user.RequestOpen)
	storeA, storeB := swarmStoreOf(t, a), swarmStoreOf(t, b)

	_, err := b.AnswerRequestAs(manager, id, true, "")
	requireErrorText(t, "the manager's answer with the node key", err, usermod.ErrNoPower.Error())
	_, err = b.AnswerRequestAs(manager, id, true, user.AnswerAsUser)
	notHeld := &cryptomod.ErrKeyNotHeld{Key: secp256k1.FromIdentity(userID)}
	requireErrorText(t, "the manager's answer as=user", err, notHeld.Error())
	for _, issuer := range []*astral.Identity{b.Identity(), userID} {
		if approvalIn(storeB, issuer, id) || proposalIn(storeB, b.Identity(), id) != nil {
			t.Fatalf("b holds an answer of %v to %v; want none", issuer, id)
		}
	}

	link := permitTo(b.Identity(), a.Identity(), seeObjects)
	link.Permits[0].Delegation, link.RequestID = 1, id
	storeSigned(t, link, b, a, b)
	nodetest.WaitFor(t, "a holds the planted link b → a", func() bool {
		return linkIn(storeA, id, b.Identity(), a.Identity()) != nil
	})
	time.Sleep(usersrc.AbsenceWindowForTest)
	if l := linkIn(storeA, id, a.Identity(), app); l != nil || requestStatus(storeA, id) != user.RequestOpen {
		t.Fatalf("a linked %v from the planted link, and the request is %v; want no app link and open", l, requestStatus(storeA, id))
	}
}

// TestManagerListsSwarmRequests: on a claimed node, the appointed manager
// lists an open request with user.swarm_requests, and an app that is not the
// manager is refused.
func TestManagerListsSwarmRequests(t *testing.T) {
	a, manager := runManagedClaimed(t)
	other := provisionApp(t, a)
	id := fileContractRequest(t, a, provisionApp(t, a), seeObjects)

	awaitListed(t, a, manager, id, user.RequestOpen)
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	err := a.User(other).SwarmRequests(ctx, func(*astral.ObjectID, user.RequestStatus, astral.Object) {})
	requireErrorText(t, "user.swarm_requests of another app", err, auth.ErrNotPermitted.Error())
}

// TestRemoteAnswerRefused: user.answer_request that b sends to a over their
// link answers "origin not allowed: network", and a writes no answer.
func TestRemoteAnswerRefused(t *testing.T) {
	a, b := runJoinedPair(t)
	userID := activeContractOf(a).Issuer
	app := provisionApp(t, b)
	id := fileContractRequest(t, b, app, seeObjects)
	storeA := swarmStoreOf(t, a)
	nodetest.WaitFor(t, "a holds the request of b", func() bool { return storeA.Has(id) })

	ctx, cancel := netContext()
	defer cancel()
	for _, as := range []string{"", user.AnswerAsUser} {
		_, err := userOn(b, a, b.Identity()).AnswerRequestAs(ctx, id, true, as)
		requireErrorText(t, "the answer of b on a as="+as, err, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error())
	}
	for _, issuer := range []*astral.Identity{a.Identity(), userID} {
		if approvalIn(storeA, issuer, id) {
			t.Fatalf("a holds an Approval of %v; want none", issuer)
		}
	}
}

// TestNonManagerAppAnswerHasNoPower: on a node with an appointed manager, an
// app that is not the manager gets "no power" for an approval with no as or
// as=user and for a decline, and nothing is written. The manager's approval
// of the same request links the app.
func TestNonManagerAppAnswerHasNoPower(t *testing.T) {
	a, manager := runManagedClaimed(t)
	userID := activeContractOf(a).Issuer
	other, app := provisionApp(t, a), provisionApp(t, a)
	id := fileContractRequest(t, a, app, seeObjects)
	store := swarmStoreOf(t, a)

	for _, c := range []struct {
		approve bool
		as      string
	}{{true, ""}, {true, user.AnswerAsUser}, {false, ""}} {
		_, err := a.AnswerRequestAs(other, id, c.approve, c.as)
		requireErrorText(t, "the answer of another app", err, usermod.ErrNoPower.Error())
	}
	for _, issuer := range []*astral.Identity{a.Identity(), userID} {
		if approvalIn(store, issuer, id) || declineIn(store, issuer, id) {
			t.Fatalf("a holds an answer of %v; want none", issuer)
		}
	}

	if _, err := a.AnswerRequestAs(manager, id, true, ""); err != nil {
		t.Fatalf("the manager's approval: %v", err)
	}
	awaitAppLink(t, id, app, store)
}

// hashSigner signs hashes with a key only the test holds, as a device does,
// and counts the requests that reach it.
type hashSigner struct {
	key    *crypto.PrivateKey
	hashes atomic.Int32
}

func (s *hashSigner) SignHash(_ *astral.Context, req *crypto.SignHashRequest) (*crypto.Signature, error) {
	s.hashes.Add(1)
	return secp256k1sig.SignASN1(s.key, req.Hash)
}

func (s *hashSigner) SignText(*astral.Context, *crypto.SignTextRequest) (*crypto.Signature, error) {
	return nil, errors.New("this signer signs hashes only")
}

// bootstrapWithKey calls user.bootstrap in key mode for userID as client.
//
// why a raw query: the astral-go client's Bootstrap sends no key argument.
func bootstrapWithKey(ctx *astral.Context, client *astrald.Client, node, userID *astral.Identity) (*user.BootstrapResult, error) {
	ch, err := client.WithTarget(node).QueryChannel(ctx, user.OpBootstrap, query.Args{"key": userID.String()})
	if err != nil {
		return nil, err
	}
	defer ch.Close()

	var result *user.BootstrapResult
	err = ch.Switch(channel.Expect(&result), channel.PassErrors, channel.WithContext(ctx))
	return result, err
}

// appointManager appoints a new app the manager of the fresh node n with
// sys.register_manager, and returns its identity.
func appointManager(t *testing.T, n *nodetest.Node) *astral.Identity {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := sysclient.New(n.Identity(), core.NewClientAs(n.Node, n.Identity())).
		RegisterManager(ctx, &sysapi.RegisterManagerRequest{Name: "manager"})
	if err != nil {
		t.Fatalf("sys.register_manager on %v: %v", n.Identity(), err)
	}
	return token.Identity
}

// runManagedClaimed runs a node, appoints its manager, and claims it with
// generated words, so it holds the user key and ManageSwarmAction. It
// returns the node and the manager.
func runManagedClaimed(t *testing.T) (*nodetest.Node, *astral.Identity) {
	t.Helper()
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	manager := appointManager(t, n)
	n.Bootstrap("")
	waitActiveContract(t, n)
	return n, manager
}

// listedStatus returns the status user.swarm_requests on n lists to caller
// for the request id, or the empty status when it lists none.
func listedStatus(t *testing.T, n *nodetest.Node, caller *astral.Identity, id *astral.ObjectID) (found user.RequestStatus) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	err := n.User(caller).SwarmRequests(ctx, func(rid *astral.ObjectID, status user.RequestStatus, _ astral.Object) {
		if rid.IsEqual(id) {
			found = status
		}
	})
	if err != nil {
		t.Fatalf("user.swarm_requests on %v as %v: %v", n.Identity(), caller, err)
	}
	return found
}

// awaitListed waits until user.swarm_requests on n lists the request id to
// caller with status.
func awaitListed(t *testing.T, n *nodetest.Node, caller *astral.Identity, id *astral.ObjectID, status user.RequestStatus) {
	t.Helper()
	nodetest.WaitFor(t, n.Identity().String()+" lists "+id.String()+" as "+string(status), func() bool {
		return listedStatus(t, n, caller, id) == status
	})
}

// openJoinRequestOn returns the ID of the open join request of joiner that
// user.swarm_requests on n lists to caller, or nil.
func openJoinRequestOn(t *testing.T, n *nodetest.Node, caller, joiner *astral.Identity) (found *astral.ObjectID) {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	err := n.User(caller).SwarmRequests(ctx, func(id *astral.ObjectID, status user.RequestStatus, req astral.Object) {
		r, ok := req.(*user.SignedJoinRequest)
		if ok && !r.IsNil() && status == user.RequestOpen && r.Joiner.IsEqual(joiner) {
			found = id
		}
	})
	if err != nil {
		t.Fatalf("user.swarm_requests on %v as %v: %v", n.Identity(), caller, err)
	}
	return found
}

// linkIn returns the contract from issuer to subject that names the request
// id in store, or nil.
func linkIn(store *swarmstate.Store, id *astral.ObjectID, issuer, subject *astral.Identity) (found *auth.SignedContract) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		sc, ok := obj.(*auth.SignedContract)
		if ok && !sc.IsNil() && sc.RequestID != nil && sc.RequestID.IsEqual(id) && sc.Issuer.IsEqual(issuer) && sc.Subject.IsEqual(subject) {
			found = sc
		}
		return found == nil
	})
	return found
}

// declineIn reports whether store holds a Decline of the request id by
// issuer.
func declineIn(store *swarmstate.Store, issuer *astral.Identity, id *astral.ObjectID) (found bool) {
	store.Each(func(_ *astral.ObjectID, obj astral.Object) bool {
		d, ok := obj.(*user.SignedDecline)
		found = ok && !d.IsNil() && d.Issuer.IsEqual(issuer) && d.RequestID != nil && d.RequestID.IsEqual(id)
		return !found
	})
	return found
}

// requireErrorText fails the test unless err carries want in its text.
func requireErrorText(t *testing.T, what string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("%v: %v; want %q", what, err, want)
	}
}
