package auth

import (
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/objects"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
)

// identityNode is an astral.Node that answers Identity only.
type identityNode struct {
	astral.Node
	id *astral.Identity
}

func (n *identityNode) Identity() *astral.Identity { return n.id }

// signRule stands in for the crypto module: AuthorizeSigner answers the signer
// rule from listed caller→signer grants, localGrants on a local query only, and
// Sign counts what reaches a key. Every other crypto method panics. The rule
// itself is tested in mod/crypto/src.
type signRule struct {
	cryptomod.Module
	node        *astral.Identity
	grants      map[[2]string]bool
	localGrants map[[2]string]bool
	signed      atomic.Uint64
}

func (r *signRule) AuthorizeSigner(ctx *astral.Context, caller *astral.Identity, key *cryptoapi.PublicKey) error {
	signer := secp256k1.Identity(key)
	pair := [2]string{caller.String(), signer.String()}
	switch {
	case signer.IsEqual(caller) && signer.IsEqual(r.node):
		return cryptomod.ErrNodeKeyNotSignable
	case signer.IsEqual(caller), r.grants[pair], r.localGrants[pair] && authmod.IsLocalQuery(ctx):
		return nil
	}
	return cryptomod.ErrForeignKey
}

func (r *signRule) Sign(*astral.Context, *cryptoapi.PublicKey, cryptoapi.SignableTextObject) (*cryptoapi.Signature, error) {
	r.signed.Add(1)
	return dummySig(), nil
}

// guardRig is a node holding sudo grants from holder to userKey and to other.
type guardRig struct {
	mod                               *Module
	crypto                            *signRule
	ctx                               *astral.Context
	node, userKey, app, holder, other *astral.Identity
}

func newGuardRig(t *testing.T) *guardRig {
	t.Helper()
	r := &guardRig{
		ctx:     astral.NewContext(nil),
		node:    astral.GenerateIdentity(),
		userKey: astral.GenerateIdentity(),
		app:     astral.GenerateIdentity(),
		holder:  astral.GenerateIdentity(),
		other:   astral.GenerateIdentity(),
	}
	r.crypto = &signRule{node: r.node, grants: map[[2]string]bool{
		{r.holder.String(), r.userKey.String()}: true,
		{r.holder.String(), r.other.String()}:   true,
	}}
	r.mod = testModule(t)
	r.mod.node = &identityNode{id: r.node}
	r.mod.Crypto = r.crypto
	return r
}

func contractOf(issuer, subject *astral.Identity, actions ...astral.Object) *auth.Contract {
	c := &auth.Contract{
		Issuer:    issuer,
		Subject:   subject,
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}
	for _, a := range actions {
		c.Clauses = append(c.Clauses, &auth.Clause{Type: astral.String8(a.ObjectType())})
	}
	return c
}

func grantOf(issuer, subject *astral.Identity) *auth.Contract {
	return contractOf(issuer, subject, &objects.ReadObjectAction{})
}

func claimOf(issuer, subject *astral.Identity) *auth.Contract {
	c, err := user.NewMembership(issuer, subject, nil, astral.Time(time.Now().Add(24*time.Hour)))
	if err != nil {
		panic(err)
	}
	return c
}

// signAnswer routes one contract from caller through auth.sign_contract and returns the op's answer.
func signAnswer(t *testing.T, r *guardRig, caller *astral.Identity, c *auth.Contract) astral.Object {
	t.Helper()
	in, out, err := routeSignContract(t, r.mod, caller, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	defer in.Close()
	defer out.Close()
	if err = channel.NewSender(in).Send(c); err != nil {
		t.Fatalf("send: %v", err)
	}
	answer, err := channel.NewReceiver(out).Receive()
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	return answer
}

// TestSignContractParties: the caller signs only as parties the signer rule lets it sign as, both of them, and a refusal
// names the party it refused.
func TestSignContractParties(t *testing.T) {
	r := newGuardRig(t)
	agent := astral.GenerateIdentity()

	for _, tc := range []struct {
		name   string
		caller *astral.Identity
		c      *auth.Contract
		want   error
		party  string
	}{
		{"self on both sides", r.app, contractOf(r.app, r.app, &objects.ReadObjectAction{}), nil, ""},
		{"grant on both sides", r.holder, grantOf(r.userKey, r.other), nil, ""},
		{"grant to the issuer only", r.holder, grantOf(r.userKey, r.app), cryptomod.ErrForeignKey, "subject"},
		{"grant to the subject only", r.holder, grantOf(r.app, r.other), cryptomod.ErrForeignKey, "issuer"},
		{"an app forges user→app grant", r.app, grantOf(r.userKey, r.app), cryptomod.ErrForeignKey, "issuer"},
		{"an app forges node→app grant", r.app, grantOf(r.node, r.app), cryptomod.ErrForeignKey, "issuer"},
		{"an app names the user as subject", r.app, grantOf(r.app, r.userKey), cryptomod.ErrForeignKey, "subject"},
		{"an app forges an agent's hosting contract", r.app, contractOf(r.node, agent, &apphost.HostedIdentityRole{}), cryptomod.ErrForeignKey, "issuer"},
		{"the node forges user→app grant", r.node, grantOf(r.userKey, r.app), cryptomod.ErrForeignKey, "issuer"},
		{"the node signs as itself", r.node, grantOf(r.node, r.app), cryptomod.ErrNodeKeyNotSignable, "issuer"},
		{"a zero issuer", r.app, grantOf(nil, r.app), auth.ErrInvalidContract, ""},
		{"a zero subject", r.app, grantOf(r.app, &astral.Identity{}), auth.ErrInvalidContract, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := signAnswer(t, r, tc.caller, tc.c)
			if tc.want == nil {
				if _, ok := answer.(*auth.SignedContract); !ok {
					t.Fatalf("answered %v; want a signed contract", answer)
				}
				return
			}
			refusal, ok := answer.(astral.Error)
			if !ok || !strings.HasSuffix(refusal.Error(), tc.want.Error()) {
				t.Fatalf("answered %v; want a refusal ending %q", answer, tc.want)
			}
			if tc.party == "" {
				return
			}
			// why: setup clients read "sign as issuer:" as a missing key, so a
			// refusal must not read as one.
			if !strings.HasPrefix(refusal.Error(), "authorize "+tc.party+": ") || strings.Contains(refusal.Error(), "sign as") {
				t.Fatalf("refusal %q does not name the %v as a refusal", refusal, tc.party)
			}
		})
	}
}

