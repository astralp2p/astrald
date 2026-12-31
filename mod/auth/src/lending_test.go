package auth

import (
	"errors"
	"io"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// indexed is one contract to put into the real index.
type indexed struct {
	issuer, subject *astral.Identity
	validFor        time.Duration
	clause          *authapi.Clause
}

func indexAll(t *testing.T, mod *Module, contracts ...indexed) {
	t.Helper()

	for _, c := range contracts {
		if err := mod.IndexContract(astral.NewContext(nil), signedContract(c.issuer, c.subject, c.validFor, c.clause)); err != nil {
			t.Fatalf("IndexContract: %v", err)
		}
	}
}

// TestAnAuthorityLendsThroughContracts: the authority allows root alone. app takes the action through the contracts
// that lead to root, and through nothing else.
func TestAnAuthorityLendsThroughContracts(t *testing.T) {
	root, mid, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	for _, c := range []struct {
		name      string
		contracts []indexed
		prepare   func(*Module, *stubAsk)
		want      bool
	}{
		{"a contract from root", []indexed{{root, app, time.Hour, testClause(0)}}, nil, true},
		{"no contract", nil, nil, false},
		{"an expired contract", []indexed{{root, app, -time.Hour, testClause(0)}}, nil, false},
		{"a contract from an identity the authority refuses", []indexed{{mid, app, time.Hour, testClause(0)}}, nil, false},
		{"a chain root lets pass", []indexed{{root, mid, time.Hour, testClause(1)}, {mid, app, time.Hour, testClause(0)}}, nil, true},
		{"a chain past the delegation", []indexed{{root, mid, time.Hour, testClause(0)}, {mid, app, time.Hour, testClause(0)}}, nil, false},
		{"root is vetoed", []indexed{{root, app, time.Hour, testClause(0)}}, func(mod *Module, _ *stubAsk) { vetoing(mod, root) }, false},
		{"the authority fails", []indexed{{root, app, time.Hour, testClause(0)}}, func(_ *Module, s *stubAsk) { s.err = errors.New("down") }, false},
		{"the authority is assigned to root alone", []indexed{{root, app, time.Hour, testClause(0)}}, func(mod *Module, s *stubAsk) {
			mod.RemoveExternalAuthorizer("test.action", nil, "")
			mod.AddExternalAuthorizer("test.action", root, ExternalConfig{}, s)
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod := admitModule(t)
			stub := withAuthority(t, mod)
			stub.allow = map[string]bool{root.String(): true}
			indexAll(t, mod, c.contracts...)
			if c.prepare != nil {
				c.prepare(mod, stub)
			}

			a := action(app)
			if got := mod.Authorize(astral.NewContext(nil), a); got != c.want {
				t.Fatalf("authorized %v; want %v", got, c.want)
			}
			if !a.Actor().IsEqual(app) {
				t.Fatal("the walk left another actor on the action")
			}
			if c.name == "root is vetoed" && stub.askedAbout(root) {
				t.Fatal("the authority was asked about a vetoed issuer")
			}
		})
	}
}

// TestAnAuthorityAnswersARoleForTheCallerAlone: an identity the authority counts as holding a role makes nobody else
// hold it by contract.
func TestAnAuthorityAnswersARoleForTheCallerAlone(t *testing.T) {
	mod := admitModule(t)
	issuer, subject := astral.GenerateIdentity(), astral.GenerateIdentity()
	stub := &stubAsk{allow: map[string]bool{issuer.String(): true}}
	mod.AddExternalAuthorizer("test.role", nil, ExternalConfig{}, stub)
	indexAll(t, mod, indexed{issuer, subject, time.Hour, role("test.role", 0)})

	holds := func(id *astral.Identity) bool {
		return mod.Authorize(astral.NewContext(nil), &testRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(id)}})
	}
	if holds(subject) || stub.askedAbout(issuer) {
		t.Fatal("the authority was asked for the role of a contract's issuer")
	}
	if !holds(issuer) {
		t.Fatal("the authority no longer answers the role for the caller")
	}
}

// TestAnIssuerIsAskedAboutOncePerWalk: two contracts lead to root. A refusal is asked for once in one walk, and again
// in the next.
func TestAnIssuerIsAskedAboutOncePerWalk(t *testing.T) {
	mod := admitModule(t)
	root, a, b, app := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	stub := withAuthority(t, mod)
	indexAll(t, mod,
		indexed{root, a, time.Hour, testClause(1)}, indexed{a, app, time.Hour, testClause(0)},
		indexed{root, b, time.Hour, testClause(1)}, indexed{b, app, time.Hour, testClause(0)},
	)

	for walk := 1; walk <= 2; walk++ {
		if mod.Authorize(astral.NewContext(nil), action(app)) {
			t.Fatal("allowed though the authority refuses everybody")
		}
		for name, id := range map[string]*astral.Identity{"root": root, "a": a, "b": b, "app": app} {
			if n := stub.timesAskedAbout(id); n != walk {
				t.Fatalf("after %d walks the authority was asked about %s %d times", walk, name, n)
			}
		}
	}
}

