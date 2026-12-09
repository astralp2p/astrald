package user

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// heldKeys is a fake signer over the keys it holds. It counts the signatures
// it makes.
type heldKeys struct {
	keys  map[string]*cryptoapi.PrivateKey
	signs int
}

// hold creates a key, holds it and returns its identity.
func (h *heldKeys) hold() *astral.Identity {
	key := secp256k1.New()
	id := secp256k1.Identity(secp256k1.PublicKey(key))
	h.keys[id.String()] = key
	return id
}

func (h *heldKeys) sign(_ *astral.Context, id *astral.Identity, obj cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	key, ok := h.keys[id.String()]
	if !ok {
		return nil, &cryptomod.ErrKeyNotHeld{}
	}
	h.signs++
	return secp256k1sig.SignASN1(key, obj.SignableHash())
}

// expelView is a fakeView that expels the identities in expelled.
type expelView struct {
	fakeView
	expelled []*astral.Identity
}

func (v *expelView) Expelled(id *astral.Identity) bool {
	return slices.ContainsFunc(v.expelled, id.IsEqual)
}

// signerFixture is a subjectSigner of a node whose key keys holds, over a
// fake view.
type signerFixture struct {
	keys   *heldKeys
	node   *astral.Identity
	user   *astral.Identity
	view   *expelView
	signer *subjectSigner
}

func newSignerFixture() *signerFixture {
	keys := &heldKeys{keys: map[string]*cryptoapi.PrivateKey{}}
	f := &signerFixture{keys: keys, node: keys.hold(), user: astral.GenerateIdentity(), view: &expelView{}}
	f.signer = f.restart()
	return f
}

// restart returns a new subjectSigner of the node, as a restarted node builds.
func (f *signerFixture) restart() *subjectSigner {
	return &subjectSigner{node: f.node, swarmUser: func() *astral.Identity { return f.user }, sign: f.keys.sign}
}

// add adds obj to the view and returns its ID.
func (f *signerFixture) add(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	f.view.entries = append(f.view.entries, obj)
	return mustID(t, obj)
}

var (
	seeObjects   = auth.SeeObjectsAction{}.ObjectType()
	storeObjects = auth.StoreObjectsAction{}.ObjectType()
)

// file adds a ContractRequest that filer files for identity, for SeeObjects.
func (f *signerFixture) file(t *testing.T, filer, identity *astral.Identity) *astral.ObjectID {
	t.Helper()
	return f.fileFor(t, filer, identity, seeObjects)
}

// fileFor adds a ContractRequest that filer files for identity, for actions.
func (f *signerFixture) fileFor(t *testing.T, filer, identity *astral.Identity, actions ...string) *astral.ObjectID {
	t.Helper()
	var permits []*auth.Permit
	for _, action := range actions {
		permits = append(permits, &auth.Permit{Action: astral.String8(action)})
	}
	r := user.NewContractRequest(filer, identity, permits)
	return f.add(t, &user.SignedContractRequest{ContractRequest: r, FiledBySig: validSig()})
}

// answer returns a contract from issuer to subject, for actions, that answers
// requestID.
func answer(issuer, subject *astral.Identity, requestID *astral.ObjectID, actions ...string) *auth.Contract {
	c := contractWith(issuer, subject, actions...).Contract
	c.RequestID = requestID
	return c
}

// propose adds a proposal, by a new member, of a contract from a new issuer
// to subject, for SeeObjects, that answers requestID.
func (f *signerFixture) propose(t *testing.T, subject *astral.Identity, requestID *astral.ObjectID) *user.SignedContractProposal {
	t.Helper()
	return f.proposeContract(t, answer(astral.GenerateIdentity(), subject, requestID, seeObjects))
}

// proposeContract adds a proposal of c by a new member.
func (f *signerFixture) proposeContract(t *testing.T, c *auth.Contract) *user.SignedContractProposal {
	t.Helper()
	p := &user.SignedContractProposal{
		ContractProposal: &user.ContractProposal{Contract: c, ProposedBy: astral.GenerateIdentity()},
		ProposedBySig:    validSig(),
	}
	f.add(t, p)
	return p
}

