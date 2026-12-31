package auth

import (
	"errors"
	"testing"
	"time"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
)

func TestMayIssue(t *testing.T) {
	for _, c := range []struct {
		name   string
		action string
		ask    authapi.AuthorizeAsk
		want   bool
	}{
		{"the authority allows it", "test.action", &stubAsk{answer: true}, true},
		{"the authority refuses", "test.action", &stubAsk{}, false},
		{"the authority fails", "test.action", &stubAsk{answer: true, err: errors.New("down")}, false},
		{"no authority", "test.action", nil, false},
		{"a reserved type", shell.SudoAction{}.ObjectType(), &stubAsk{answer: true}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod := testModule(t)
			if c.ask != nil {
				mod.AddExternalAuthorizer(c.action, nil, ExternalConfig{}, c.ask)
			}
			q := &authapi.IssueQuestion{
				Issuer:  astral.GenerateIdentity(),
				Subject: astral.GenerateIdentity(),
				Clause:  &authapi.Clause{Type: astral.String8(c.action)},
			}
			if got := mod.MayIssue(astral.NewContext(nil), q); got != c.want {
				t.Fatalf("answered %v; want %v", got, c.want)
			}
		})
	}
}

// TestAnAuthorityLearnsWhatIsIssuedToWhom: the question reaches the authority with both parties and the constraints.
func TestAnAuthorityLearnsWhatIsIssuedToWhom(t *testing.T) {
	mod := testModule(t)
	stub := &stubAsk{answer: true}
	mod.AddExternalAuthorizer("test.action", nil, ExternalConfig{}, stub)
	q := &authapi.IssueQuestion{
		Issuer:  astral.GenerateIdentity(),
		Subject: astral.GenerateIdentity(),
		Clause:  &authapi.Clause{Type: "test.action", Constraints: bundle(t, astral.NewString8("ro"))},
	}
	want, err := astral.ResolveObjectID(q)
	if err != nil {
		t.Fatal(err)
	}

	mod.MayIssue(astral.NewContext(nil), q)

	if len(stub.questions) != 1 {
		t.Fatalf("the authority got %d questions; want 1", len(stub.questions))
	}
	if got, err := astral.ResolveObjectID(stub.questions[0]); err != nil || !got.IsEqual(want) {
		t.Fatalf("the authority got %v (%v); want %v", stub.questions[0], err, q)
	}
}

// TestAnAstralAuthorityDecidesNoContractOfItsOwn: an authority that allows everything is not asked about a contract it
// is a party to.
func TestAnAstralAuthorityDecidesNoContractOfItsOwn(t *testing.T) {
	node, app, authority := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := testModule(t)
	mod.AddExternalAuthorizer("test.action", nil, ExternalConfig{Timeout: 5 * time.Second}, &astralAuthorizer{
		node:    ackingNode{silentNode{id: node}},
		resolve: func(string) (*astral.Identity, error) { return authority, nil },
		name:    "authority",
		path:    "decide",
	})

	for _, c := range []struct {
		name            string
		issuer, subject *astral.Identity
		want            bool
	}{
		{"for another app", node, app, true},
		{"for itself", node, authority, false},
		{"from itself", authority, app, false},
	} {
		q := &authapi.IssueQuestion{Issuer: c.issuer, Subject: c.subject, Clause: &authapi.Clause{Type: "test.action"}}
		if got := mod.MayIssue(astral.NewContext(nil), q); got != c.want {
			t.Errorf("%s: answered %v; want %v", c.name, got, c.want)
		}
	}
}
