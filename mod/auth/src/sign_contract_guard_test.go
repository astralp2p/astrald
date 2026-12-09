package auth

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
)

// identityNode is an astral.Node that answers Identity only.
type identityNode struct {
	astral.Node
	id *astral.Identity
}

func (n *identityNode) Identity() *astral.Identity { return n.id }

// signRule stands in for the crypto module: AuthorizeSigner answers the signer
// rule from listed caller→signer grants, and Sign counts what reaches a key.
// Every other crypto method panics. The rule itself is tested in
// mod/crypto/src.
type signRule struct {
	cryptomod.Module
	node   *astral.Identity
	grants map[[2]string]bool
	signed atomic.Uint64
}

func (r *signRule) AuthorizeSigner(_ *astral.Context, caller *astral.Identity, key *crypto.PublicKey) error {
	signer := secp256k1.Identity(key)
	switch {
	case signer.IsEqual(caller) && signer.IsEqual(r.node):
		return cryptomod.ErrNodeKeyNotSignable
	case signer.IsEqual(caller), r.grants[[2]string{caller.String(), signer.String()}]:
		return nil
	}
	return cryptomod.ErrForeignKey
}

func (r *signRule) Sign(*astral.Context, *crypto.PublicKey, crypto.SignableTextObject) (*crypto.Signature, error) {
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
		c.Permits = append(c.Permits, &auth.Permit{Action: astral.String8(a.ObjectType())})
	}
	return c
}

func sudoOf(issuer, subject *astral.Identity) *auth.Contract {
	return contractOf(issuer, subject, &auth.SudoAction{})
}

func claimOf(issuer, subject *astral.Identity) *auth.Contract {
	c, err := user.NewMembership(issuer, subject, user.TierPrivilegedMember, nil, 24*time.Hour)
	if err != nil {
		panic(err)
	}
	return c
}

// TestAuthorizeContractParties: the caller signs only as parties the signer rule lets it sign as, both of them, and a refusal
// names the party it refused.
func TestAuthorizeContractParties(t *testing.T) {
	r := newGuardRig(t)
	agent := astral.GenerateIdentity()

	for _, tc := range []struct {
		name   string
		caller *astral.Identity
		c      *auth.Contract
		want   error
		party  string
	}{
		{"self on both sides", r.app, contractOf(r.app, r.app, &auth.SeeObjectsAction{}), nil, ""},
		{"sudo on both sides", r.holder, sudoOf(r.userKey, r.other), nil, ""},
		{"sudo to the issuer only", r.holder, sudoOf(r.userKey, r.app), cryptomod.ErrForeignKey, "subject"},
		{"sudo to the subject only", r.holder, sudoOf(r.app, r.other), cryptomod.ErrForeignKey, "issuer"},
		{"an app forges user→app sudo", r.app, sudoOf(r.userKey, r.app), cryptomod.ErrForeignKey, "issuer"},
		{"an app forges node→app sudo", r.app, sudoOf(r.node, r.app), cryptomod.ErrForeignKey, "issuer"},
		{"an app names the user as subject", r.app, sudoOf(r.app, r.userKey), cryptomod.ErrForeignKey, "subject"},
		{"an app forges an agent's relay contract", r.app, contractOf(agent, r.node, &nodes.RelayForAction{}), cryptomod.ErrForeignKey, "issuer"},
		{"the node forges user→app sudo", r.node, sudoOf(r.userKey, r.app), cryptomod.ErrForeignKey, "issuer"},
		{"the node signs as itself", r.node, sudoOf(r.node, r.app), cryptomod.ErrNodeKeyNotSignable, "issuer"},
		{"a zero issuer", r.app, sudoOf(nil, r.app), auth.ErrInvalidContract, ""},
		{"a zero subject", r.app, sudoOf(r.app, &astral.Identity{}), auth.ErrInvalidContract, ""},
		{"a nil contract", r.app, nil, auth.ErrInvalidContract, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := r.mod.authorizeContract(r.ctx, tc.caller, tc.c)
			if !errors.Is(err, tc.want) {
				t.Fatalf("authorizeContract = %v; want %v", err, tc.want)
			}
			if tc.party == "" {
				return
			}
			// why: setup clients read "sign as issuer:" as a missing key, so a
			// refusal must not read as one.
			if !strings.HasPrefix(err.Error(), "authorize "+tc.party+": ") || strings.Contains(err.Error(), "sign as") {
				t.Fatalf("refusal %q does not name the %v as a refusal", err, tc.party)
			}
		})
	}
}

// TestSignContractRefusesNodeClaimContract: the node's own session is refused
// the contract that claims it, and every contract near it, by the signer rule
// alone, and no key signs. user.bootstrap and user.join claim a node, so
// auth.sign_contract has no claim exception.
func TestSignContractRefusesNodeClaimContract(t *testing.T) {
	r := newGuardRig(t)
	sudo := &auth.Permit{Action: astral.String8(auth.SudoAction{}.ObjectType())}

	for _, tc := range []struct {
		name  string
		edit  func(c *auth.Contract)
		party string
		want  error
	}{
		{"the claim of a user", func(*auth.Contract) {}, "issuer", cryptomod.ErrForeignKey},
		{"the claim of an app", func(c *auth.Contract) { c.Issuer = r.app }, "issuer", cryptomod.ErrForeignKey},
		{"issued by the node", func(c *auth.Contract) { c.Issuer = r.node }, "issuer", cryptomod.ErrNodeKeyNotSignable},
		{"carrying a sudo permit", func(c *auth.Contract) { c.Permits = append(c.Permits, sudo) }, "issuer", cryptomod.ErrForeignKey},
		{"valid for a century", func(c *auth.Contract) { c.ExpiresAt = astral.Time(time.Now().Add(100 * 365 * 24 * time.Hour)) }, "issuer", cryptomod.ErrForeignKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := claimOf(r.userKey, r.node)
			tc.edit(c)

			err := r.mod.authorizeContract(r.ctx, r.node, c)
			if !errors.Is(err, tc.want) || !strings.HasPrefix(err.Error(), "authorize "+tc.party+": ") {
				t.Fatalf("authorizeContract = %v; want %v at the %v", err, tc.want, tc.party)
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

	if err = send.Send(sudoOf(r.userKey, r.app)); err != nil {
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

	if err = send.Send(contractOf(r.app, r.app, &auth.SeeObjectsAction{})); err != nil {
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
