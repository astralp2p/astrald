package user

import (
	"bytes"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
)

// heldKeys is a fake signer over the keys it holds.
type heldKeys struct {
	keys map[string]*crypto.PrivateKey
}

// hold creates a key, holds it and returns its identity.
func (h *heldKeys) hold() *astral.Identity {
	key := secp256k1api.New()
	id := secp256k1api.Identity(secp256k1api.PublicKey(key))
	h.keys[id.String()] = key
	return id
}

// sign signs obj with the key of id, and fails t when the key is not held.
func (h *heldKeys) sign(t *testing.T, id *astral.Identity, obj crypto.SignableTextObject) *crypto.Signature {
	t.Helper()
	key, ok := h.keys[id.String()]
	if !ok {
		t.Fatalf("key of %v not held", id)
	}
	sig, err := secp256k1mod.SignASN1(key, obj.SignableHash())
	if err != nil {
		t.Fatalf("sign as %v: %v", id, err)
	}
	return sig
}

// assemblyFixture is a proposal of a contract whose parties' keys keys
// holds, in a fake view.
type assemblyFixture struct {
	keys *heldKeys
	view *expelView
	p    *user.SignedContractProposal
}

func newAssemblyFixture() *assemblyFixture {
	keys := &heldKeys{keys: map[string]*crypto.PrivateKey{}}
	issuer := keys.hold()
	p := &user.SignedContractProposal{
		ContractProposal: &user.ContractProposal{Contract: contractWith(issuer, keys.hold(), readObjectType).Contract, ProposedBy: issuer},
		ProposedBySig:    validSig(),
	}
	return &assemblyFixture{keys: keys, view: &expelView{fakeView: fakeView{entries: []astral.Object{p}}}, p: p}
}

// sign returns a new signature of party on the contract of p.
func (f *assemblyFixture) sign(t *testing.T, p *user.SignedContractProposal, party *astral.Identity) *user.ContractSignature {
	t.Helper()
	return &user.ContractSignature{ProposalID: mustID(t, p), Signer: party, Sig: f.keys.sign(t, party, p.Contract)}
}

// signBoth returns a new signature of each party on the contract of f.p.
func (f *assemblyFixture) signBoth(t *testing.T) (issuer, subject *user.ContractSignature) {
	t.Helper()
	return f.sign(t, f.p, f.p.Contract.Issuer), f.sign(t, f.p, f.p.Contract.Subject)
}

func (f *assemblyFixture) add(objs ...astral.Object) {
	f.view.entries = append(f.view.entries, objs...)
}

// react runs the assembler over the view as the reactor loop does.
func (f *assemblyFixture) react(t *testing.T) []astral.Object {
	t.Helper()
	out, err := assembler{}.React(astral.NewContext(nil), f.view)
	if err != nil {
		t.Fatalf("React: %v", err)
	}
	return out
}

// requireContract checks that out is one contract: the contract of p signed
// with issuer and subject.
func requireContract(t *testing.T, out []astral.Object, p *user.SignedContractProposal, issuer, subject *user.ContractSignature) *auth.SignedContract {
	t.Helper()
	if len(out) != 1 {
		t.Fatalf("React returned %v entries, want one contract", len(out))
	}
	sc, ok := out[0].(*auth.SignedContract)
	if !ok {
		t.Fatalf("React returned a %v, want a contract", out[0].ObjectType())
	}
	if !mustID(t, sc.Contract).IsEqual(mustID(t, p.Contract)) {
		t.Error("the contract body is not the body of the proposal")
	}
	if !sameSig(sc.IssuerSig, issuer.Sig) || !sameSig(sc.SubjectSig, subject.Sig) {
		t.Error("the contract does not carry the expected signatures")
	}
	return sc
}

func sameSig(a, b *crypto.Signature) bool {
	return a != nil && b != nil && a.Scheme == b.Scheme && bytes.Equal(a.Data, b.Data)
}

// lowerID returns the one of a and b with the lower entry ID.
func lowerID(t *testing.T, a, b *user.ContractSignature) *user.ContractSignature {
	t.Helper()
	if bytes.Compare(mustID(t, a).Hash[:], mustID(t, b).Hash[:]) < 0 {
		return a
	}
	return b
}

// permutations returns every order of objs.
func permutations(objs []astral.Object) [][]astral.Object {
	if len(objs) <= 1 {
		return [][]astral.Object{objs}
	}
	var all [][]astral.Object
	for i := range objs {
		for _, rest := range permutations(slices.Concat(objs[:i], objs[i+1:])) {
			all = append(all, append([]astral.Object{objs[i]}, rest...))
		}
	}
	return all
}

