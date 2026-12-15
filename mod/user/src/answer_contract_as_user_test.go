package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// userKeyWalk is newWalkFixture whose swarm user is the identity of a key
// the module's crypto holds beside the node key. It returns that key.
func userKeyWalk(t *testing.T, powers []string, entries ...astral.Object) (*walkFixture, *crypto.PrivateKey) {
	t.Helper()
	userKey := secp256k1.New()
	f := newWalkFixtureOf(t, secp256k1.Identity(secp256k1.PublicKey(userKey)), powers, entries...)
	f.mod.Crypto = partyKeys{keys: []*crypto.PrivateKey{f.key, userKey}}
	return f, userKey
}

// refuseActorAuth is recordingAuth that allows every action but those whose
// actor is refused.
type refuseActorAuth struct {
	recordingAuth
	refused *astral.Identity
}

func (a *refuseActorAuth) Authorize(ctx *astral.Context, action auth.ActionObject) bool {
	a.recordingAuth.Authorize(ctx, action)
	return !action.Actor().IsEqual(a.refused)
}

// TestContractRequestAsUserIssuesUserLink: the user's approval as=user of a
// Member's contract request writes the user's Approval, the node's proposal
// of the link from the user to the filer, each permit delegable one hop, and
// the user's signature on that link, and answers the Approval. The link
// expires at the request's validity, with no bound from the node's
// ManageSwarmAction contract, and a node without ManageSwarmAction writes the
// same link. A second approval answers the same Approval and writes nothing
// (c7_contract_user).
func TestContractRequestAsUserIssuesUserLink(t *testing.T) {
	for name, powers := range map[string][]string{"a ManageSwarm node": managesSwarm, "a Member node": nil} {
		t.Run(name, func(t *testing.T) {
			f, userKey := userKeyWalk(t, powers)
			req := f.file(t, nil, adminNetworkType, seeObjectsType)
			id, n := mustID(t, req), len(SwarmIDsForTest(f.mod.swarmState))

			first := f.answerAs(t, f.userID, id, "approve", "user", "")
			after := SwarmIDsForTest(f.mod.swarmState)
			second := f.answerAs(t, f.userID, id, "approve", "user", "")

			c := requireBatchOf(t, f.storedAfter(n), req, f.key, userKey)
			if len(first) != 1 || len(second) != 1 {
				t.Fatalf("answered %v, then %v; want one Approval each", first, second)
			}
			requireEntry(t, first[0], after[n])
			requireEntry(t, second[0], after[n])
			f.requireUnchanged(t, after)

			want := authmod.PermitExpiry(req.ContractRequest, authmod.PermitValidity, astral.Time{})
			if !c.ExpiresAt.Time().Equal(want.Time()) {
				t.Errorf("the link expires at %v; want %v, the request's validity with no bound", c.ExpiresAt, want)
			}
		})
	}
}

// TestOwnRequestAsUserTakesUserLinkPath: the user's approval as=user of a
// request the node filed for an app whose key it holds writes the user's
// link to the node, proposed by the node, and no link to the app. The node
// signs that link as its subject, and the contract from the user to the node
// is assembled.
//
// why: appLink would issue the link from the node, and the user signs only
// the link it issues; the host links its app from the user's link as from any
// approver's (apphost linkApp).
func TestOwnRequestAsUserTakesUserLinkPath(t *testing.T) {
	f, userKey := userKeyWalk(t, managesSwarm)
	appKey := secp256k1.New()
	req := f.fileOwn(t, secp256k1.Identity(secp256k1.PublicKey(appKey)), []*crypto.PrivateKey{appKey}, ownPermits()...)
	id, n := mustID(t, req), len(SwarmIDsForTest(f.mod.swarmState))

	if objs := f.answerAs(t, f.userID, id, "approve", "user", ""); len(objs) != 1 {
		t.Fatalf("answered %v; want the user's Approval", objs)
	}
	batch := f.storedAfter(n)
	requireBatchOf(t, batch, req, f.key, userKey)

	store := f.mod.swarmState
	reactors := newSwarmReactors(silentLog(f.nodeID), time.Now, time.After)
	signer := &subjectSigner{node: f.nodeID, sign: (&nodeKey{key: f.key}).sign}
	reactors.attach("subject_signer", usermod.ReactOn(signer.react))
	reactors.attach("assembler", assembler{})
	for range 2 {
		reactors.pass(astral.NewContext(nil), swarmView{store, f.mod.Identity}, store.Add)
	}

	var contracts []*auth.SignedContract
	for _, e := range f.storedAfter(n) {
		if sc, ok := e.(*auth.SignedContract); ok {
			contracts = append(contracts, sc)
		}
	}
	if len(contracts) != 1 || !contracts[0].Issuer.IsEqual(f.userID) || !contracts[0].Subject.IsEqual(f.nodeID) {
		t.Fatalf("assembled %v; want only the contract from the user %v to the node %v", contracts, f.userID, f.nodeID)
	}
	if signatureOf(store, mustID(t, batch[1]), f.nodeID) == nil {
		t.Fatalf("the node did not sign the user's link as its subject")
	}
}

