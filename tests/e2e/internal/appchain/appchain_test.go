package appchain

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// TestRefusedIsTheDefaultRejectionOnly: a rejection with the default code is a
// refusal, wrapped or not, and a route failure, another code or a read that
// succeeded is not.
func TestRefusedIsTheDefaultRejectionOnly(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"refusal", astral.NewErrRejected(astral.CodeRejected), true},
		{"wrapped refusal", fmt.Errorf("read: %w", astral.NewErrRejected(astral.CodeRejected)), true},
		{"unavailable", astral.NewErrRejected(astral.CodeUnavailable), false},
		{"timeout", astral.NewErrRejected(astral.CodeTimeout), false},
		{"no route", astral.NewErrRouteNotFound(), false},
		{"other", errors.New("boom"), false},
		{"none", nil, false},
	} {
		if got := Refused(c.err); got != c.want {
			t.Errorf("%v: Refused = %v; want %v", c.name, got, c.want)
		}
	}
}

// chainFixture is a set that holds the chain of one request.
type chainFixture struct {
	set   Set
	chain Chain
}

func (f *chainFixture) add(t *testing.T, obj astral.Object) *astral.ObjectID {
	t.Helper()
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatalf("resolve the id of %T: %v", obj, err)
	}
	f.set[id.String()] = obj
	return id
}

// link returns a contract from issuer to subject with a SeeObjects permit at
// delegation, naming the request, signed by both.
func (f *chainFixture) link(issuer, subject *astral.Identity, delegation astral.Uint8, expires time.Duration) *auth.SignedContract {
	return &auth.SignedContract{
		Contract: &auth.Contract{
			Issuer:    issuer,
			Subject:   subject,
			Permits:   []*auth.Permit{{Action: astral.String8(seeObjects), Delegation: delegation}},
			ExpiresAt: astral.Time(time.Now().Add(expires)),
			RequestID: f.chain.RequestID,
		},
		IssuerSig:  &crypto.Signature{},
		SubjectSig: &crypto.Signature{},
	}
}

// newChain returns a set that holds the request, the Approval and both links.
func newChain(t *testing.T) *chainFixture {
	t.Helper()
	f := &chainFixture{set: Set{}}
	f.chain = Chain{Approver: astral.GenerateIdentity(), Host: astral.GenerateIdentity(), App: astral.GenerateIdentity()}

	req := user.NewContractRequest(f.chain.Host, f.chain.App, []*auth.Permit{{Action: astral.String8(seeObjects)}})
	f.chain.RequestID = f.add(t, &user.SignedContractRequest{ContractRequest: req, FiledBySig: &crypto.Signature{}})
	f.add(t, &user.SignedApproval{Approval: user.NewApproval(f.chain.Approver, f.chain.RequestID), IssuerSig: &crypto.Signature{}})
	f.add(t, f.link(f.chain.Approver, f.chain.Host, 1, 2*time.Hour))
	f.add(t, f.link(f.chain.Host, f.chain.App, 0, time.Hour))
	return f
}

func TestProblemsEmptyForTheChain(t *testing.T) {
	f := newChain(t)
	if got := f.set.Problems(f.chain); len(got) != 0 {
		t.Fatalf("problems of a whole chain: %v", got)
	}
}

