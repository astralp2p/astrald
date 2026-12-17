package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	secp256k1api "github.com/astralp2p/astral-go/api/secp256k1"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// expelRequestOf returns a stored request, filed now by a new member, to
// expel subject.
func expelRequestOf(subject *astral.Identity) *userapi.SignedExpelRequest {
	return &userapi.SignedExpelRequest{ExpelRequest: userapi.NewExpelRequest(astral.GenerateIdentity(), subject), FiledBySig: validSig()}
}

// userKeyFixture is an answerFixture whose active contract names the user of
// a key its crypto holds, and no other key.
func userKeyFixture(t *testing.T, entries ...astral.Object) (*answerFixture, *crypto.PrivateKey) {
	t.Helper()
	f := newAnswerFixture(t, true, entries...)
	key := secp256k1api.New()
	userID := secp256k1api.Identity(secp256k1api.PublicKey(key))
	if err := setActive(f.mod, userID, &auth.SignedContract{Contract: &auth.Contract{Issuer: userID}}); err != nil {
		t.Fatalf("seed the active contract: %v", err)
	}
	f.mod.Crypto = nodeKeyCrypto{key: key}
	return f, key
}

// TestApproveSignsExpulsionWithRequestID: an approval of an expel request as
// the user asks auth for ApproveExpelAction of the request with the user as
// actor, then writes and answers the user's ban of the request's subject, signed by
// the user key and naming the request as RequestID. A second approval answers
// the same ban and writes nothing.
//
// why a ban with no request in the set: the lookup of an earlier approval
// reads every ban, and the ban of a user.expel names no request.
func TestApproveSignsExpulsionWithRequestID(t *testing.T) {
	subject := astral.GenerateIdentity()
	req := expelRequestOf(subject)
	f, key := userKeyFixture(t, sampleSigned(astral.GenerateIdentity(), astral.GenerateIdentity()), req)
	userID := f.mod.Identity()
	id, caller := mustID(t, req), astral.GenerateIdentity()

	first := f.answerAs(t, caller, id, "approve", "user", "")
	after := SwarmIDsForTest(f.mod.swarmState)
	second := f.answerAs(t, caller, id, "approve", "user", "")

	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("answered %v, then %v; want one ban each", first, second)
	}
	e, ok := first[0].(*userapi.SignedExpulsion)
	switch {
	case !ok || e.IsNil():
		t.Fatalf("answered %v; want a %v", first[0], userapi.SignedExpulsion{}.ObjectType())
	case !e.Issuer.IsEqual(userID), !e.Subject.IsEqual(subject):
		t.Fatalf("answered the ban of %v by %v; want the ban of %v by the user %v", e.Subject, e.Issuer, subject, userID)
	case e.RequestID == nil || !e.RequestID.IsEqual(id):
		t.Fatalf("the ban names the request %v; want %v", e.RequestID, id)
	}
	if err := secp256k1mod.VerifyASN1(secp256k1api.PublicKey(key), e.SignableHash(), e.IssuerSig); err != nil {
		t.Fatalf("the user key did not sign the ban: %v", err)
	}
	requireEntry(t, second[0], mustID(t, e))
	if len(after) != 3 || !after[2].IsEqual(mustID(t, e)) {
		t.Fatalf("the set holds %v; want the two entries and the ban", after)
	}
	f.requireUnchanged(t, after)

	for _, action := range f.auth.recorded() {
		got, ok := action.(*userapi.ApproveExpelAction)
		if !ok || !got.Actor().IsEqual(userID) || !got.RequestID.IsEqual(id) {
			t.Fatalf("asked auth for %v; want %v of %v for %v", action, userapi.ApproveExpelAction{}.ObjectType(), id, userID)
		}
	}
}

// TestApproveRefusesExpelOfTheUser: an approval of a request to expel the
// user answers ErrExpelSwarmUser and writes nothing.
func TestApproveRefusesExpelOfTheUser(t *testing.T) {
	f, _ := userKeyFixture(t)
	req := expelRequestOf(f.mod.Identity())
	if _, err := f.mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}
	before := SwarmIDsForTest(f.mod.swarmState)

	objs := f.answerAs(t, astral.GenerateIdentity(), mustID(t, req), "approve", "user", "")

	requireRefusal(t, objs, usermod.ErrExpelSwarmUser.Error())
	f.requireUnchanged(t, before)
}

// TestOnlyUserMayApproveExpelRequest runs the auth walk with the handlers
// this module registers: the user approves an expel request as the user, and
// signed as the node by this node or by the user it gets "no power". A
// Privileged node, the request's filer and an identity no user contract names
// may not call the op, and nothing is written.
func TestOnlyUserMayApproveExpelRequest(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := answerWalk(t, userID, nodeID)
	mod.Crypto = signingCrypto{}
	mod.ready = make(chan struct{})
	close(mod.ready)
	req := expelRequestOf(astral.GenerateIdentity())
	if _, err := mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}
	id := mustID(t, req)

	privileged := astral.GenerateIdentity()
	seedMember(t, authority, userID, nodeID, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, privileged, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, req.FiledBy, time.Hour, manageUserDataAction)

	approve := func(caller *astral.Identity, as string) []astral.Object {
		q := query.New(caller, nodeID, userapi.OpAnswerRequest+"?id="+id.String()+"&answer=approve&as="+as, nil)
		objs, err := routeOp(t, mod.OpAnswerRequest, q, "", nil)
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		return objs
	}

	for _, actor := range []struct {
		name   string
		id     *astral.Identity
		as     string
		refuse error
	}{
		{"this Privileged node as the node", nodeID, "node", usermod.ErrNoPower},
		{"the user as the node", userID, "", usermod.ErrNoPower},
		{"a Privileged node", privileged, "node", auth.ErrNotPermitted},
		{"the filer", req.FiledBy, "node", auth.ErrNotPermitted},
		{"an identity no user contract names", astral.GenerateIdentity(), "node", auth.ErrNotPermitted},
	} {
		before := SwarmIDsForTest(mod.swarmState)
		requireRefusal(t, approve(actor.id, actor.as), actor.refuse.Error())
		if got := SwarmIDsForTest(mod.swarmState); len(got) != len(before) {
			t.Fatalf("%s: the set holds %v; want %v, nothing written", actor.name, got, before)
		}
	}

	objs := approve(userID, "user")
	if len(objs) != 1 {
		t.Fatalf("the user's approval answered %v; want the ban", objs)
	}
	e, ok := objs[0].(*userapi.SignedExpulsion)
	if !ok || e.IsNil() || !e.Issuer.IsEqual(userID) || !e.Subject.IsEqual(req.Subject) {
		t.Fatalf("the user's approval answered %v; want the user's ban of %v", objs[0], req.Subject)
	}
	if _, stored := mod.swarmState.Get(mustID(t, e)); !stored {
		t.Fatal("the set does not hold the ban")
	}
}
