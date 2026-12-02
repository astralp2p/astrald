package user

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/lib/policyconf"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
)

// racingAuth is the auth module user.accept_membership reaches. VerifyIssuer
// holds every caller until all of them are past the op's first claim
// check, so the invitations reach the claim together.
type racingAuth struct {
	*claimAuth
	arrived sync.WaitGroup
}

func (a *racingAuth) VerifyIssuer(sc *auth.SignedContract) error {
	a.arrived.Done()
	a.arrived.Wait()
	return secp256k1sig.VerifyASN1(secp256k1.FromIdentity(sc.Issuer), sc.SignableHash(), sc.IssuerSig)
}

func (a *racingAuth) IndexContract(*astral.Context, *auth.SignedContract) error { return nil }

// invitation is a node contract from a fresh user to nodeID with the user's
// signature.
func invitation(t *testing.T, nodeID *astral.Identity) (*auth.Contract, *crypto.Signature, *astral.Identity) {
	t.Helper()

	userKey := secp256k1.New()
	userID := secp256k1.Identity(secp256k1.PublicKey(userKey))
	contract, err := user.NewNodeContract(userID, nodeID, false, 24*time.Hour)
	if err != nil {
		t.Fatalf("contract: %v", err)
	}
	sig, err := secp256k1sig.SignASN1(userKey, (&auth.SignedContract{Contract: contract}).SignableHash())
	if err != nil {
		t.Fatalf("issuer sig: %v", err)
	}
	return contract, sig, userID
}

// routeInvitation sends one invitation to user.accept_membership, as astral-go's
// client does, and answers what the op wrote once it returned.
//
// why t.Errorf: it runs on a goroutine of its own, where t.Fatal is not allowed.
func routeInvitation(t *testing.T, mod *Module, nodeID *astral.Identity, contract *auth.Contract, sig *crypto.Signature) *answerWriter {
	op, err := routing.NewOp(mod.OpAcceptMembership)
	if err != nil {
		t.Errorf("new op: %v", err)
		return nil
	}
	reports := make(chan *routing.Report, 1)
	op.LogFunc = func(r *routing.Report) { reports <- r }

	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	defer cancel()

	w := &answerWriter{}
	q := query.New(astral.GenerateIdentity(), nodeID, user.OpAcceptMembership, nil)
	requester, err := op.RouteQuery(ctx, astral.Launch(q), w)
	if err != nil {
		t.Errorf("route: %v", err)
		return nil
	}
	defer requester.Close()
	sender := channel.NewSender(requester)
	if err = sender.Send(contract); err == nil {
		err = sender.Send(sig)
	}
	if err != nil {
		t.Errorf("send invitation: %v", err)
		return nil
	}

	select {
	case <-reports:
	case <-time.After(10 * time.Second):
		t.Error("the op never returned")
	}
	return w
}

// Of invitations that all pass the first claim check, exactly one is answered
// with the subject signature and becomes the active contract; every other is
// refused with user.ErrAlreadyClaimed.
func TestAcceptMembershipConcurrentInvitationsClaimOnce(t *testing.T) {
	const n = 8

	f := newBootstrapFixture()
	ra := &racingAuth{claimAuth: f.auth}
	ra.arrived.Add(n)
	f.mod.Auth = ra
	f.mod.db = singleConnDB(t)
	f.mod.log = log.New(nil)
	f.mod.file.Policies.SwarmInvite = policyconf.Setting{Mode: policyconf.AcceptAll}

	users := make([]*astral.Identity, n)
	answers := make([]*answerWriter, n)
	var wg sync.WaitGroup
	for i := range n {
		contract, sig, userID := invitation(t, f.nodeID)
		users[i] = userID
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = routeInvitation(t, f.mod, f.nodeID, contract, sig)
		}()
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}

	var winner *astral.Identity
	for i, w := range answers {
		objs := w.objects(t)
		if len(objs) != 1 {
			t.Fatalf("invitation %d answered %v, want one object", i, objs)
		}
		switch a := objs[0].(type) {
		case *crypto.Signature:
			if winner != nil {
				t.Fatalf("invitations of %v and %v were both signed", winner, users[i])
			}
			winner = users[i]
		case astral.Error:
			if a.Error() != user.ErrAlreadyClaimed.Error() {
				t.Fatalf("invitation %d refused as %q, want %q", i, a, user.ErrAlreadyClaimed)
			}
		default:
			t.Fatalf("invitation %d answered %T", i, a)
		}
	}

	if winner == nil {
		t.Fatal("no invitation was signed")
	}
	if ac := f.mod.ActiveContract(); ac == nil || !ac.Issuer.IsEqual(winner) {
		t.Fatalf("the active contract is %v, want the signed invitation of %v", ac, winner)
	}
	if got := len(f.objects.objects()); got != 1 {
		t.Fatalf("%d contracts stored, want the winner's alone", got)
	}
}

