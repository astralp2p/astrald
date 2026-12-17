package apphost

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// mintAuth signs and indexes as registerAuth does. It allows
// ApproveAppRegistrationAction to every identity in approvers, and to the
// actors the host clause of host allows.
type mintAuth struct {
	registerAuth
	host      *Module
	approvers []*astral.Identity
}

func (a mintAuth) Authorize(ctx *astral.Context, action auth.ActionObject) bool {
	approve, ok := action.(*apphost.ApproveAppRegistrationAction)
	return ok && (slices.ContainsFunc(a.approvers, approve.Actor().IsEqual) || a.host.AuthorizeApproveAppRegistration(ctx, approve))
}

// minter returns the module of host self with register_self_approve in its
// default state, whose SwarmState is v and whose auth lets approvers approve
// every registration. It records the writes of minting into the steps it
// returns.
func minter(t *testing.T, self *astral.Identity, v *answerView, approvers ...*astral.Identity) (*Module, *registerSteps) {
	t.Helper()
	mod := hostModule(t, self, defaultConfig().RegisterSelfApprove, v.entries...)
	steps := &registerSteps{}
	mod.Auth = mintAuth{registerAuth: registerAuth{steps: steps}, host: mod, approvers: approvers}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}
	return mod, steps
}

// mints runs the reactor of mod over v once and returns the contracts it
// writes.
func mints(t *testing.T, mod *Module, v *answerView) []*auth.SignedContract {
	t.Helper()
	out, err := usermod.ReactOn(mod.mintApp).React(astral.NewContext(nil), v)
	if err != nil {
		t.Fatalf("react: %v", err)
	}
	var minted []*auth.SignedContract
	for _, obj := range out {
		sc, ok := obj.(*auth.SignedContract)
		if !ok {
			t.Fatalf("wrote %v; want only contracts", obj)
		}
		minted = append(minted, sc)
	}
	return minted
}

// requireMinted fails unless minted holds exactly one contract per request in
// want, in order, each naming its request.
func requireMinted(t *testing.T, minted []*auth.SignedContract, want ...astral.Object) {
	t.Helper()
	if len(minted) != len(want) {
		t.Fatalf("minted %d apps; want %d", len(minted), len(want))
	}
	for i, sc := range minted {
		if id := entryID(t, want[i]); sc.RequestID == nil || !sc.RequestID.IsEqual(id) {
			t.Fatalf("minted an app for request %v; want %v", sc.RequestID, id)
		}
	}
}

// approvalBy returns the stored Approval of the request req by issuer.
func approvalBy(t *testing.T, issuer *astral.Identity, req astral.Object) *userapi.SignedApproval {
	t.Helper()
	return &userapi.SignedApproval{Approval: userapi.NewApproval(issuer, entryID(t, req))}
}

// TestReactorSignsHostedAppWithRequestID: the reactor answers an approved
// registration of this node with a contract that names the request, has this
// node as issuer, and has as subject a new app that signed it.
func TestReactorSignsHostedAppWithRequestID(t *testing.T) {
	self, privileged := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{req, approvalBy(t, privileged, req)}}
	mod, _ := minter(t, self, v, privileged)

	minted := mints(t, mod, v)
	requireMinted(t, minted, req)
	sc := minted[0]
	if !sc.Issuer.IsEqual(self) || sc.Subject.IsZero() || sc.Subject.IsEqual(self) || sc.Subject.IsEqual(privileged) {
		t.Fatalf("minted a contract from %v to %v; want from %v to a new app", sc.Issuer, sc.Subject, self)
	}
	if err := secp256k1mod.VerifyASN1(secp256k1api.FromIdentity(sc.Subject), sc.Contract.SignableHash(), sc.SubjectSig); err != nil {
		t.Fatalf("the app's signature does not verify: %v", err)
	}
}

