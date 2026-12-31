package apphost

import (
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	authapi "github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	authmod "github.com/astralp2p/astrald/mod/auth"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// entriesUser is the SwarmState of a node whose swarm's user is owner.
type entriesUser struct {
	usermod.Module
	owner   *astral.Identity
	entries map[astral.ObjectID]astral.Object
}

func (u *entriesUser) Identity() *astral.Identity { return u.owner }

func (u *entriesUser) SwarmGet(id *astral.ObjectID) (astral.Object, bool) {
	obj, ok := u.entries[*id]
	return obj, ok
}

// managersAuth allows SwarmManagerRole to the identities in managers.
type managersAuth struct {
	authmod.Module
	managers []*astral.Identity
}

func (a managersAuth) Authorize(_ *astral.Context, object astral.Object) bool {
	action, valid := object.(authapi.Authorizable)
	if !valid {
		return false
	}

	_, ok := action.(*userapi.SwarmManagerRole)
	return ok && slices.ContainsFunc(a.managers, action.Actor().IsEqual)
}

// TestSeesAppEntry: an app sees one entry of SwarmState when it is
// an AppRequest the app filed or is the subject of, an answer to one whose
// issuer is the swarm's user or holds SwarmManagerRole, or a contract whose
// issuer or subject is the app. It sees nothing of the swarm as a whole, and
// nothing else.
func TestSeesAppEntry(t *testing.T) {
	owner, manager, outsider := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	app, subject, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()

	request := &apphost.SignedAppRequest{AppRequest: apphost.NewAppRequest(app, subject, "play"), FiledBySig: fakeSig}
	otherRequest := &apphost.SignedAppRequest{AppRequest: apphost.NewAppRequest(other, other, "play"), FiledBySig: fakeSig}
	requestID, otherRequestID := entryID(t, request), entryID(t, otherRequest)
	approvalBy := func(issuer *astral.Identity, id *astral.ObjectID) *userapi.SignedApproval {
		return &userapi.SignedApproval{Approval: userapi.NewApproval(issuer, id), IssuerSig: fakeSig}
	}
	declineBy := func(issuer *astral.Identity, id *astral.ObjectID) *userapi.SignedDecline {
		return &userapi.SignedDecline{Decline: userapi.NewDecline(issuer, id), IssuerSig: fakeSig}
	}

	set := map[astral.ObjectID]astral.Object{}
	add := func(e astral.Object) *astral.ObjectID {
		id := entryID(t, e)
		set[*id] = e
		return id
	}
	add(request)
	add(otherRequest)
	join := add(&apphost.SignedAppGroupJoinRequest{AppGroupJoinRequest: apphost.NewAppGroupJoinRequest(app, requestID), FiledBySig: fakeSig})
	missing := entryID(t, request.AppRequest)
	registration := add(registrationFiledBy(app))
	contractOf := func(issuer, subject *astral.Identity) *authapi.SignedContract {
		return &authapi.SignedContract{Contract: &authapi.Contract{Issuer: issuer, Subject: subject}, IssuerSig: fakeSig}
	}

	tests := []struct {
		name  string
		actor *astral.Identity
		entry *astral.ObjectID
		want  bool
	}{
		{"its own request", app, requestID, true},
		{"a request naming it as subject", subject, requestID, true},
		{"another app's request", app, otherRequestID, false},
		{"a request of no concern", outsider, requestID, false},
		{"a user's approval of its request", app, add(approvalBy(owner, requestID)), true},
		{"a manager's approval of its request", app, add(approvalBy(manager, requestID)), true},
		{"a manager's decline of its request", subject, add(declineBy(manager, requestID)), true},
		{"a non-manager's approval of its request", app, add(approvalBy(outsider, requestID)), false},
		{"a non-manager's decline of its request", app, add(declineBy(outsider, requestID)), false},
		{"a manager's approval of another app's request", app, add(approvalBy(manager, otherRequestID)), false},
		{"an approval of a request the set lacks", app, add(approvalBy(manager, missing)), false},
		{"an approval naming no request", app, add(&userapi.SignedApproval{Approval: &userapi.Approval{Issuer: manager}}), false},
		{"its own request to join a group", app, join, true},
		{"another app's request to join a group", other, join, false},
		{"a manager's decline of its join", app, add(declineBy(manager, join)), true},
		{"a manager's decline of another app's join", other, add(declineBy(manager, join)), false},
		{"a non-manager's decline of its join", app, add(declineBy(outsider, join)), false},
		{"a contract it issued", app, add(contractOf(app, other)), true},
		{"a contract naming it as subject", app, add(contractOf(owner, app)), true},
		{"a contract of no concern", app, add(contractOf(owner, other)), false},
		{"an entry of another kind", app, registration, false},
		{"an entry the set lacks", app, missing, false},
		{"no entry", app, nil, false},
	}
	mod := &Module{
		Deps:         Deps{Auth: managersAuth{managers: []*astral.Identity{manager}}},
		OptionalDeps: OptionalDeps{User: &entriesUser{owner: owner, entries: set}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &userapi.SeeSwarmAction{Check: authapi.NewCheck(tt.actor), EntryID: tt.entry}
			if got := mod.seesAppEntry(astral.NewContext(nil), a); got != tt.want {
				t.Errorf("allowed %v; want %v", got, tt.want)
			}
		})
	}
}
