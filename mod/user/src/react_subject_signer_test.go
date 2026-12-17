package user

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/services"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// nodeKey is a fake signer over a node key. It counts the signatures it
// makes.
type nodeKey struct {
	key   *crypto.PrivateKey
	signs int
}

func (k *nodeKey) sign(_ *astral.Context, obj crypto.SignableTextObject) (*crypto.Signature, error) {
	k.signs++
	return secp256k1mod.SignASN1(k.key, obj.SignableHash())
}

// expelView is a fakeView that expels the identities in expelled.
type expelView struct {
	fakeView
	expelled []*astral.Identity
}

func (v *expelView) Expelled(id *astral.Identity) bool {
	return slices.ContainsFunc(v.expelled, id.IsEqual)
}

// signerFixture is a subjectSigner of a node that signs with key, over a
// fake view.
type signerFixture struct {
	key    *nodeKey
	node   *astral.Identity
	view   *expelView
	signer *subjectSigner
}

func newSignerFixture() *signerFixture {
	key := &nodeKey{key: secp256k1api.New()}
	f := &signerFixture{key: key, node: secp256k1api.Identity(secp256k1api.PublicKey(key.key)), view: &expelView{}}
	f.signer = f.restart()
	return f
}

// restart returns a new subjectSigner of the node, as a restarted node builds.
func (f *signerFixture) restart() *subjectSigner {
	return &subjectSigner{node: f.node, sign: f.key.sign}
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
	r := userapi.NewContractRequest(filer, identity, permits)
	return f.add(t, &userapi.SignedContractRequest{ContractRequest: r, FiledBySig: validSig()})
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
func (f *signerFixture) propose(t *testing.T, subject *astral.Identity, requestID *astral.ObjectID) *userapi.SignedContractProposal {
	t.Helper()
	return f.proposeContract(t, answer(astral.GenerateIdentity(), subject, requestID, seeObjects))
}

// proposeContract adds a proposal of c by a new member.
func (f *signerFixture) proposeContract(t *testing.T, c *auth.Contract) *userapi.SignedContractProposal {
	t.Helper()
	p := &userapi.SignedContractProposal{
		ContractProposal: &userapi.ContractProposal{Contract: c, ProposedBy: astral.GenerateIdentity()},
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
func requireSignature(t *testing.T, out []astral.Object, p *userapi.SignedContractProposal, signer *astral.Identity) {
	t.Helper()
	if len(out) != 1 {
		t.Fatalf("React returned %v entries, want one signature", len(out))
	}
	s, ok := out[0].(*userapi.ContractSignature)
	if !ok {
		t.Fatalf("React returned a %v, want a signature", out[0].ObjectType())
	}
	if !s.ProposalID.IsEqual(mustID(t, p)) || !s.Signer.IsEqual(signer) {
		t.Errorf("signature of %v on %v, want of %v on %v", s.Signer, s.ProposalID, signer, mustID(t, p))
	}
	if err := secp256k1mod.VerifyASN1(secp256k1api.FromIdentity(signer), p.Contract.SignableHash(), s.Sig); err != nil {
		t.Errorf("the signature does not verify against the contract body: %v", err)
	}
}

// TestSignsOnlyProposalOfOwnRequest: the node signs, as the subject, a
// proposal that answers a ContractRequest it filed, names it as the subject
// and not as the issuer, and permits only actions the request asks for, and
// no other proposal: not as the app the request asks for, nor as the user.
func TestSignsOnlyProposalOfOwnRequest(t *testing.T) {
	cases := []struct {
		name    string
		propose func(t *testing.T, f *signerFixture) (subject *astral.Identity, p *userapi.SignedContractProposal)
	}{
		{"no request", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
			return nil, f.propose(t, f.node, nil)
		}},
		{"request not in the set", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
			return nil, f.propose(t, f.node, mustID(t, astral.NewString8("not a request")))
		}},
		{"subject the request does not name", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
			r := f.file(t, f.node, astral.GenerateIdentity())
			return nil, f.propose(t, astral.GenerateIdentity(), r)
		}},
		{"subject is the user", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
			userID := astral.GenerateIdentity()
			return nil, f.propose(t, userID, f.file(t, f.node, userID))
		}},
		{"subject is the app the request names", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
			app := astral.GenerateIdentity()
			return nil, f.propose(t, app, f.file(t, f.node, app))
		}},
		{"action the request does not ask for", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
			r := f.file(t, f.node, astral.GenerateIdentity())
			return nil, f.proposeContract(t, answer(astral.GenerateIdentity(), f.node, r, seeObjects, storeObjects))
		}},
		{"management permit the request does not ask for", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
			r := f.file(t, f.node, astral.GenerateIdentity())
			return nil, f.proposeContract(t, answer(astral.GenerateIdentity(), f.node, r, userapi.ManageSwarmAction{}.ObjectType()))
		}},
		{"issuer is the subject, the node", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
			r := f.file(t, f.node, astral.GenerateIdentity())
			return nil, f.proposeContract(t, answer(f.node, f.node, r, seeObjects))
		}},
		{"issuer is the subject, a hosted app", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
			app := astral.GenerateIdentity()
			return nil, f.proposeContract(t, answer(app, app, f.file(t, f.node, app), seeObjects))
		}},
		{"subject is the filer", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
			return f.node, f.propose(t, f.node, f.file(t, f.node, astral.GenerateIdentity()))
		}},
		{"some of the actions the request asks for", func(t *testing.T, f *signerFixture) (*astral.Identity, *userapi.SignedContractProposal) {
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
				if len(out) != 0 || f.key.signs != 0 {
					t.Errorf("React returned %v and signed %v times, want nothing", out, f.key.signs)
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
	if f.key.signs != 1 {
		t.Errorf("the node signed %v times, want once", f.key.signs)
	}
}

// TestOtherSignaturesDoNotStopSigning: only a signature of the subject on the
// proposal ends the rule. The issuer's signature on it, which the approver
// writes with the proposal, and a signature of the node on another proposal
// do not.
func TestOtherSignaturesDoNotStopSigning(t *testing.T) {
	cases := []struct {
		name   string
		signed func(t *testing.T, f *signerFixture, p *userapi.SignedContractProposal) (signer *astral.Identity, proposal *userapi.SignedContractProposal)
	}{
		{"the issuer on this proposal", func(t *testing.T, f *signerFixture, p *userapi.SignedContractProposal) (*astral.Identity, *userapi.SignedContractProposal) {
			return p.Contract.Issuer, p
		}},
		{"the node on another proposal", func(t *testing.T, f *signerFixture, p *userapi.SignedContractProposal) (*astral.Identity, *userapi.SignedContractProposal) {
			return f.node, f.propose(t, f.node, p.Contract.RequestID)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSignerFixture()
			p := f.propose(t, f.node, f.file(t, f.node, astral.GenerateIdentity()))
			signer, signed := tc.signed(t, f, p)
			f.add(t, &userapi.ContractSignature{ProposalID: mustID(t, signed), Signer: signer, Sig: validSig()})

			requireSignature(t, f.react(t, f.signer), p, f.node)
		})
	}
}

// TestSubjectSignerRefusesProposalDroppingAConstraint: the node signs a
// proposal that carries the discovery scope its request names, at another
// delegation, and no proposal that drops the scope or names another one.
func TestSubjectSignerRefusesProposalDroppingAConstraint(t *testing.T) {
	cases := []struct {
		name        string
		constraints *astral.Bundle
		signs       bool
	}{
		{"the scope of the request", discoveryScope(t, "player"), true},
		{"no scope", nil, false},
		{"another scope", discoveryScope(t, "storage"), false},
	}
	discovery := astral.String8(services.ServiceDiscoveryAction{}.ObjectType())
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSignerFixture()
			permits := []*auth.Permit{{Action: discovery, Constraints: discoveryScope(t, "player")}}
			r := userapi.NewContractRequest(f.node, astral.GenerateIdentity(), permits)
			id := f.add(t, &userapi.SignedContractRequest{ContractRequest: r, FiledBySig: validSig()})
			c := answer(astral.GenerateIdentity(), f.node, id)
			c.Permits = []*auth.Permit{{Action: discovery, Constraints: tc.constraints, Delegation: 1}}
			p := f.proposeContract(t, c)

			out := f.react(t, f.signer)

			if !tc.signs {
				if len(out) != 0 || f.key.signs != 0 {
					t.Errorf("React returned %v and signed %v times, want nothing", out, f.key.signs)
				}
				return
			}
			requireSignature(t, out, p, f.node)
		})
	}
}

