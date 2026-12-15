package services

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/events"
	"github.com/astralp2p/astral-go/api/services"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// The re-check triggers: a contract the auth index adds schedules its
// parties, except a Membership and a management contract, whose changes the
// mod/user member and power events report; a withdrawal and a power event
// schedule every follow.

// triggerModule returns a module of node self whose auth runs the change
// callbacks a test fires, with watchAuthority registered and no re-check
// goroutine, so the schedule stays readable.
func triggerModule(t *testing.T) (*Module, *permitAuth, *astral.Identity) {
	t.Helper()
	self := astral.GenerateIdentity()
	a := &permitAuth{}
	mod := &Module{Deps: Deps{Auth: a}, node: &swarmNode{id: self}}
	mod.watchAuthority()
	return mod, a, self
}

// scheduled returns the identities waiting for a re-check, whether every
// follow waits, and how many changes were scheduled.
func scheduled(mod *Module) (ids []*astral.Identity, all bool, changes uint64) {
	w := &mod.authority
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range w.pending {
		ids = append(ids, id)
	}
	return ids, w.all, w.changes
}

// requireNothingScheduled fails when mod scheduled any re-check.
func requireNothingScheduled(t *testing.T, mod *Module) {
	t.Helper()
	if ids, all, changes := scheduled(mod); len(ids) != 0 || all || changes != 0 {
		t.Fatalf("scheduled %v, all %v, %d changes; want nothing", ids, all, changes)
	}
}

// requireAllScheduled fails unless mod scheduled a re-check of every follow.
func requireAllScheduled(t *testing.T, mod *Module) {
	t.Helper()
	if _, all, _ := scheduled(mod); !all {
		t.Fatal("no re-check of every follow scheduled")
	}
}

// TestIndexedMembershipSchedulesNothing: a Membership entering the auth
// index schedules no re-check; the member events do (TestMemberEventsRefreshMembers).
func TestIndexedMembershipSchedulesNothing(t *testing.T) {
	mod, a, self := triggerModule(t)
	c, err := userapi.NewMembership(astral.GenerateIdentity(), self, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	a.indexed(&auth.SignedContract{Contract: c})

	requireNothingScheduled(t, mod)
}

// TestIndexedManagementContractSchedulesNothing: a management contract of
// either permit entering the auth index schedules no re-check; the power
// event does (TestPowerChangedSchedulesAll).
func TestIndexedManagementContractSchedulesNothing(t *testing.T) {
	for _, action := range userapi.ManagementActions {
		t.Run(action, func(t *testing.T) {
			mod, a, self := triggerModule(t)
			c, err := userapi.NewManagementContract(astral.GenerateIdentity(), self, action, astral.Time(time.Now().Add(time.Hour)))
			if err != nil {
				t.Fatal(err)
			}

			a.indexed(&auth.SignedContract{Contract: c})

			requireNothingScheduled(t, mod)
		})
	}
}

// TestPermitContractStillSchedulesItsParties: any other contract entering
// the auth index, such as one that grants a service permit, schedules a
// re-check of its issuer and its subject.
func TestPermitContractStillSchedulesItsParties(t *testing.T) {
	mod, a, self := triggerModule(t)
	app := astral.GenerateIdentity()

	a.indexed(&auth.SignedContract{Contract: &auth.Contract{
		Issuer:  self,
		Subject: app,
		Permits: []*auth.Permit{{Action: astral.String8(services.ServiceDiscoveryAction{}.ObjectType())}},
	}})

	ids, all, _ := scheduled(mod)
	if all || len(ids) != 2 || !containsID(ids, self) || !containsID(ids, app) {
		t.Fatalf("scheduled %v, all %v; want the issuer and the subject", ids, all)
	}
}

// TestWithdrawalStillSchedulesAll: a withdrawal schedules a re-check of every
// follow.
func TestWithdrawalStillSchedulesAll(t *testing.T) {
	mod, a, _ := triggerModule(t)

	a.withdrawn(astral.GenerateIdentity())

	requireAllScheduled(t, mod)
}

// TestPowerChangedSchedulesAll: this node's SwarmMemberPowerChanged event
// schedules a re-check of every follow, and one another node sends schedules
// nothing.
func TestPowerChangedSchedulesAll(t *testing.T) {
	mod, _, self := triggerModule(t)
	changed := &events.Event{Data: &userapi.SwarmMemberPowerChanged{NodeID: astral.GenerateIdentity()}}

	if err := mod.ReceiveObject(&linkDrop{sender: astral.GenerateIdentity(), obj: changed}); err != nil {
		t.Fatal(err)
	}
	requireNothingScheduled(t, mod)

	if err := mod.ReceiveObject(&linkDrop{sender: self, obj: changed}); err != nil {
		t.Fatal(err)
	}
	requireAllScheduled(t, mod)
}

// containsID reports whether ids holds id.
func containsID(ids []*astral.Identity, id *astral.Identity) bool {
	for _, x := range ids {
		if x.IsEqual(id) {
			return true
		}
	}
	return false
}