// TestProposalsOfTwoIssuersDoNotCollide: the node proposes the user's link
// for an answer as=user and its own link for its reactor's answer to one
// request, each signed by its issuer. A later answer of each signer returns
// its own stored Approval and writes nothing, and the reactor writes nothing
// once its own link is signed.
//
// why: a lookup by proposer alone took the user's proposal for the node's,
// and the node signed a contract it does not issue.
func TestProposalsOfTwoIssuersDoNotCollide(t *testing.T) {
	f, userKey := userKeyWalk(t, managesSwarm)
	req := f.file(t, managesSwarm, adminNetworkType)
	id, n := mustID(t, req), len(SwarmIDsForTest(f.mod.swarmState))

	f.answerAs(t, f.userID, id, "approve", "user", "")
	requireBatchOf(t, f.storedAfter(n), req, f.key, userKey)
	m := len(SwarmIDsForTest(f.mod.swarmState))
	requireBatch(t, react(t, f.mod), req, f.key)
	after := SwarmIDsForTest(f.mod.swarmState)

	asUser := f.answerAs(t, f.userID, id, "approve", "user", "")
	asNode := f.answerAs(t, f.userID, id, "approve", "", "")
	if len(asUser) != 1 || len(asNode) != 1 {
		t.Fatalf("answered %v as the user and %v as the node; want one Approval each", asUser, asNode)
	}
	requireEntry(t, asUser[0], after[n])
	requireEntry(t, asNode[0], after[m])
	if out := react(t, f.mod); len(out) != 0 {
		t.Fatalf("the reactor wrote %v after its own link; want nothing", out)
	}
	f.requireUnchanged(t, after)
}

// TestContractRequestAsUserNeedsUserPower: an approval as=user by a caller
// that may answer the request and sign with the user key answers "no power"
// and writes nothing when auth does not allow the user to approve it, since
// the user is the link's issuer (c7_writecheck).
func TestContractRequestAsUserNeedsUserPower(t *testing.T) {
	req := answerRequests()[0]
	f, key := userKeyFixture(t, req)
	sudo := astral.GenerateIdentity()
	f.mod.Crypto = sudoCrypto{nodeKeyCrypto: nodeKeyCrypto{key: key}, sudo: sudo}
	f.mod.Sys = &tokenIssuer{}
	authority := &refuseActorAuth{refused: f.mod.Identity()}
	f.mod.Auth = authority
	id := mustID(t, req)
	before := SwarmIDsForTest(f.mod.swarmState)

	requireRefusal(t, f.answerAs(t, sudo, id, "approve", "user", ""), usermod.ErrNoPower.Error())
	f.requireUnchanged(t, before)

	asked := authority.recorded()
	last, ok := asked[len(asked)-1].(*user.ApproveContractRequestAction)
	if !ok || !last.Actor().IsEqual(f.mod.Identity()) {
		t.Fatalf("asked auth for %v last; want the user's ApproveContractRequestAction", asked)
	}
}

// TestAnswerContractReactorHonoursUserDecline: the reactor of a ManageSwarm
// node writes nothing for the request of a ManageSwarm filer that the user
// declined, and still answers one only another member declined (c7_decline).
func TestAnswerContractReactorHonoursUserDecline(t *testing.T) {
	f := newWalkFixture(t, managesSwarm)
	declined := f.file(t, managesSwarm, adminNetworkType)
	other := f.file(t, managesSwarm, adminNetworkType)
	for _, d := range []*user.Decline{
		user.NewDecline(f.userID, mustID(t, declined)),
		user.NewDecline(astral.GenerateIdentity(), mustID(t, other)),
	} {
		if _, err := f.mod.swarmState.Add(nil, &user.SignedDecline{Decline: d, IssuerSig: validSig()}); err != nil {
			t.Fatalf("add the decline: %v", err)
		}
	}

	requireBatch(t, react(t, f.mod), other, f.key)
}