// TestSignContractRefusesInvalidClauses: a contract with a clause auth.ValidateClause refuses reaches no key, though its
// parties are the caller itself.
func TestSignContractRefusesInvalidClauses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		clause *auth.Clause
	}{
		{"a constrained action that takes no constraints", &auth.Clause{Type: astral.String8(user.SeeSwarmAction{}.ObjectType()), Constraints: ackBundle(t)}},
		{"a delegable role", &auth.Clause{Type: astral.String8(apphost.HostedIdentityRole{}.ObjectType()), Delegation: 1}},
		{"an unknown type", &auth.Clause{Type: "mod.nope.action"}},
		{"a bare role check", &auth.Clause{Type: astral.String8(auth.RoleCheck{}.ObjectType())}},
		{"a constrained register signer", &auth.Clause{Type: astral.String8(auth.RegisterSignerAction{}.ObjectType()), Constraints: ackBundle(t)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newGuardRig(t)
			c := contractOf(r.app, r.app, &objects.ReadObjectAction{})
			c.Clauses = append(c.Clauses, tc.clause)

			refusal, ok := signAnswer(t, r, r.app, c).(astral.Error)
			if !ok || !strings.Contains(refusal.Error(), auth.ErrInvalidClause.Error()) {
				t.Fatalf("answered %v; want %v", refusal, auth.ErrInvalidClause)
			}
			if n := r.crypto.signed.Load(); n != 0 {
				t.Fatalf("the refused contract reached %d signatures", n)
			}
		})
	}

	r := newGuardRig(t)
	valid := contractOf(r.app, r.app, &apphost.HostedIdentityRole{}, &objects.ReadObjectAction{}, &auth.RegisterSignerAction{})
	if _, ok := signAnswer(t, r, r.app, valid).(*auth.SignedContract); !ok {
		t.Fatal("a contract of a role and actions was not signed")
	}
}

// TestSignContractRefusesNodeClaimContract: the node's own session is refused
// the contract that claims it, and every contract near it, by the signer rule
// alone, and no key signs. user.bootstrap and user.join claim a node, so
// auth.sign_contract has no claim exception.
func TestSignContractRefusesNodeClaimContract(t *testing.T) {
	r := newGuardRig(t)
	read := &auth.Clause{Type: astral.String8(objects.ReadObjectAction{}.ObjectType())}

	for _, tc := range []struct {
		name string
		edit func(c *auth.Contract)
		want error
	}{
		{"the claim of a user", func(*auth.Contract) {}, cryptomod.ErrForeignKey},
		{"the claim of an app", func(c *auth.Contract) { c.Issuer = r.app }, cryptomod.ErrForeignKey},
		{"issued by the node", func(c *auth.Contract) { c.Issuer = r.node }, cryptomod.ErrNodeKeyNotSignable},
		{"carrying a read clause", func(c *auth.Contract) { c.Clauses = append(c.Clauses, read) }, cryptomod.ErrForeignKey},
		{"valid for a century", func(c *auth.Contract) { c.ExpiresAt = astral.Time(time.Now().Add(100 * 365 * 24 * time.Hour)) }, cryptomod.ErrForeignKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := claimOf(r.userKey, r.node)
			tc.edit(c)

			refusal, ok := signAnswer(t, r, r.node, c).(astral.Error)
			if !ok || !strings.HasPrefix(refusal.Error(), "authorize issuer: ") || !strings.HasSuffix(refusal.Error(), tc.want.Error()) {
				t.Fatalf("answered %v; want %v at the issuer", refusal, tc.want)
			}
		})
	}

	in, out, err := routeSignContract(t, r.mod, r.node, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	defer in.Close()
	defer out.Close()
	if err = channel.NewSender(in).Send(claimOf(r.userKey, r.node)); err != nil {
		t.Fatalf("send: %v", err)
	}
	answer, err := channel.NewReceiver(out).Receive()
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	refusal, ok := answer.(astral.Error)
	if !ok || !strings.HasPrefix(refusal.Error(), "authorize issuer: ") {
		t.Fatalf("the claim contract answered %v; want an authorize issuer refusal", answer)
	}
	if n := r.crypto.signed.Load(); n != 0 {
		t.Fatalf("the claim contract reached %d signatures", n)
	}
}

