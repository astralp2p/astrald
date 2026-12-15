package swarmstate

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

var (
	manageSwarmAction    = user.ManageSwarmAction{}.ObjectType()
	manageUserDataAction = user.ManageUserDataAction{}.ObjectType()
)

// withPermits returns a contract from issuer to subject that carries a
// permit for each action, expiring at until.
func withPermits(t *testing.T, issuer, subject key, until time.Time, actions ...string) *auth.SignedContract {
	t.Helper()
	c := &auth.Contract{Issuer: issuer.id, Subject: subject.id, ExpiresAt: astral.Time(until)}
	for _, action := range actions {
		c.Permits = append(c.Permits, &auth.Permit{Action: astral.String8(action)})
	}
	return signContract(t, c, issuer, subject)
}

// managementCases: a management contract enters when the user issued it and its
// subject is not the user, whether or not the set holds a Membership of the
// subject, so the verdict does not depend on the order the set grows in. A
// contract that names the member permit beside another permit is no
// Membership, whoever issued it.
func managementCases(t *testing.T, u, m key) []anchorCase {
	h, x := newKey(), newKey()
	soon, late := time.Now().Add(30*time.Minute), time.Now().Add(2*time.Hour)
	set := []astral.Object{membership(t, u, h), membership(t, u, m), withPermits(t, u, h, soon, manageSwarmAction)}

	return []anchorCase{
		{"ManagementFromUserToMember", set, withPermits(t, u, m, soon, manageSwarmAction), Accept},
		{"ManagementWithoutMembershipAccepted", set, withPermits(t, u, x, soon, manageSwarmAction), Accept},
		{"ManagementOutlastingMembershipAccepted", set, withPermits(t, u, m, late, manageUserDataAction), Accept},
		{"ManagementFromHolderRejected", set, withPermits(t, h, m, soon, manageUserDataAction), Reject},
		{"ManagementFromMemberRejected", set, withPermits(t, m, h, soon, manageSwarmAction), Reject},
		{"ManagementFromStrangerRejected", set, withPermits(t, x, m, soon, manageUserDataAction), Reject},
		{"ManagementToUserRejected", set, withPermits(t, u, u, soon, manageSwarmAction), Reject},
		{"ManagementFromHolderToUserRejected", set, withPermits(t, h, u, soon, manageUserDataAction), Reject},
		{"MemberAndManagementPermitsRejected", set, withPermits(t, u, x, soon, memberAction, manageSwarmAction), Reject},
		{"MemberAndOtherPermitsRejected", set, withPermits(t, u, x, soon, memberAction, otherAction), Reject},
		{"MemberAndOtherPermitsOfMemberRejected", set, withPermits(t, m, x, soon, otherAction, memberAction), Reject},
	}
}