// TestStoreAppContractHostedApp: storeAppContract signs with the key a contract
// from this node to the key's identity that permits HostedAppAction alone and
// names the request it is given, and indexes the contract after the key is
// stored and indexed. Salvaged from #655.
func TestStoreAppContractHostedApp(t *testing.T) {
	steps := &registerSteps{}
	mod := serveAppsRegistrar(t)
	mod.Auth = registerAuth{steps: steps}
	mod.Crypto = registerKeys{steps: steps}
	mod.Objects = registerStore{steps: steps}
	key := secp256k1api.New()
	guestID := secp256k1api.Identity(secp256k1api.PublicKey(key))
	requestID := entryID(t, registrationFiledBy(mod.node.Identity()))

	sc, err := mod.storeAppContract(astral.NewContext(nil), key, requestID)
	if err != nil {
		t.Fatalf("storeAppContract: %v", err)
	}

	if !sc.Issuer.IsEqual(mod.node.Identity()) || !sc.Subject.IsEqual(guestID) {
		t.Fatalf("signed a contract from %v to %v; want from %v to %v", sc.Issuer, sc.Subject, mod.node.Identity(), guestID)
	}
	if len(sc.Permits) != 1 || sc.Permits[0].Action != astral.String8(apphost.HostedAppAction{}.ObjectType()) {
		t.Fatalf("the contract permits %v; want HostedAppAction alone", sc.Permits)
	}
	if sc.RequestID == nil || !sc.RequestID.IsEqual(requestID) {
		t.Fatalf("the contract names request %v; want %v", sc.RequestID, requestID)
	}
	if err := secp256k1mod.VerifyASN1(secp256k1api.PublicKey(key), sc.Contract.SignableHash(), sc.SubjectSig); err != nil {
		t.Fatalf("the subject signature does not verify against the key: %v", err)
	}
	if want := []string{stepStoreKey, stepIndexKey, stepIndexRelay}; !slices.Equal(steps.taken(), want) {
		t.Fatalf("storeAppContract took steps %q; want %q", steps.taken(), want)
	}
}

// TestMintRetriesAfterAFailedKeyWrite: a pass whose store of the app's key
// fails returns the error and leaves the request with no result, since the
// hosted_app contract is not indexed; the next pass, with a working store, mints
// the app and returns its hosted_app contract, which names the request.
func TestMintRetriesAfterAFailedKeyWrite(t *testing.T) {
	self, privileged := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{req, approvalBy(t, privileged, req)}}
	mod, steps := minter(t, self, v, privileged)
	steps.keyErr = errors.New("disk full")

	out, err := usermod.ReactOn(mod.mintApp).React(astral.NewContext(nil), v)
	if err == nil || len(out) != 0 {
		t.Fatalf("a pass with a failing key store answered %v, %v; want an error and no result", out, err)
	}
	if got := steps.taken(); slices.Contains(got, stepIndexRelay) {
		t.Fatalf("a failed key store took steps %q; want no hosted_app contract indexed", got)
	}

	steps.mu.Lock()
	steps.keyErr = nil
	steps.mu.Unlock()
	requireMinted(t, mints(t, mod, v), req)
}

// TestOnlyOwnRequestsAreAnswered: of two approved registrations, the reactor
// mints the app of the one this node filed, and nothing for the one another
// host filed.
func TestOnlyOwnRequestsAreAnswered(t *testing.T) {
	self, other, privileged := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	foreign, own := registrationFiledBy(other), registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{
		foreign, own, approvalBy(t, privileged, foreign), approvalBy(t, privileged, own),
	}}
	mod, _ := minter(t, self, v, privileged)

	requireMinted(t, mints(t, mod, v), own)
}

// TestApprovalOfOneRequestMintsOnlyIt: of two registrations this node filed,
// an Approval of one mints the app of that one alone. The app's contract is
// the result of its own request only: once the other request is approved, a
// pass mints the app of the other request, and no second app of the first.
func TestApprovalOfOneRequestMintsOnlyIt(t *testing.T) {
	self, privileged := astral.GenerateIdentity(), astral.GenerateIdentity()
	approved, other := registrationFiledBy(self), registrationFiledBy(self)
	other.Name = "other app"
	v := &answerView{entries: []astral.Object{approved, other, approvalBy(t, privileged, approved)}}
	mod, _ := minter(t, self, v, privileged)

	minted := mints(t, mod, v)
	requireMinted(t, minted, approved)

	v.entries = append(v.entries, minted[0], approvalBy(t, privileged, other))
	requireMinted(t, mints(t, mod, v), other)
}