// acceptMembershipAuth is the auth module of an invited node whose issuer check
// fails with verifyErr and whose subject signature fails with signErr, when set.
// Every other method of the embedded claimAuth panics on its nil module.
type acceptMembershipAuth struct {
	*claimAuth
	verifyErr error
	signErr   error
}

func (a *acceptMembershipAuth) VerifyIssuer(sc *auth.SignedContract) error {
	if a.verifyErr != nil {
		return a.verifyErr
	}
	return secp256k1sig.VerifyASN1(secp256k1.FromIdentity(sc.Issuer), sc.SignableHash(), sc.IssuerSig)
}

func (a *acceptMembershipAuth) SignSubject(ctx *astral.Context, sc *auth.SignedContract) (*crypto.Signature, error) {
	if a.signErr != nil {
		return nil, a.signErr
	}
	return a.claimAuth.SignSubject(ctx, sc)
}

// acceptMembershipFixture is an unclaimed node whose auth module is a and whose
// invite policy is the zero-value config, reject_all.
func acceptMembershipFixture(a *acceptMembershipAuth) *bootstrapFixture {
	f := newBootstrapFixture()
	a.claimAuth = f.auth
	f.mod.Auth = a
	f.mod.log = log.New(nil)
	return f
}

// onlyRefusalText fails unless objs is one error and answers its text.
// note: the accept_membership, request_membership and new_node_contract tests share it.
func onlyRefusalText(t *testing.T, objs []astral.Object) string {
	t.Helper()
	if len(objs) != 1 {
		t.Fatalf("answered %v; want one error", objs)
	}
	e, ok := objs[0].(astral.Error)
	if !ok {
		t.Fatalf("answered %T; want an error", objs[0])
	}
	return e.Error()
}

// TestAcceptMembershipRefusesAClaimedNode: a node that holds an active contract
// answers user.ErrAlreadyClaimed before it reads the contract, and keeps its
// contract.
func TestAcceptMembershipRefusesAClaimedNode(t *testing.T) {
	issuer := astral.GenerateIdentity()
	mod := claimedModule(t, issuer)
	nodeID := astral.GenerateIdentity()
	mod.node = &identityNode{id: nodeID}

	// note: no contract is sent; an op that read one would answer the EOF.
	objs, err := routeOp(t, mod.OpAcceptMembership, query.New(astral.GenerateIdentity(), nodeID, user.OpAcceptMembership, nil), "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := onlyRefusalText(t, objs), user.ErrAlreadyClaimed.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if ac := mod.ActiveContract(); ac == nil || !ac.Issuer.IsEqual(issuer) {
		t.Fatalf("the active contract is %v; want the contract of %v", ac, issuer)
	}
}

// TestAcceptMembershipRejectsAnInvalidContract: a contract that does not make
// this node a swarm member for at least MinimalContractLength is answered
// auth.ErrInvalidContract, and the node stays unclaimed.
func TestAcceptMembershipRejectsAnInvalidContract(t *testing.T) {
	cases := []struct {
		name     string
		contract func(issuer, nodeID *astral.Identity) (*auth.Contract, error)
	}{
		{"zero subject", func(issuer, _ *astral.Identity) (*auth.Contract, error) {
			return user.NewNodeContract(issuer, nil, false, 24*time.Hour)
		}},
		{"subject is another node", func(issuer, _ *astral.Identity) (*auth.Contract, error) {
			return user.NewNodeContract(issuer, astral.GenerateIdentity(), false, 24*time.Hour)
		}},
		{"issuer is the subject", func(_, nodeID *astral.Identity) (*auth.Contract, error) {
			return user.NewNodeContract(nodeID, nodeID, false, 24*time.Hour)
		}},
		{"no swarm membership permit", func(issuer, nodeID *astral.Identity) (*auth.Contract, error) {
			return &auth.Contract{Issuer: issuer, Subject: nodeID, ExpiresAt: astral.Time(time.Now().Add(24 * time.Hour))}, nil
		}},
		{"expires within MinimalContractLength", func(issuer, nodeID *astral.Identity) (*auth.Contract, error) {
			return user.NewNodeContract(issuer, nodeID, false, 30*time.Minute)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := acceptMembershipFixture(&acceptMembershipAuth{})
			contract, err := c.contract(astral.GenerateIdentity(), f.nodeID)
			if err != nil {
				t.Fatalf("contract: %v", err)
			}

			objs, err := routeOp(t, f.mod.OpAcceptMembership, query.New(astral.GenerateIdentity(), f.nodeID, user.OpAcceptMembership, nil), "", contract)
			if err != nil {
				t.Fatalf("route: %v", err)
			}

			if got, want := onlyRefusalText(t, objs), auth.ErrInvalidContract.Error(); got != want {
				t.Fatalf("answered %q; want %q", got, want)
			}
			if ac := f.mod.ActiveContract(); ac != nil {
				t.Fatalf("the active contract is %v; want none", ac)
			}
		})
	}
}

