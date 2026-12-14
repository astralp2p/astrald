package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	secp256k1mod "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// expelRequestOf returns a stored request, filed now by a new member, to
// expel subject.
func expelRequestOf(subject *astral.Identity) *user.SignedExpelRequest {
	return &user.SignedExpelRequest{ExpelRequest: user.NewExpelRequest(astral.GenerateIdentity(), subject), FiledBySig: validSig()}
}

// userKeyFixture is an answerFixture whose active contract names the user of
// a key its crypto holds, and no other key.
func userKeyFixture(t *testing.T, entries ...astral.Object) (*answerFixture, *crypto.PrivateKey) {
	t.Helper()
	f := newAnswerFixture(t, true, entries...)
	key := secp256k1.New()
	userID := secp256k1.Identity(secp256k1.PublicKey(key))
	if err := f.mod.config.ActiveContract.Set(nil, &auth.SignedContract{Contract: &auth.Contract{Issuer: userID}}); err != nil {
		t.Fatalf("seed the active contract: %v", err)
	}
	f.mod.Crypto = nodeKeyCrypto{key: key}
	return f, key
}

// TestApproveSignsExpulsionWithRequestID: an approval of an expel request
// asks auth for ApproveExpelAction of the request with the caller as actor,
// then writes and answers the user's ban of the request's subject, signed by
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

	first := f.answer(t, caller, id, "approve", "")
	after := SwarmIDsForTest(f.mod.swarmState)
	second := f.answer(t, caller, id, "approve", "")

	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("answered %v, then %v; want one ban each", first, second)
	}
	e, ok := first[0].(*user.SignedExpulsion)
	switch {
	case !ok || e.IsNil():
		t.Fatalf("answered %v; want a %v", first[0], user.SignedExpulsion{}.ObjectType())
	case !e.Issuer.IsEqual(userID), !e.Subject.IsEqual(subject):
		t.Fatalf("answered the ban of %v by %v; want the ban of %v by the user %v", e.Subject, e.Issuer, subject, userID)
	case e.RequestID == nil || !e.RequestID.IsEqual(id):
		t.Fatalf("the ban names the request %v; want %v", e.RequestID, id)
	}
	if err := secp256k1mod.VerifyASN1(secp256k1.PublicKey(key), e.SignableHash(), e.IssuerSig); err != nil {
		t.Fatalf("the user key did not sign the ban: %v", err)
	}
	requireEntry(t, second[0], mustID(t, e))
	if len(after) != 3 || !after[2].IsEqual(mustID(t, e)) {
		t.Fatalf("the set holds %v; want the two entries and the ban", after)
	}
	f.requireUnchanged(t, after)

	for _, action := range f.auth.recorded() {
		got, ok := action.(*user.ApproveExpelAction)
		if !ok || !got.Actor().IsEqual(caller) || !got.RequestID.IsEqual(id) {
			t.Fatalf("asked auth for %v; want %v of %v for %v", action, user.ApproveExpelAction{}.ObjectType(), id, caller)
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

	objs := f.answer(t, astral.GenerateIdentity(), mustID(t, req), "approve", "")

	requireRefusal(t, objs, usermod.ErrExpelSwarmUser.Error())
	f.requireUnchanged(t, before)
}

// TestUserAndHolderApproveExpelRequest runs the auth walk with the handlers
// this module registers: a ManageSwarmAction holder approves an expel request
// with the ban the user key signs, and the user's approval returns that ban.
// This node, though it holds ManageSwarmAction, the request's filer, a
// ManageUserDataAction holder, and the manager get "no power" and write
// nothing.
func TestUserAndHolderApproveExpelRequest(t *testing.T) {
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

	swarmManager := astral.GenerateIdentity()
	seedMember(t, authority, userID, nodeID, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, swarmManager, time.Hour, manageSwarmAction)
	seedMember(t, authority, userID, req.FiledBy, time.Hour, manageUserDataAction)

	approve := func(caller *astral.Identity) []astral.Object {
		q := query.New(caller, nodeID, user.OpAnswerRequest+"?id="+id.String()+"&answer=approve", nil)
		objs, err := routeOp(t, mod.OpAnswerRequest, q, "", nil)
		if err != nil {
			t.Fatalf("route: %v", err)
		}
		return objs
	}

	for _, actor := range []struct {
		name string
		id   *astral.Identity
	}{
		{"this node, a ManageSwarmAction holder", nodeID},
		{"the filer, a ManageUserDataAction holder", req.FiledBy},
		{"a manager no user contract names", astral.GenerateIdentity()},
	} {
		before := SwarmIDsForTest(mod.swarmState)
		requireRefusal(t, approve(actor.id), usermod.ErrNoPower.Error())
		if got := SwarmIDsForTest(mod.swarmState); len(got) != len(before) {
			t.Fatalf("%s: the set holds %v; want %v, nothing written", actor.name, got, before)
		}
	}

	objs := approve(swarmManager)
	if len(objs) != 1 {
		t.Fatalf("the holder's approval answered %v; want the ban", objs)
	}
	e, ok := objs[0].(*user.SignedExpulsion)
	if !ok || e.IsNil() || !e.Issuer.IsEqual(userID) || !e.Subject.IsEqual(req.Subject) {
		t.Fatalf("the holder's approval answered %v; want the user's ban of %v", objs[0], req.Subject)
	}
	if _, stored := mod.swarmState.Get(mustID(t, e)); !stored {
		t.Fatal("the set does not hold the ban")
	}

	objs = approve(userID)
	if len(objs) != 1 || mustID(t, objs[0]).String() != mustID(t, e).String() {
		t.Fatalf("the user's approval answered %v; want the stored ban %v", objs, e)
	}
}
