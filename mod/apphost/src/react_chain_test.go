package apphost

import (
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// linkAuth allows ApproveContractRequestAction to every identity in approvers,
// and signs every contract as both parties with a signature no key made.
type linkAuth struct {
	authmod.Module
	approvers []*astral.Identity
}

func (a linkAuth) Authorize(_ *astral.Context, object astral.Object) bool {
	action, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	approve, ok := action.(*userapi.ApproveContractRequestAction)
	return ok && slices.ContainsFunc(a.approvers, approve.Actor().IsEqual)
}

func (linkAuth) SignContract(_ *astral.Context, sc *authapi.SignedContract) error {
	sig := &cryptoapi.Signature{Scheme: cryptoapi.SchemeASN1, Data: astral.Bytes16("test")}
	sc.IssuerSig, sc.SubjectSig = sig, sig
	return nil
}

// linkKeys holds the private keys of the identities in held.
type linkKeys struct {
	cryptomod.Module
	held []*astral.Identity
}

func (k linkKeys) PrivateKeyID(key *cryptoapi.PublicKey) (*astral.ObjectID, error) {
	if !slices.ContainsFunc(k.held, secp256k1.Identity(key).IsEqual) {
		return nil, errors.New("key not held")
	}
	return &astral.ObjectID{}, nil
}

// linkFixture is a host self that filed req for app, whose set holds req and
// the host link from issuer to linked that names req. Auth lets approvers
// approve, the crypto index holds the keys of held, the set expels expelled,
// and swarmUser, when set, is the user that claimed the host.
type linkFixture struct {
	self, app, issuer, linked *astral.Identity
	req                       *userapi.SignedContractRequest
	approvers, held, expelled []*astral.Identity
	swarmUser                 *astral.Identity
}

// claimedBy is a user module that answers only Identity.
// note: the embedded nil interface panics on any other method.
type claimedBy struct {
	usermod.Module
	id *astral.Identity
}

func (u claimedBy) Identity() *astral.Identity { return u.id }

// newLinkFixture returns a fixture whose host link a Privileged node signed
// for a request of an app the host holds the key of.
func newLinkFixture() *linkFixture {
	self, app, privileged := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	return &linkFixture{
		self: self, app: app, issuer: privileged, linked: self,
		req:       clauseRequest(self, app, readObjectType),
		approvers: []*astral.Identity{privileged},
		held:      []*astral.Identity{app},
	}
}

// links runs the reactor once over the set of f and returns the links it
// signs.
func (f *linkFixture) links(t *testing.T) []*authapi.SignedContract {
	t.Helper()
	v := &answerView{entries: []astral.Object{f.req, hostLinkFor(t, f.issuer, f.linked, f.req)}, expelled: f.expelled}
	return links(t, f.module(), v)
}

// module returns the module of the host of f.
func (f *linkFixture) module() *Module {
	return &Module{
		node:         &hostingNode{id: f.self},
		Deps:         Deps{Auth: linkAuth{approvers: f.approvers}, Crypto: linkKeys{held: f.held}},
		OptionalDeps: OptionalDeps{User: claimedBy{id: f.swarmUser}},
	}
}

// clauseRequest returns a stored ContractRequest that host filed for app,
// asking for one clause per action.
func clauseRequest(host, app *astral.Identity, actions ...string) *userapi.SignedContractRequest {
	clauses := make([]*authapi.Clause, len(actions))
	for i, action := range actions {
		clauses[i] = &authapi.Clause{Type: astral.String8(action)}
	}
	return &userapi.SignedContractRequest{ContractRequest: userapi.NewContractRequest(host, app, clauses)}
}

// hostLinkFor returns the stored contract from issuer to subject that answers
// req: each clause of req delegable one hop, until an hour from now.
func hostLinkFor(t *testing.T, issuer, subject *astral.Identity, req *userapi.SignedContractRequest) *authapi.SignedContract {
	t.Helper()
	clauses := make([]*authapi.Clause, len(req.Permits))
	for i, p := range req.Permits {
		clauses[i] = &authapi.Clause{Type: p.Type, Constraints: p.Constraints, Delegation: 1}
	}
	return &authapi.SignedContract{Contract: &authapi.Contract{
		Issuer:    issuer,
		Subject:   subject,
		Clauses:   clauses,
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
		RequestID: entryID(t, req),
	}}
}

// links runs the reactor of mod over v once and returns the contracts it
// writes.
func links(t *testing.T, mod *Module, v *answerView) []*authapi.SignedContract {
	t.Helper()
	out, err := usermod.ReactOn(mod.linkApp).React(astral.NewContext(nil), v)
	if err != nil {
		t.Fatalf("react: %v", err)
	}
	var signed []*authapi.SignedContract
	for _, obj := range out {
		sc, ok := obj.(*authapi.SignedContract)
		if !ok {
			t.Fatalf("wrote %v; want only contracts", obj)
		}
		signed = append(signed, sc)
	}
	return signed
}

// requireLinks fails unless got holds exactly one link per request in want,
// in order, each from host to the app of its request and naming it.
func requireLinks(t *testing.T, got []*authapi.SignedContract, host *astral.Identity, want ...*userapi.SignedContractRequest) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("signed %d app links; want %d", len(got), len(want))
	}
	for i, sc := range got {
		id := entryID(t, want[i])
		if !sc.Issuer.IsEqual(host) || !sc.Subject.IsEqual(want[i].Identity) || sc.RequestID == nil || !sc.RequestID.IsEqual(id) {
			t.Fatalf("signed %v → %v for %v; want %v → %v for %v", sc.Issuer, sc.Subject, sc.RequestID, host, want[i].Identity, id)
		}
	}
}