// react runs s over the view as the reactor loop does.
func (f *signerFixture) react(t *testing.T, s *subjectSigner) []astral.Object {
	t.Helper()
	out, err := usermod.ReactOn(s.react).React(astral.NewContext(nil), f.view)
	if err != nil {
		t.Fatalf("React: %v", err)
	}
	return out
}

// requireSignature checks that out is one signature of signer on the contract
// of p, and that it verifies against the contract body.
func requireSignature(t *testing.T, out []astral.Object, p *user.SignedContractProposal, signer *astral.Identity) {
	t.Helper()
	if len(out) != 1 {
		t.Fatalf("React returned %v entries, want one signature", len(out))
	}
	s, ok := out[0].(*user.ContractSignature)
	if !ok {
		t.Fatalf("React returned a %v, want a signature", out[0].ObjectType())
	}
	if !s.ProposalID.IsEqual(mustID(t, p)) || !s.Signer.IsEqual(signer) {
		t.Errorf("signature of %v on %v, want of %v on %v", s.Signer, s.ProposalID, signer, mustID(t, p))
	}
	if err := secp256k1sig.VerifyASN1(secp256k1.FromIdentity(signer), p.Contract.SignableHash(), s.Sig); err != nil {
		t.Errorf("the signature does not verify against the contract body: %v", err)
	}
}

// TestSignsOnlyProposalOfOwnRequest: the node signs, as the subject, a
// proposal that answers a ContractRequest it filed, names it or the identity
// the request asks for, other than the issuer, and permits only actions the
// request asks for, with a key it holds, and no other proposal.
func TestSignsOnlyProposalOfOwnRequest(t *testing.T) {
	cases := []struct {
		name    string
		propose func(t *testing.T, f *signerFixture) (subject *astral.Identity, p *user.SignedContractProposal)
	}{
		{"no request", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			return nil, f.propose(t, f.node, nil)
		}},
		{"request not in the set", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			return nil, f.propose(t, f.node, mustID(t, astral.NewString8("not a request")))
		}},
		{"subject the request does not name", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			r := f.file(t, f.node, f.keys.hold())
			return nil, f.propose(t, f.keys.hold(), r)
		}},
		{"subject is the user", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			f.user = f.keys.hold()
			return nil, f.propose(t, f.user, f.file(t, f.node, f.user))
		}},
		{"subject key not held", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			app := astral.GenerateIdentity()
			return nil, f.propose(t, app, f.file(t, f.node, app))
		}},
		{"action the request does not ask for", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			r := f.file(t, f.node, astral.GenerateIdentity())
			return nil, f.proposeContract(t, answer(astral.GenerateIdentity(), f.node, r, seeObjects, storeObjects))
		}},
		{"tier permit the request does not ask for", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			r := f.file(t, f.node, astral.GenerateIdentity())
			return nil, f.proposeContract(t, answer(astral.GenerateIdentity(), f.node, r, user.PrivilegedMemberAction{}.ObjectType()))
		}},
		{"issuer is the subject, the node", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			r := f.file(t, f.node, astral.GenerateIdentity())
			return nil, f.proposeContract(t, answer(f.node, f.node, r, seeObjects))
		}},
		{"issuer is the subject, a hosted app", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			app := f.keys.hold()
			return nil, f.proposeContract(t, answer(app, app, f.file(t, f.node, app), seeObjects))
		}},
		{"subject is the filer", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			return f.node, f.propose(t, f.node, f.file(t, f.node, astral.GenerateIdentity()))
		}},
		{"some of the actions the request asks for", func(t *testing.T, f *signerFixture) (*astral.Identity, *user.SignedContractProposal) {
			r := f.fileFor(t, f.node, astral.GenerateIdentity(), seeObjects, storeObjects)
			return f.node, f.proposeContract(t, answer(astral.GenerateIdentity(), f.node, r, storeObjects))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSignerFixture()
			subject, p := tc.propose(t, f)

			out := f.react(t, f.signer)

			if subject == nil {
				if len(out) != 0 || f.keys.signs != 0 {
					t.Errorf("React returned %v and signed %v times, want nothing", out, f.keys.signs)
				}
				return
			}
			requireSignature(t, out, p, subject)
		})
	}
}