// TestAssemblesSameBytesInAnyOrder: a view that holds the proposal and two
// signatures of each party, in any order, gives the same contract ID.
func TestAssemblesSameBytesInAnyOrder(t *testing.T) {
	f := newAssemblyFixture()
	issuer1, subject1 := f.signBoth(t)
	issuer2, subject2 := f.signBoth(t)

	var want *astral.ObjectID
	for _, order := range permutations([]astral.Object{f.p, issuer1, issuer2, subject1, subject2}) {
		f.view.entries = order
		out := f.react(t)
		if len(out) != 1 {
			t.Fatalf("React returned %v entries, want one contract", len(out))
		}
		id := mustID(t, out[0])
		if want == nil {
			want = id
		}
		if !id.IsEqual(want) {
			t.Fatalf("order %v assembled %v, want %v", order, id, want)
		}
	}
}

// TestLowestIDSignatureWins: of two signatures of a party, the contract
// carries the one with the lower entry ID.
func TestLowestIDSignatureWins(t *testing.T) {
	f := newAssemblyFixture()
	issuer1, subject1 := f.signBoth(t)
	issuer2, subject2 := f.signBoth(t)
	f.add(issuer1, subject1, issuer2, subject2)

	requireContract(t, f.react(t), f.p, lowerID(t, issuer1, issuer2), lowerID(t, subject1, subject2))
}

// TestAssemblesOnce: a pass returns one contract for a proposal whatever the
// number of signatures, and returns nothing once the set holds it.
func TestAssemblesOnce(t *testing.T) {
	f := newAssemblyFixture()
	issuer1, subject1 := f.signBoth(t)
	issuer2, subject2 := f.signBoth(t)
	f.add(issuer1, subject1, issuer2, subject2)

	sc := requireContract(t, f.react(t), f.p, lowerID(t, issuer1, issuer2), lowerID(t, subject1, subject2))
	f.add(sc)

	if again := f.react(t); len(again) != 0 {
		t.Errorf("React returned %v with the contract in the set, want nothing", again)
	}
}

// TestNoAssemblyWithoutBothSignatures: a proposal is not assembled while a
// party has not signed it, nor without the proposal in the set.
func TestNoAssemblyWithoutBothSignatures(t *testing.T) {
	cases := []struct {
		name string
		add  func(t *testing.T, f *assemblyFixture)
	}{
		{"no signature", func(t *testing.T, f *assemblyFixture) {}},
		{"the issuer twice", func(t *testing.T, f *assemblyFixture) {
			f.add(f.sign(t, f.p, f.p.Contract.Issuer), f.sign(t, f.p, f.p.Contract.Issuer))
		}},
		{"the subject only", func(t *testing.T, f *assemblyFixture) {
			f.add(f.sign(t, f.p, f.p.Contract.Subject))
		}},
		{"the subject on another proposal", func(t *testing.T, f *assemblyFixture) {
			other := *f.p
			other.ProposedBySig = forgedSig()
			f.add(&other, f.sign(t, f.p, f.p.Contract.Issuer), f.sign(t, &other, f.p.Contract.Subject))
		}},
		{"a signer that is not a party", func(t *testing.T, f *assemblyFixture) {
			f.add(f.sign(t, f.p, f.p.Contract.Issuer), f.sign(t, f.p, f.keys.hold()))
		}},
		{"no proposal in the set", func(t *testing.T, f *assemblyFixture) {
			issuer, subject := f.signBoth(t)
			f.view.entries = []astral.Object{issuer, subject}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newAssemblyFixture()
			tc.add(t, f)

			if out := f.react(t); len(out) != 0 {
				t.Errorf("React returned %v, want nothing", out)
			}
		})
	}
}

// TestNoAssemblyWhenAPartyIsExpelled: the signatures of a proposal stay in
// the set and are not assembled while a party is expelled.
func TestNoAssemblyWhenAPartyIsExpelled(t *testing.T) {
	cases := []struct {
		name  string
		party func(c *auth.Contract) *astral.Identity
	}{
		{"issuer", func(c *auth.Contract) *astral.Identity { return c.Issuer }},
		{"subject", func(c *auth.Contract) *astral.Identity { return c.Subject }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newAssemblyFixture()
			issuer, subject := f.signBoth(t)
			f.add(issuer, subject)
			f.view.expelled = []*astral.Identity{tc.party(f.p.Contract)}

			if out := f.react(t); len(out) != 0 {
				t.Fatalf("React returned %v with the %v expelled, want nothing", out, tc.name)
			}

			f.view.expelled = nil
			requireContract(t, f.react(t), f.p, issuer, subject)
		})
	}
}