// TestProblemsNamesWhatTheSetLacksOrHoldsBeyond: each defect of the set shows
// as a problem of its own.
func TestProblemsNamesWhatTheSetLacksOrHoldsBeyond(t *testing.T) {
	for _, c := range []struct {
		name   string
		mutate func(t *testing.T, f *chainFixture)
		want   string
	}{
		{"no host link", func(t *testing.T, f *chainFixture) {
			for id, obj := range f.set {
				if sc, ok := obj.(*auth.SignedContract); ok && sc.Issuer.IsEqual(f.chain.Approver) {
					delete(f.set, id)
				}
			}
		}, "0 host links"},
		{"no approval", func(t *testing.T, f *chainFixture) {
			for id, obj := range f.set {
				if _, ok := obj.(*user.SignedApproval); ok {
					delete(f.set, id)
				}
			}
		}, "holds no Approval"},
		{"the approver names the app", func(t *testing.T, f *chainFixture) {
			f.add(t, f.link(f.chain.Approver, f.chain.App, 0, time.Hour))
		}, "the app has a contract from"},
		{"another contract of the request", func(t *testing.T, f *chainFixture) {
			f.add(t, f.link(f.chain.Host, astral.GenerateIdentity(), 0, time.Hour))
		}, "want the host link and the app link alone"},
		{"a delegable app link", func(t *testing.T, f *chainFixture) {
			f.add(t, f.link(f.chain.Host, f.chain.App, 1, time.Hour))
		}, "2 app links"},
		{"an app link that outlives the host link", func(t *testing.T, f *chainFixture) {
			for id, obj := range f.set {
				if sc, ok := obj.(*auth.SignedContract); ok && sc.Issuer.IsEqual(f.chain.Host) {
					delete(f.set, id)
				}
			}
			f.add(t, f.link(f.chain.Host, f.chain.App, 0, 3*time.Hour))
		}, "expires at"},
		{"an unsigned app link", func(t *testing.T, f *chainFixture) {
			for id, obj := range f.set {
				if sc, ok := obj.(*auth.SignedContract); ok && sc.Issuer.IsEqual(f.chain.Host) {
					delete(f.set, id)
				}
			}
			link := f.link(f.chain.Host, f.chain.App, 0, time.Hour)
			link.SubjectSig = nil
			f.add(t, link)
		}, "lacks a signature"},
	} {
		f := newChain(t)
		c.mutate(t, f)
		got := strings.Join(f.set.Problems(f.chain), "\n")
		if !strings.Contains(got, c.want) {
			t.Errorf("%v: problems %q; want one with %q", c.name, got, c.want)
		}
	}
}

func TestCheckObjectRefusesOtherBytes(t *testing.T) {
	obj := astral.NewString8("bait")
	id, err := astral.ResolveObjectID(obj)
	if err != nil {
		t.Fatal(err)
	}
	data, err := astral.EncodeBytes(obj, astral.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	if err := checkObject(data, id); err != nil {
		t.Errorf("the bytes of the object: %v", err)
	}
	if err := checkObject(append([]byte{}, data[:len(data)-1]...), id); err == nil {
		t.Error("a cut object passed")
	}
}

// TestDiscoveryHiddenAndFinds: a discovery is hidden when it shows no provider
// and names the service not granted, complete or not, and it finds a provider
// when it is complete, grants every service and shows that provider alone.
func TestDiscoveryHiddenAndFinds(t *testing.T) {
	p, other := astral.GenerateIdentity(), astral.GenerateIdentity()
	for _, c := range []struct {
		name   string
		d      Discovery
		hidden bool
		finds  bool
	}{
		{"hidden", Discovery{Complete: true, NotGranted: []string{"svc"}}, true, false},
		{"found", Discovery{Complete: true, Providers: []*astral.Identity{p}}, false, true},
		{"hidden and incomplete", Discovery{NotGranted: []string{"svc"}}, true, false},
		{"incomplete and empty", Discovery{}, false, false},
		{"found but not granted", Discovery{Complete: true, Providers: []*astral.Identity{p}, NotGranted: []string{"svc"}}, false, false},
		{"another provider", Discovery{Complete: true, Providers: []*astral.Identity{other}}, false, false},
		{"two providers", Discovery{Complete: true, Providers: []*astral.Identity{p, other}}, false, false},
		{"hidden, not for this service", Discovery{Complete: true, NotGranted: []string{"other"}}, false, false},
		{"an error", Discovery{Complete: true, NotGranted: []string{"svc"}, Err: errors.New("boom")}, false, false},
		{"a provider and not granted", Discovery{Complete: true, Providers: []*astral.Identity{p}, NotGranted: []string{"svc"}}, false, false},
	} {
		if got := c.d.Hidden("svc"); got != c.hidden {
			t.Errorf("%v: Hidden = %v; want %v", c.name, got, c.hidden)
		}
		if got := c.d.Finds(p); got != c.finds {
			t.Errorf("%v: Finds = %v; want %v", c.name, got, c.finds)
		}
	}
}
