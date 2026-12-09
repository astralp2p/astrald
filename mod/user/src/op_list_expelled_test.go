package user

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
)

// TestListExpelledReadsStore: user.list_expelled streams the bans in SwarmState
// that the active user issued, the first of each subject alone, in set order,
// then EOS; a ban of another issuer in the set is left out.
func TestListExpelledReadsStore(t *testing.T) {
	userID := astral.GenerateIdentity()
	s1, s2 := astral.GenerateIdentity(), astral.GenerateIdentity()
	first, second := sampleSigned(userID, s1), sampleSigned(userID, s2)
	mod := &Module{Deps: Deps{Auth: &recordingAuth{verdict: true}}}
	err := mod.config.ActiveContract.Set(nil, &auth.SignedContract{Contract: &auth.Contract{Issuer: userID}})
	if err != nil {
		t.Fatalf("seed active contract: %v", err)
	}
	seedBans(t, mod, first, sampleSigned(astral.GenerateIdentity(), s1), second, laterBan(userID, s1))

	caller := astral.GenerateIdentity()
	objs, err := routeOp(t, mod.OpListExpelled, query.New(caller, caller, user.OpListExpelled, nil), "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}

	if len(objs) != 3 {
		t.Fatalf("list_expelled answered %d objects %v; want two bans and EOS", len(objs), objs)
	}
	var listed []*user.SignedExpulsion
	for _, obj := range objs[:2] {
		ban, ok := obj.(*user.SignedExpulsion)
		if !ok {
			t.Fatalf("list_expelled answered %v; want a ban", obj)
		}
		listed = append(listed, ban)
	}
	if !sameBans(t, listed, []*user.SignedExpulsion{first, second}) {
		t.Errorf("list_expelled listed %v; want the user's first ban of each subject, in set order", listed)
	}
	if _, ok := objs[2].(*astral.EOS); !ok {
		t.Errorf("list_expelled ended with %v; want EOS", objs[2])
	}
}