// TestApprovalByUnauthorizedMemberIsStoredAndIgnored: an Approval whose issuer
// auth refuses mints nothing, and does not keep a later Approval of a
// Privileged node from minting the app.
func TestApprovalByUnauthorizedMemberIsStoredAndIgnored(t *testing.T) {
	self, member, privileged := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{req, approvalBy(t, member, req)}}
	mod, steps := minter(t, self, v, privileged)

	requireMinted(t, mints(t, mod, v))
	if got := steps.taken(); len(got) != 0 {
		t.Fatalf("an unauthorized Approval took steps %q; want none", got)
	}

	v.entries = append(v.entries, approvalBy(t, privileged, req))
	requireMinted(t, mints(t, mod, v), req)
}

// TestApprovalByPrivilegedNodeMintsOnce: two Approvals auth allows mint one
// app, and a pass over the set that holds the app's contract mints no other.
func TestApprovalByPrivilegedNodeMintsOnce(t *testing.T) {
	self, privileged, swarmUser := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{req, approvalBy(t, privileged, req), approvalBy(t, swarmUser, req)}}
	mod, _ := minter(t, self, v, privileged, swarmUser)

	minted := mints(t, mod, v)
	requireMinted(t, minted, req)

	v.entries = append(v.entries, minted[0])
	requireMinted(t, mints(t, mod, v))
}

// TestApprovalByExpelledPrivilegedIsIgnored: the Approval of a node the set
// expels mints nothing, even where auth would allow its issuer.
func TestApprovalByExpelledPrivilegedIsIgnored(t *testing.T) {
	self, privileged := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{req, approvalBy(t, privileged, req)}, expelled: []*astral.Identity{privileged}}
	mod, _ := minter(t, self, v, privileged)

	requireMinted(t, mints(t, mod, v))
}

// TestApprovalByHostWithSwitchOffIsIgnored: with register_self_approve in its
// default state, off, the host's own Approval of its registration mints
// nothing, since the switch is read when the Approval is. With the switch on,
// the same Approval mints the app.
func TestApprovalByHostWithSwitchOffIsIgnored(t *testing.T) {
	self := astral.GenerateIdentity()
	req := registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{req, approvalBy(t, self, req)}}

	mod, _ := minter(t, self, v)
	requireMinted(t, mints(t, mod, v))

	mod.config.RegisterSelfApprove = true
	requireMinted(t, mints(t, mod, v), req)
}

// TestRegistrationOfExpelledFilerNotActedOn: once the set expels this node,
// an approved registration it filed mints nothing.
func TestRegistrationOfExpelledFilerNotActedOn(t *testing.T) {
	self, privileged := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{req, approvalBy(t, privileged, req)}, expelled: []*astral.Identity{self}}
	mod, _ := minter(t, self, v, privileged)

	requireMinted(t, mints(t, mod, v))
}

// TestReactorLeavesAnExpiredRequest: an approved registration whose Timeout
// has passed mints nothing.
func TestReactorLeavesAnExpiredRequest(t *testing.T) {
	self, privileged := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(self)
	req.FiledAt = astral.Time(time.Now().Add(-2 * userapi.RequestTimeout))
	req.Timeout = userapi.RequestDeadline(req.FiledAt)
	v := &answerView{entries: []astral.Object{req, approvalBy(t, privileged, req)}}
	mod, _ := minter(t, self, v, privileged)

	requireMinted(t, mints(t, mod, v))
}

// TestReactorReadsEntriesThatNameNoRequest: an Approval and a contract that
// name no request, which admission lets in, neither stop the pass nor count
// for the request.
func TestReactorReadsEntriesThatNameNoRequest(t *testing.T) {
	self, privileged := astral.GenerateIdentity(), astral.GenerateIdentity()
	req := registrationFiledBy(self)
	v := &answerView{entries: []astral.Object{
		req,
		&auth.SignedContract{Contract: &auth.Contract{Issuer: privileged, Subject: self}},
		&userapi.SignedApproval{Approval: userapi.NewApproval(privileged, nil)},
		approvalBy(t, privileged, req),
	}}
	mod, _ := minter(t, self, v, privileged)

	requireMinted(t, mints(t, mod, v), req)
}