// TestAcceptMembershipRefusesTheIssuersBan: a node that holds the issuer's ban
// on itself answers user.ErrExpelled and sends no subject signature.
func TestAcceptMembershipRefusesTheIssuersBan(t *testing.T) {
	f := acceptMembershipFixture(&acceptMembershipAuth{})
	f.mod.file.Policies.SwarmInvite = policyconf.Setting{Mode: policyconf.AcceptAll}
	contract, _, issuer := invitation(t, f.nodeID)
	if err := f.mod.db.StoreExpulsion(sampleSigned(issuer, f.nodeID)); err != nil {
		t.Fatalf("store ban: %v", err)
	}

	// why the contract alone: the op refuses before it reads the issuer
	// signature, so a second write would race the op closing the connection.
	objs, err := routeOp(t, f.mod.OpAcceptMembership, query.New(issuer, f.nodeID, user.OpAcceptMembership, nil), "", contract)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := onlyRefusalText(t, objs), user.ErrExpelled.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if ac := f.mod.ActiveContract(); ac != nil {
		t.Fatalf("the active contract is %v; want none", ac)
	}
}

// TestAcceptMembershipAnswersTheVerifyIssuerError: an invitation whose issuer
// signature fails verification is answered that error before the invite
// policy decides.
func TestAcceptMembershipAnswersTheVerifyIssuerError(t *testing.T) {
	verifyErr := errors.New("issuer signature does not verify")
	f := acceptMembershipFixture(&acceptMembershipAuth{verifyErr: verifyErr})
	contract, sig, _ := invitation(t, f.nodeID)

	w := routeInvitation(t, f.mod, f.nodeID, contract, sig)
	if w == nil {
		t.FailNow()
	}

	// note: the reject_all policy answers user.ErrInvitationDeclined, so the
	// verification error proves the policy was not asked.
	if got, want := onlyRefusalText(t, w.objects(t)), verifyErr.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if ac := f.mod.ActiveContract(); ac != nil {
		t.Fatalf("the active contract is %v; want none", ac)
	}
}

// TestAcceptMembershipDeclinesUnderRejectAll: a valid invitation under the
// zero-value invite policy is answered user.ErrInvitationDeclined, and the node
// stays unclaimed.
func TestAcceptMembershipDeclinesUnderRejectAll(t *testing.T) {
	f := acceptMembershipFixture(&acceptMembershipAuth{})
	contract, sig, _ := invitation(t, f.nodeID)

	w := routeInvitation(t, f.mod, f.nodeID, contract, sig)
	if w == nil {
		t.FailNow()
	}

	if got, want := onlyRefusalText(t, w.objects(t)), user.ErrInvitationDeclined.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if ac := f.mod.ActiveContract(); ac != nil {
		t.Fatalf("the active contract is %v; want none", ac)
	}
}

// TestAcceptMembershipDeclinesAnUnresolvedDelegate: an invite policy delegate
// whose identity the directory cannot resolve decides nothing, so a valid
// invitation is answered user.ErrInvitationDeclined.
func TestAcceptMembershipDeclinesAnUnresolvedDelegate(t *testing.T) {
	f := acceptMembershipFixture(&acceptMembershipAuth{})
	f.mod.Dir = &namedDir{}
	f.mod.file.Policies.SwarmInvite = policyconf.Setting{Delegate: &policyconf.DelegateSetting{Identity: "cp", Operation: "cp.approve_invite"}}
	contract, sig, _ := invitation(t, f.nodeID)

	w := routeInvitation(t, f.mod, f.nodeID, contract, sig)
	if w == nil {
		t.FailNow()
	}

	if got, want := onlyRefusalText(t, w.objects(t)), user.ErrInvitationDeclined.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if ac := f.mod.ActiveContract(); ac != nil {
		t.Fatalf("the active contract is %v; want none", ac)
	}
}

// TestAcceptMembershipAnswersTheSignSubjectError: an accepted invitation the
// node fails to sign is answered that error; the node stays unclaimed and
// stores nothing.
func TestAcceptMembershipAnswersTheSignSubjectError(t *testing.T) {
	signErr := errors.New("node key unavailable")
	f := acceptMembershipFixture(&acceptMembershipAuth{signErr: signErr})
	f.mod.file.Policies.SwarmInvite = policyconf.Setting{Mode: policyconf.AcceptAll}
	contract, sig, _ := invitation(t, f.nodeID)

	w := routeInvitation(t, f.mod, f.nodeID, contract, sig)
	if w == nil {
		t.FailNow()
	}

	if got, want := onlyRefusalText(t, w.objects(t)), signErr.Error(); got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if ac := f.mod.ActiveContract(); ac != nil {
		t.Fatalf("the active contract is %v; want none", ac)
	}
	if n := len(f.objects.objects()); n != 0 {
		t.Fatalf("%d objects stored; want none", n)
	}
}
