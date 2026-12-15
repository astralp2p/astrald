package user

import (
	"errors"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	apphostsrc "github.com/astralp2p/astrald/mod/apphost/src"
	usermod "github.com/astralp2p/astrald/mod/user"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// appRequest returns an app request host filed for a new app at level, open
// for user.RequestTimeout, with a valid signature marker.
func appRequest(host *astral.Identity, level apphost.ApproverLevel) *apphost.SignedCustomRequest {
	return &apphost.SignedCustomRequest{
		CustomRequest: apphost.NewCustomRequest(host, astral.GenerateIdentity(), level, "", []byte("payload"), 0),
		FiledBySig:    validSig(),
	}
}

// appRequestResult returns host's result, with a valid signature marker, that
// closes the request req with the answer answer as verdict.
func appRequestResult(host *astral.Identity, req, answer *astral.ObjectID, verdict apphost.CustomVerdict) *apphost.SignedCustomRequestResult {
	return &apphost.SignedCustomRequestResult{CustomRequestResult: &apphost.CustomRequestResult{
		Host: host, RequestID: req, AnswerID: answer, Verdict: verdict,
	}, HostSig: validSig()}
}

// signedApproval returns issuer's Approval of the request id, with a valid
// signature marker.
func signedApproval(issuer *astral.Identity, id *astral.ObjectID) *user.SignedApproval {
	return &user.SignedApproval{Approval: user.NewApproval(issuer, id), IssuerSig: validSig()}
}

// TestManagerMayAnswerAppRequest: the appointed manager holds the answer
// action of an app request on a query from this node, as of every kind of the
// table, and not on a query from a link.
func TestManagerMayAnswerAppRequest(t *testing.T) {
	authority, _, _, manager := managerWalk(t)
	if !authority.Authorize(localQuery(astral.OriginLocal), approveAppRequest.action(manager)) {
		t.Fatal("the manager on a local query may not answer an app request")
	}
	if authority.Authorize(localQuery(astral.OriginNetwork), approveAppRequest.action(manager)) {
		t.Fatal("the manager on a query from a link may answer an app request")
	}
}

// TestApproveCustomRequestUserLevelAsNodeHasNoPower: an approval with
// as=node of an app request of level user answers "no power" and writes
// nothing, even for a caller the answer action allows, since only the user
// key closes such a request.
func TestApproveCustomRequestUserLevelAsNodeHasNoPower(t *testing.T) {
	f := newAnswerFixture(t, true)
	f.mod.kinds = f.mod.newSwarmKinds([]core.Module{&apphostsrc.Module{OptionalDeps: apphostsrc.OptionalDeps{User: f.mod}}})
	accept := func(swarmstate.View, astral.Object) swarmstate.Verdict { return swarmstate.Accept }
	f.mod.swarmState = swarmstate.New(newMemFiles(), f.mod.kinds.swarm, func(astral.Object) error { return nil }, accept)
	req := appRequest(astral.GenerateIdentity(), apphost.ApproverUser)
	if _, err := f.mod.swarmState.Add(nil, req); err != nil {
		t.Fatalf("add the request: %v", err)
	}
	id := mustID(t, req)
	before := SwarmIDsForTest(f.mod.swarmState)

	requireRefusal(t, f.answerAs(t, astral.GenerateIdentity(), id, "approve", "node", ""), usermod.ErrNoPower.Error())
	if _, err := f.mod.AnswerAs(astral.NewContext(nil), astral.GenerateIdentity(), id, true, usermod.AnswerAsNode); !errors.Is(err, usermod.ErrNoPower) {
		t.Fatalf("AnswerAs as=node = %v; want %v", err, usermod.ErrNoPower)
	}
	f.requireUnchanged(t, before)
}

// TestCustomResultAdmissionIsOrderFree: two stores with the kinds of
// mod/apphost that receive the same entries in different orders, each
// retrying what is not admissible yet, end with the same entries: the results
// of an app request on a node's approval at level manage_swarm and on the
// user's approval at level user, and never the result on a node's approval at
// level user.
func TestCustomResultAdmissionIsOrderFree(t *testing.T) {
	f := newStoreFixture(t, true)
	f.withKinds(t, &apphostsrc.Module{})
	host, node := astral.GenerateIdentity(), astral.GenerateIdentity()

	swarmLevel, userLevel := appRequest(host, apphost.ApproverManageSwarm), appRequest(host, apphost.ApproverUser)
	swarmID, userID := mustID(t, swarmLevel), mustID(t, userLevel)
	byNode, byUser, nodeOnUser := signedApproval(node, swarmID), signedApproval(f.userID, userID), signedApproval(node, userID)
	rejected := appRequestResult(host, userID, mustID(t, nodeOnUser), apphost.CustomApproved)
	entries := []astral.Object{
		nodeContract(f.userID, host), nodeContract(f.userID, node),
		swarmLevel, userLevel, byNode, byUser, nodeOnUser,
		appRequestResult(host, swarmID, mustID(t, byNode), apphost.CustomApproved),
		appRequestResult(host, userID, mustID(t, byUser), apphost.CustomApproved),
		rejected,
	}

	// admitAll adds entries to a new store in order, again and again while an
	// entry is not admissible yet and a pass admits something, and returns the
	// IDs the store ends with, sorted.
	admitAll := func(order []astral.Object) []string {
		store := f.mod.newSwarmState(newMemFiles())
		pending := order
		for progress := true; progress; {
			progress = false
			var next []astral.Object
			for _, e := range pending {
				_, err := store.Add(f.mod.ctx, e)
				if errors.Is(err, swarmstate.ErrNotYet) {
					next = append(next, e)
					continue
				}
				progress = true
			}
			pending = next
		}
		var ids []string
		for _, id := range SwarmIDsForTest(store) {
			ids = append(ids, id.String())
		}
		slices.Sort(ids)
		return ids
	}

	var want []string
	for _, e := range entries {
		if e != rejected {
			want = append(want, mustID(t, e).String())
		}
	}
	slices.Sort(want)

	reversed := slices.Clone(entries)
	slices.Reverse(reversed)
	for i := range entries {
		for _, order := range [][]astral.Object{
			append(slices.Clone(entries[i:]), entries[:i]...),
			append(slices.Clone(reversed[i:]), reversed[:i]...),
		} {
			if got := admitAll(order); !slices.Equal(got, want) {
				t.Fatalf("order from %v: the store holds %v; want %v", mustID(t, order[0]), got, want)
			}
		}
	}
}