// TestHostLinkSignedOncePerRequest: the host signs one link to the app for a
// request it filed, though two Privileged nodes each signed a host link for
// it, and a pass over the set that holds the app link signs no other. Another
// request of the same app gets an app link of its own once its host link is
// in.
func TestHostLinkSignedOncePerRequest(t *testing.T) {
	f := newLinkFixture()
	second := astral.GenerateIdentity()
	f.approvers = append(f.approvers, second)
	other := clauseRequest(f.self, f.app, objects.SearchObjectAction{}.ObjectType())
	v := &answerView{entries: []astral.Object{
		f.req, other, hostLinkFor(t, f.issuer, f.self, f.req), hostLinkFor(t, second, f.self, f.req),
	}}
	mod := f.module()

	signed := links(t, mod, v)
	requireLinks(t, signed, f.self, f.req)

	v.entries = append(v.entries, signed[0])
	requireLinks(t, links(t, mod, v), f.self)

	v.entries = append(v.entries, hostLinkFor(t, second, f.self, other))
	requireLinks(t, links(t, mod, v), f.self, other)
}

// TestAppLinkNotEndedByAnotherIssuer: a contract from another member to the
// app that names the request, which this node signs as the app, is no app
// link, so the host still signs its own once the host link is in.
func TestAppLinkNotEndedByAnotherIssuer(t *testing.T) {
	f := newLinkFixture()
	member := astral.GenerateIdentity()
	v := &answerView{entries: []astral.Object{
		f.req, hostLinkFor(t, member, f.app, f.req), hostLinkFor(t, f.issuer, f.self, f.req),
	}}
	requireLinks(t, links(t, f.module(), v), f.self, f.req)
}

// TestAppLinkDelegationZeroHostLinkOne: the host link carries each clause of
// the request delegable one hop, and the app link carries each of them, with
// its constraints, at delegation 0. The app link expires with the host link
// when that ends before the request's own validity, both parties sign it, and
// the host link is left as it was.
func TestAppLinkDelegationZeroHostLinkOne(t *testing.T) {
	f := newLinkFixture()
	vfses := astral.NewBundle()
	if err := vfses.Append(f.self); err != nil {
		t.Fatal(err)
	}
	f.req.Permits = append(f.req.Permits, &authapi.Clause{Type: astral.String8(vfs.ReadAction{}.ObjectType()), Constraints: vfses})
	parent := hostLinkFor(t, f.issuer, f.self, f.req)
	v := &answerView{entries: []astral.Object{f.req, parent}}

	signed := links(t, f.module(), v)
	requireLinks(t, signed, f.self, f.req)
	link := signed[0]

	if len(link.Clauses) != len(parent.Clauses) {
		t.Fatalf("the app link carries %d permits; want the %d of the host link", len(link.Clauses), len(parent.Clauses))
	}
	for i, p := range link.Clauses {
		hp := parent.Clauses[i]
		if hp.Delegation != 1 || p.Delegation != 0 || p.Type != hp.Type || p.Constraints != hp.Constraints {
			t.Errorf("permit %d: host link %v at %v, app link %v at %v; want one action and its constraints at 1 and 0",
				i, hp.Type, hp.Delegation, p.Type, p.Delegation)
		}
	}
	if !link.ExpiresAt.Time().Equal(parent.ExpiresAt.Time()) {
		t.Errorf("the app link expires at %v; want the expiry of the host link, %v", link.ExpiresAt, parent.ExpiresAt)
	}
	if link.IssuerSig == nil || link.SubjectSig == nil {
		t.Error("the app link lacks a signature; want the host's and the app's")
	}
}