// routeSignContract routes an auth.sign_contract query from caller with the
// given origin (nil sets none) and returns the op's input and output ends.
func routeSignContract(t *testing.T, mod *Module, caller *astral.Identity, origin any) (io.WriteCloser, io.ReadCloser, error) {
	t.Helper()
	op, err := routing.NewOp(mod.OpSignContract)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	q := astral.Launch(query.New(caller, mod.node.Identity(), "auth.sign_contract", nil))
	if origin != nil {
		q.Extra.Set("origin", origin)
	}
	out, outWriter := io.Pipe()
	in, err := op.RouteQuery(astral.NewContext(nil), q, outWriter)
	return in, out, err
}

// TestSignContractRefusesNonLocalOrigins: a peer's or an MCP client's query,
// or one of an origin the op does not know, is answered
// astral.ErrOriginNotAllowed before the op reads a contract; a local one is
// accepted.
func TestSignContractRefusesNonLocalOrigins(t *testing.T) {
	for _, tc := range []struct {
		origin  any
		refused bool
	}{
		{nil, false},
		{"", false},
		{astral.OriginLocal, false},
		{astral.OriginNetwork, true},
		{astral.OriginMCP, true},
		{"somewhere-new", true},
	} {
		r := newGuardRig(t)
		in, out, err := routeSignContract(t, r.mod, r.app, tc.origin)
		if err != nil {
			t.Fatalf("origin %v: route = %v; want accepted", tc.origin, err)
		}
		if tc.refused {
			obj, err := channel.NewReceiver(out).Receive()
			want := astral.NewErrOriginNotAllowed(fmt.Sprint(tc.origin)).Error()
			if msg, ok := obj.(*astral.ErrorMessage); err != nil || !ok || msg.Error() != want {
				t.Fatalf("origin %v: answered %v (%v); want %q", tc.origin, obj, err, want)
			}
		} else {
			_ = channel.NewSender(in).Send(&astral.EOS{})
		}
		_ = in.Close()
		_ = out.Close()
	}
}

// TestSignContractPassesALocalOnlyGrant: the manager signs as the node, a grant mod/sys holds for local queries only.
func TestSignContractPassesALocalOnlyGrant(t *testing.T) {
	for _, origin := range []any{nil, astral.OriginLocal} {
		r := newGuardRig(t)
		manager := astral.GenerateIdentity()
		r.crypto.localGrants = map[[2]string]bool{{manager.String(), r.node.String()}: true}

		in, out, err := routeSignContract(t, r.mod, manager, origin)
		if err != nil {
			t.Fatalf("origin %v: route = %v; want accepted", origin, err)
		}
		if err = channel.NewSender(in).Send(grantOf(r.node, manager)); err != nil {
			t.Fatalf("origin %v: send: %v", origin, err)
		}
		answer, err := channel.NewReceiver(out).Receive()
		if _, ok := answer.(*auth.SignedContract); err != nil || !ok {
			t.Fatalf("origin %v: answered %v (%v); want a signed contract", origin, answer, err)
		}
		_ = in.Close()
		_ = out.Close()
	}
}

// TestSignContractSignsOnlyAfterAuthorizing: a refused contract reaches no key
// and its refusal reaches the caller; an authorized one is signed as both
// parties.
func TestSignContractSignsOnlyAfterAuthorizing(t *testing.T) {
	r := newGuardRig(t)
	in, out, err := routeSignContract(t, r.mod, r.app, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	defer in.Close()
	defer out.Close()
	send, receive := channel.NewSender(in), channel.NewReceiver(out)

	if err = send.Send(grantOf(r.userKey, r.app)); err != nil {
		t.Fatalf("send: %v", err)
	}
	answer, err := receive.Receive()
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	refusal, ok := answer.(astral.Error)
	if !ok || !strings.HasPrefix(refusal.Error(), "authorize issuer: ") {
		t.Fatalf("a forged issuer answered %v; want an authorize issuer refusal", answer)
	}
	if n := r.crypto.signed.Load(); n != 0 {
		t.Fatalf("a refused contract reached %d signatures", n)
	}

	if err = send.Send(contractOf(r.app, r.app, &objects.ReadObjectAction{})); err != nil {
		t.Fatalf("send: %v", err)
	}
	answer, err = receive.Receive()
	if err != nil {
		t.Fatalf("receive: %v", err)
	}
	sc, ok := answer.(*auth.SignedContract)
	if !ok || sc.IssuerSig == nil || sc.SubjectSig == nil {
		t.Fatalf("the caller's own contract answered %v; want it signed as both parties", answer)
	}
}