// discoveryScope returns constraints that hold one discovery scope, for
// service on any node.
func discoveryScope(t *testing.T, service string) *astral.Bundle {
	t.Helper()
	b := astral.NewBundle()
	rule := &services.DiscoveryRule{Services: []astral.String8{astral.String8(service)}}
	if err := b.Append(&services.DiscoveryScope{Rules: []*services.DiscoveryRule{rule}}); err != nil {
		t.Fatal(err)
	}
	return b
}

// TestIgnoresForeignAndJoinProposal: the node never signs a proposal that
// answers a request another node filed, nor one that answers a JoinRequest it
// carries, as the joiner or as itself.
func TestIgnoresForeignAndJoinProposal(t *testing.T) {
	f := newSignerFixture()
	f.propose(t, f.node, f.file(t, astral.GenerateIdentity(), f.node))

	joiner := astral.GenerateIdentity()
	now := astral.Time(time.Now())
	join := &userapi.SignedJoinRequest{
		JoinRequest: &userapi.JoinRequest{Joiner: joiner, Carrier: f.node, FiledAt: now, Timeout: userapi.RequestDeadline(now)},
		CarrierSig:  validSig(),
	}
	joinID := f.add(t, join)
	f.propose(t, joiner, joinID)
	f.propose(t, f.node, joinID)

	if out := f.react(t, f.signer); len(out) != 0 || f.key.signs != 0 {
		t.Errorf("React returned %v and signed %v times, want nothing", out, f.key.signs)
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