// TestAppLinkLeavesRequestsItMayNotLink: the host signs no app link for a
// request another node filed, a request for itself, an expired request, a
// request for an identity whose key it does not hold, a host link of another
// node, and a host link whose issuer auth refuses or the set expels. The
// fixture as it is gets its link.
func TestAppLinkLeavesRequestsItMayNotLink(t *testing.T) {
	cases := map[string]struct {
		change func(f *linkFixture)
		want   int
	}{
		"the fixture":                    {func(*linkFixture) {}, 1},
		"a request of another node":      {func(f *linkFixture) { f.req.FiledBy = astral.GenerateIdentity() }, 0},
		"a request for this node":        {func(f *linkFixture) { f.req.Identity, f.held = f.self, []*astral.Identity{f.self} }, 0},
		"an expired request":             {expire, 0},
		"an app key this node lacks":     {func(f *linkFixture) { f.held = nil }, 0},
		"a host link of another node":    {func(f *linkFixture) { f.linked = astral.GenerateIdentity() }, 0},
		"an issuer auth refuses":         {func(f *linkFixture) { f.approvers = nil }, 0},
		"an issuer the set has expelled": {func(f *linkFixture) { f.expelled = []*astral.Identity{f.issuer} }, 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newLinkFixture()
			c.change(f)
			if got := f.links(t); len(got) != c.want {
				t.Fatalf("signed %d app links; want %d", len(got), c.want)
			}
		})
	}
}

// TestLinkAppSkipsARequestForTheSwarmUser: the host signs no app link for a
// request that names the user that claimed it, though it holds the user's
// key, as a node claimed with the words does.
func TestLinkAppSkipsARequestForTheSwarmUser(t *testing.T) {
	f := newLinkFixture()
	f.swarmUser = f.app
	if got := f.links(t); len(got) != 0 {
		t.Fatalf("signed %d app links for a request of the swarm user; want none", len(got))
	}
}

// failingSigner is linkAuth whose SignContract fails while fails is above
// zero, one call at a time.
type failingSigner struct {
	linkAuth
	fails *atomic.Int32
}

func (s failingSigner) SignContract(ctx *astral.Context, sc *authapi.SignedContract) error {
	if s.fails.Add(-1) >= 0 {
		return errors.New("signer unavailable")
	}
	return s.linkAuth.SignContract(ctx, sc)
}

// TestLinkAppSignFailureLinksOnTheNextPass: a pass whose signature of the app
// link fails returns the error and no link, and the next pass over the same
// set signs the link.
func TestLinkAppSignFailureLinksOnTheNextPass(t *testing.T) {
	f := newLinkFixture()
	mod := f.module()
	fails := &atomic.Int32{}
	fails.Store(1)
	mod.Auth = failingSigner{linkAuth: linkAuth{approvers: f.approvers}, fails: fails}
	v := &answerView{entries: []astral.Object{f.req, hostLinkFor(t, f.issuer, f.self, f.req)}}

	out, err := usermod.ReactOn(mod.linkApp).React(astral.NewContext(nil), v)
	if err == nil || len(out) != 0 {
		t.Fatalf("a pass whose signature failed answered %v, %v; want the error and no link", out, err)
	}
	requireLinks(t, links(t, mod, v), f.self, f.req)
}

// expire moves the request of f two request lifetimes into the past.
func expire(f *linkFixture) {
	f.req.FiledAt = astral.Time(time.Now().Add(-2 * userapi.RequestTimeout))
	f.req.Timeout = userapi.RequestDeadline(f.req.FiledAt)
}