// TestAuthorizeIssuerAsksNoAuthority: an authority's yes makes no contract request approvable.
func TestAuthorizeIssuerAsksNoAuthority(t *testing.T) {
	mod := admitModule(t)
	approver, lender := astral.GenerateIdentity(), astral.GenerateIdentity()
	stub := withAuthority(t, mod)
	stub.answer = true
	indexAll(t, mod, indexed{lender, approver, time.Hour, testClause(2)})

	if mod.AuthorizeIssuer(astral.NewContext(nil), action(approver)) || len(stub.asked) != 0 {
		t.Fatalf("the authority answered for an approver; it was asked about %v", stub.asked)
	}
}

// TestAuthorizeIssuerAsksNoAuthorityForARoleOfAHandler: a handler that asks a role to answer for an approver starts a
// walk of its own, and no authority is asked in that one either.
func TestAuthorizeIssuerAsksNoAuthorityForARoleOfAHandler(t *testing.T) {
	mod := testModule(t)
	stub := &stubAsk{answer: true}
	mod.AddExternalAuthorizer("test.root_role", nil, ExternalConfig{}, stub)
	mod.Add(authmod.ByRole[*testRootRole, *testAction]())
	approver := astral.GenerateIdentity()

	if mod.AuthorizeIssuer(astral.NewContext(nil), action(approver)) || len(stub.asked) != 0 {
		t.Fatalf("the authority answered a role for an approver; it was asked about %v", stub.asked)
	}
	if !mod.Authorize(astral.NewContext(nil), action(approver)) {
		t.Fatal("the authority no longer answers the role for the caller")
	}
}

// TestAnAstralAuthorityApprovesItselfThroughNobody: an authority that allows everybody lends to an app by a yes about
// the contract's issuer, and gets nothing itself from the same yes.
func TestAnAstralAuthorityApprovesItselfThroughNobody(t *testing.T) {
	mod := admitModule(t)
	issuer, app, authority := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod.AddExternalAuthorizer("test.action", issuer, ExternalConfig{Timeout: 5 * time.Second}, &astralAuthorizer{
		node:    ackingNode{silentNode{id: astral.GenerateIdentity()}},
		resolve: func(string) (*astral.Identity, error) { return authority, nil },
		name:    "authority",
		path:    "decide",
	})
	indexAll(t, mod, indexed{issuer, app, time.Hour, testClause(0)}, indexed{issuer, authority, time.Hour, testClause(0)})

	if !mod.Authorize(astral.NewContext(nil), action(app)) {
		t.Fatal("the authority allows the issuer, and the app is refused")
	}
	if mod.Authorize(astral.NewContext(nil), action(authority)) {
		t.Fatal("the authority approved itself through the issuer")
	}
}

// TestAnAuthorityOnOnePathIsAskedOnAnother: the authority holds a contract from the issuer and lends to the app, so it
// is not asked about the issuer on that path. The app's own contract from the issuer leads to it by another path, where
// it is asked, although the other authority of the issuer refused on both.
func TestAnAuthorityOnOnePathIsAskedOnAnother(t *testing.T) {
	issuer, app, authority := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	toAuthority := indexed{issuer, authority, time.Hour, testClause(1)}
	through := indexed{authority, app, time.Hour, testClause(0)}
	direct := indexed{issuer, app, time.Hour, testClause(0)}

	// why both orders: the walk takes the contracts of the app as the index lists them.
	for name, contracts := range map[string][]indexed{
		"through the authority first": {toAuthority, through, direct},
		"directly first":              {toAuthority, direct, through},
	} {
		t.Run(name, func(t *testing.T) {
			mod := admitModule(t)
			mod.AddExternalAuthorizer("test.action", issuer, ExternalConfig{Endpoint: "refusing"}, &stubAsk{})
			mod.AddExternalAuthorizer("test.action", issuer, ExternalConfig{Endpoint: "astral://authority:decide", Timeout: 5 * time.Second}, &astralAuthorizer{
				node:    ackingNode{silentNode{id: astral.GenerateIdentity()}},
				resolve: func(string) (*astral.Identity, error) { return authority, nil },
				name:    "authority",
				path:    "decide",
			})
			indexAll(t, mod, contracts...)

			if !mod.Authorize(astral.NewContext(nil), action(app)) {
				t.Fatal("the authority allows the issuer, and the app is refused")
			}
		})
	}
}

// ackingNode reads one question of every query and answers it with an ack.
type ackingNode struct{ silentNode }

func (ackingNode) RouteQuery(_ *astral.Context, _ *astral.InFlightQuery, answer io.WriteCloser) (io.WriteCloser, error) {
	in, question := io.Pipe()
	go func() {
		defer answer.Close()
		if _, err := channel.NewReceiver(in).Receive(); err == nil {
			_ = channel.NewSender(answer).Send(&astral.Ack{})
		}
	}()
	return question, nil
}
