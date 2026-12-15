package user

import (
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	apphostsrc "github.com/astralp2p/astrald/mod/apphost/src"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// sudoCrypto is nodeKeyCrypto whose signer rule lets sudo sign with any key,
// as a sudo contract of the key's owner does, and refuses every other caller
// but the key's owner.
type sudoCrypto struct {
	nodeKeyCrypto
	sudo *astral.Identity
}

func (c sudoCrypto) AuthorizeSigner(_ *astral.Context, caller *astral.Identity, key *crypto.PublicKey) error {
	if caller.IsEqual(secp256k1.Identity(key)) || (!c.sudo.IsZero() && caller.IsEqual(c.sudo)) {
		return nil
	}
	return cryptomod.ErrForeignKey
}

// answerAs routes user.answer_request for the request id with the word
// answer and the signer as from caller with origin, and returns what the op
// answered.
func (f *answerFixture) answerAs(t *testing.T, caller *astral.Identity, id *astral.ObjectID, answer, as, origin string) []astral.Object {
	t.Helper()
	q := query.New(caller, f.nodeID, user.OpAnswerRequest+"?id="+id.String()+"&answer="+answer+"&as="+as, nil)
	objs, err := routeOp(t, f.mod.OpAnswerRequest, q, origin, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// TestAnswerAsInvalidSignerRefused: an as other than node and user answers
// ErrInvalidSigner, asks auth nothing and writes nothing.
func TestAnswerAsInvalidSignerRefused(t *testing.T) {
	req := answerRequests()[0]
	f := newAnswerFixture(t, true, req)
	id := mustID(t, req)
	before := SwarmIDsForTest(f.mod.swarmState)

	for _, as := range []string{"app", "NODE", "manager"} {
		requireRefusal(t, f.answerAs(t, astral.GenerateIdentity(), id, "decline", as, ""), usermod.ErrInvalidSigner.Error())
		if _, err := f.mod.AnswerAs(astral.NewContext(nil), f.nodeID, id, false, usermod.AnswerSigner(as)); !errors.Is(err, usermod.ErrInvalidSigner) {
			t.Fatalf("AnswerAs with %q = %v; want %v", as, err, usermod.ErrInvalidSigner)
		}
	}
	if asked := f.auth.recorded(); len(asked) != 0 {
		t.Fatalf("asked auth for %v; want nothing", asked)
	}
	f.requireUnchanged(t, before)
}

// TestAbsentAsKeepsKindSigner: each kind names the key of today as its own
// signer: the user key for join and expel, the node key for a contract
// request and an app registration (c7_default).
func TestAbsentAsKeepsKindSigner(t *testing.T) {
	mod := &Module{}
	mod.kinds = mod.newSwarmKinds([]core.Module{&apphostsrc.Module{OptionalDeps: apphostsrc.OptionalDeps{User: mod}}})

	for typ, want := range map[string]usermod.AnswerSigner{
		user.SignedJoinRequest{}.ObjectType():                usermod.AnswerAsUser,
		user.SignedExpelRequest{}.ObjectType():               usermod.AnswerAsUser,
		user.SignedContractRequest{}.ObjectType():            usermod.AnswerAsNode,
		apphost.SignedRegisterIdentityRequest{}.ObjectType(): usermod.AnswerAsNode,
	} {
		kind, ok := mod.kinds.answers[typ]
		if !ok {
			t.Fatalf("no answer kind for %v", typ)
		}
		if got := kind.Signer(nil); got != want {
			t.Errorf("%v: signer %q; want %q", typ, got, want)
		}
	}
}

// TestAnswerAsNodeOnJoinAndExpelHasNoPower: as=node on the approval of a join
// or an expulsion answers "no power", signs nothing and writes nothing, since
// the user key signs those. A decline as=node is the node's Decline.
func TestAnswerAsNodeOnJoinAndExpelHasNoPower(t *testing.T) {
	reqs := answerRequests()
	for _, req := range []astral.Object{reqs[1], reqs[2]} {
		t.Run(req.ObjectType(), func(t *testing.T) {
			f, _ := userKeyFixture(t, req)
			id := mustID(t, req)
			before := SwarmIDsForTest(f.mod.swarmState)

			requireRefusal(t, f.answerAs(t, f.mod.Identity(), id, "approve", "node", ""), usermod.ErrNoPower.Error())
			f.requireUnchanged(t, before)

			f.mod.Crypto = nodeKeyCrypto{key: f.key}
			objs := f.answerAs(t, f.mod.Identity(), id, "decline", "node", "")
			d, ok := objs[0].(*user.SignedDecline)
			if !ok || d.IsNil() || !d.Issuer.IsEqual(f.nodeID) {
				t.Fatalf("declined %v; want the node's Decline", objs)
			}
		})
	}
}

// TestAnswerAsUserGate: as=user is allowed to the user, to the appointed
// manager on a query from this node, and to a caller that may sign with the
// user key; this node, the manager on an mcp query, and any other app get "no
// power" and nothing is written (c7_asuser_gate). The kind action allows
// every caller here, so the gate alone decides.
func TestAnswerAsUserGate(t *testing.T) {
	manager, sudo := astral.GenerateIdentity(), astral.GenerateIdentity()
	for _, c := range []struct {
		name   string
		caller func(f *answerFixture) *astral.Identity
		origin string
		allow  bool
	}{
		{"the user", func(f *answerFixture) *astral.Identity { return f.mod.Identity() }, "", true},
		{"the manager on a local query", func(*answerFixture) *astral.Identity { return manager }, astral.OriginLocal, true},
		{"a caller that may sign as the user", func(*answerFixture) *astral.Identity { return sudo }, "", true},
		{"this node", func(f *answerFixture) *astral.Identity { return f.nodeID }, "", false},
		{"the manager on an mcp query", func(*answerFixture) *astral.Identity { return manager }, astral.OriginMCP, false},
		{"another app", func(*answerFixture) *astral.Identity { return astral.GenerateIdentity() }, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			req := answerRequests()[0]
			f, key := userKeyFixture(t, req)
			f.mod.Crypto = sudoCrypto{nodeKeyCrypto: nodeKeyCrypto{key: key}, sudo: sudo}
			f.mod.Sys = &tokenIssuer{manager: manager}
			id := mustID(t, req)
			before := SwarmIDsForTest(f.mod.swarmState)

			objs := f.answerAs(t, c.caller(f), id, "decline", "user", c.origin)

			if !c.allow {
				requireRefusal(t, objs, usermod.ErrNoPower.Error())
				f.requireUnchanged(t, before)
				return
			}
			d, ok := objs[0].(*user.SignedDecline)
			if !ok || d.IsNil() || !d.Issuer.IsEqual(f.mod.Identity()) {
				t.Fatalf("answered %v; want the user's Decline", objs)
			}
		})
	}
}

// TestDeclineAsUserSignedByUserKey: a decline as=user is a Decline whose
// Issuer is the user, signed by the user key, and a repeat answers the same
// entry and writes nothing. On a node that holds no user key the decline
// fails with the signer's error and writes nothing.
func TestDeclineAsUserSignedByUserKey(t *testing.T) {
	req := answerRequests()[0]
	f, key := userKeyFixture(t, req)
	id, userID := mustID(t, req), f.mod.Identity()

	first := f.answerAs(t, userID, id, "decline", "user", "")
	after := SwarmIDsForTest(f.mod.swarmState)
	second := f.answerAs(t, userID, id, "decline", "user", "")

	d, ok := first[0].(*user.SignedDecline)
	if !ok || d.IsNil() || !d.Issuer.IsEqual(userID) || !d.RequestID.IsEqual(id) {
		t.Fatalf("answered %v; want the user's Decline of %v", first, id)
	}
	if err := secp256k1mod.VerifyASN1(secp256k1.PublicKey(key), d.SignableHash(), d.IssuerSig); err != nil {
		t.Fatalf("the user key did not sign the decline: %v", err)
	}
	requireEntry(t, second[0], mustID(t, d))
	f.requireUnchanged(t, after)

	keyless, _ := userKeyFixture(t, req)
	keyless.mod.Crypto = nodeKeyCrypto{key: keyless.key}
	before := SwarmIDsForTest(keyless.mod.swarmState)
	objs := keyless.answerAs(t, keyless.mod.Identity(), id, "decline", "user", "")
	e, isErr := objs[0].(astral.Error)
	if !isErr || !strings.Contains(e.Error(), "sign the decline") {
		t.Fatalf("answered %v; want the signer's error", objs)
	}
	keyless.requireUnchanged(t, before)
}

// TestAbsentAsGatesTheUserKeyDefault: an approval with no as of a join
// request, an expel request, or a request whose kind names the user key as
// its own signer, as an app request of level user does, chooses the user key,
// so the gate of the user key decides (c7_asuser_gate): this node and any
// other app get "no power" and nothing is written, though the kind action
// allows them. The user and a caller that may sign as the user pass the gate,
// and an expulsion they approve is the user's ban.
//
// why a stub on the contract request: the gate reads only the kind's signer,
// and the stub gives a kind with a request window the user key signs by
// default (customRequestSigner is tested in apphost).
func TestAbsentAsGatesTheUserKeyDefault(t *testing.T) {
	sudo := astral.GenerateIdentity()
	reqs := answerRequests()
	calls := 0
	userSigned := stubKind(&calls)
	userSigned.signer = usermod.AnswerAsUser
	kinds := maps.Clone(ownAnswerKinds)
	kinds[reqs[0].ObjectType()] = userSigned
	withAnswerKinds(t, kinds)

	for _, req := range reqs {
		t.Run(req.ObjectType(), func(t *testing.T) {
			for _, c := range []struct {
				name   string
				caller func(f *answerFixture) *astral.Identity
			}{
				{"this node", func(f *answerFixture) *astral.Identity { return f.nodeID }},
				{"another app", func(*answerFixture) *astral.Identity { return astral.GenerateIdentity() }},
			} {
				f, key := userKeyFixture(t, req)
				f.mod.Crypto = sudoCrypto{nodeKeyCrypto: nodeKeyCrypto{key: key}, sudo: sudo}
				f.mod.Sys = &tokenIssuer{manager: astral.GenerateIdentity()}
				before := SwarmIDsForTest(f.mod.swarmState)

				requireRefusal(t, f.answer(t, c.caller(f), mustID(t, req), "approve", ""), usermod.ErrNoPower.Error())
				f.requireUnchanged(t, before)
			}
			if calls != 0 {
				t.Fatalf("the kind approved %d times; want none", calls)
			}
		})
	}

	for _, c := range []struct {
		name   string
		caller func(f *answerFixture) *astral.Identity
	}{
		{"the user", func(f *answerFixture) *astral.Identity { return f.mod.Identity() }},
		{"a caller that may sign as the user", func(*answerFixture) *astral.Identity { return sudo }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, key := userKeyFixture(t, reqs[1])
			f.mod.Crypto = sudoCrypto{nodeKeyCrypto: nodeKeyCrypto{key: key}, sudo: sudo}
			f.mod.Sys = &tokenIssuer{manager: astral.GenerateIdentity()}

			objs := f.answer(t, c.caller(f), mustID(t, reqs[1]), "approve", "")

			e, ok := objs[0].(*user.SignedExpulsion)
			if len(objs) != 1 || !ok || e.IsNil() || !e.Issuer.IsEqual(f.mod.Identity()) {
				t.Fatalf("answered %v; want the user's ban", objs)
			}
		})
	}
}