// TestNeverSignsTwiceAfterRestart: a signature of the subject in the set ends
// the rule, so a restarted node signs the proposal no second time.
func TestNeverSignsTwiceAfterRestart(t *testing.T) {
	f := newSignerFixture()
	p := f.propose(t, f.node, f.file(t, f.node, astral.GenerateIdentity()))
	out := f.react(t, f.signer)
	requireSignature(t, out, p, f.node)
	f.add(t, out[0])

	if again := f.react(t, f.restart()); len(again) != 0 {
		t.Errorf("the restarted node returned %v, want nothing", again)
	}
	if f.keys.signs != 1 {
		t.Errorf("the node signed %v times, want once", f.keys.signs)
	}
}

// TestOtherSignaturesDoNotStopSigning: only a signature of the subject on the
// proposal ends the rule. The issuer's signature on it, which the approver
// writes with the proposal, and a signature of the node on another proposal
// do not.
func TestOtherSignaturesDoNotStopSigning(t *testing.T) {
	cases := []struct {
		name   string
		signed func(t *testing.T, f *signerFixture, p *user.SignedContractProposal) (signer *astral.Identity, proposal *user.SignedContractProposal)
	}{
		{"the issuer on this proposal", func(t *testing.T, f *signerFixture, p *user.SignedContractProposal) (*astral.Identity, *user.SignedContractProposal) {
			return p.Contract.Issuer, p
		}},
		{"the node on another proposal", func(t *testing.T, f *signerFixture, p *user.SignedContractProposal) (*astral.Identity, *user.SignedContractProposal) {
			return f.node, f.propose(t, f.node, p.Contract.RequestID)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSignerFixture()
			p := f.propose(t, f.node, f.file(t, f.node, astral.GenerateIdentity()))
			signer, signed := tc.signed(t, f, p)
			f.add(t, &user.ContractSignature{ProposalID: mustID(t, signed), Signer: signer, Sig: validSig()})

			requireSignature(t, f.react(t, f.signer), p, f.node)
		})
	}
}

// TestHostedAppKeySigns: the node signs as an app it hosts a proposal that
// answers the request it filed for the app.
func TestHostedAppKeySigns(t *testing.T) {
	f := newSignerFixture()
	app := f.keys.hold()
	p := f.propose(t, app, f.file(t, f.node, app))

	requireSignature(t, f.react(t, f.signer), p, app)
}

// TestIgnoresForeignAndJoinProposal: the node never signs a proposal that
// answers a request another node filed, nor one that answers a JoinRequest it
// carries, as the joiner or as itself, even with the subject's key at hand.
func TestIgnoresForeignAndJoinProposal(t *testing.T) {
	f := newSignerFixture()
	app := f.keys.hold()
	f.propose(t, app, f.file(t, astral.GenerateIdentity(), app))

	joiner := f.keys.hold()
	now := astral.Time(time.Now())
	join := &user.SignedJoinRequest{
		JoinRequest: &user.JoinRequest{Joiner: joiner, Carrier: f.node, Tier: user.TierMember, FiledAt: now, Timeout: user.RequestDeadline(now)},
		CarrierSig:  validSig(),
	}
	joinID := f.add(t, join)
	f.propose(t, joiner, joinID)
	f.propose(t, f.node, joinID)

	if out := f.react(t, f.signer); len(out) != 0 || f.keys.signs != 0 {
		t.Errorf("React returned %v and signed %v times, want nothing", out, f.keys.signs)
	}
}

// TestIgnoresProposalProposedByExpelledMember: a proposal of an expelled
// member stays in the set and is not signed; the same proposal is signed
// once its proposer is not expelled.
func TestIgnoresProposalProposedByExpelledMember(t *testing.T) {
	f := newSignerFixture()
	p := f.propose(t, f.node, f.file(t, f.node, astral.GenerateIdentity()))
	f.view.expelled = []*astral.Identity{p.ProposedBy}

	if out := f.react(t, f.signer); len(out) != 0 {
		t.Fatalf("React returned %v for the proposal of an expelled member, want nothing", out)
	}

	f.view.expelled = nil
	requireSignature(t, f.react(t, f.signer), p, f.node)
}
