package user_test

import (
	"strings"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/sys"
	sysClient "github.com/astralp2p/astral-go/api/sys/client"
	userapi "github.com/astralp2p/astral-go/api/user"
	userClient "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
)

// TestInfoAnswersTheAppsOfTheSwarm: a has a manager and b is a plain member
// of its swarm. An app on b and an app on a read every field of a's info, and
// no roster op of a answers them. A node of another swarm and its app read
// nothing, and neither does the app on b once the user expels b.
func TestInfoAnswersTheAppsOfTheSwarm(t *testing.T) {
	a := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	manager := appointManager(t, a)
	userID := a.Bootstrap("").Identity
	waitActiveContract(t, a)
	b := runJoiner(t, a)
	settleJoins(t, a, b)

	local, sibling := provisionApp(t, a), provisionApp(t, b)
	nodetest.WaitFor(t, "a holds the hosting contract of the app on b", func() bool {
		return indexHoldsHostedApp(t, a, sibling)
	})
	for from, app := range map[*nodetest.Node]*astral.Identity{a: local, b: sibling} {
		requireFullInfo(t, userOn(from, a, app), a, manager, userID)
		requireNoRoster(t, userOn(from, a, app))
	}

	other := runClaimed(t, "")
	other.AddEndpoint(a)
	requireNotPermitted(t, "user.info to a node of another swarm", infoError(userOn(other, a, other.Identity())))
	foreign := provisionApp(t, other)
	if err := infoError(userOn(other, a, foreign)); err == nil {
		t.Fatal("a answered its info to an app of another swarm")
	}
	requireNotPermitted(t, "user.info to an app of another swarm", infoError(userOn(a, a, foreign)))

	ctx, cancel := netContext()
	defer cancel()
	if _, err := usersOf(a).Expel(ctx, b.Identity()); err != nil {
		t.Fatalf("expel %v: %v", b.Identity(), err)
	}
	requireNotPermitted(t, "user.info to an app of an expelled host", infoError(userOn(a, a, sibling)))
	requireFullInfo(t, userOn(a, a, local), a, manager, userID)
}

// appointManager appoints a manager on the fresh node n and returns it.
func appointManager(t *testing.T, n *nodetest.Node) *astral.Identity {
	t.Helper()
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := sysClient.New(n.Identity(), core.NewClientAs(n.Node, n.Identity()))
	token, err := client.RegisterManager(ctx, &sys.RegisterManagerRequest{Name: "manager"})
	if err != nil {
		t.Fatalf("sys.register_manager on %v: %v", n.Identity(), err)
	}
	return token.Identity
}

// requireFullInfo checks that client reads every field of the info of n.
func requireFullInfo(t *testing.T, client *userClient.Client, n *nodetest.Node, manager, userID *astral.Identity) {
	t.Helper()
	ctx, cancel := netContext()
	defer cancel()
	info, err := client.Info(ctx)
	if err != nil {
		t.Fatalf("user.info: %v", err)
	}
	if info.State != userapi.StateClaimed || !info.Manager.IsEqual(manager) {
		t.Errorf("state %v, manager %v; want claimed and %v", info.State, info.Manager, manager)
	}
	if info.NodeAlias == "" || info.UserAlias == "" {
		t.Errorf("node alias %q, user alias %q; want both", info.NodeAlias, info.UserAlias)
	}
	if info.Contract == nil || !info.Contract.Subject.IsEqual(n.Identity()) || !info.Contract.Issuer.IsEqual(userID) {
		t.Fatalf("contract %+v; want the one %v issued to %v", info.Contract, userID, n.Identity())
	}
	if !info.ContractID.IsEqual(resolveID(t, activeContractOf(n))) {
		t.Errorf("contract ID %v; want the active contract's", info.ContractID)
	}
}

// requireNoRoster checks that the ops that read the roster refuse client.
func requireNoRoster(t *testing.T, client *userClient.Client) {
	t.Helper()
	ctx, cancel := netContext()
	defer cancel()
	_, err := client.ListSiblings(ctx, astral.ZoneAll)
	requireNotPermitted(t, "user.list_siblings", err)
	_, err = client.SwarmStatus(ctx)
	requireNotPermitted(t, "user.swarm_status", err)
	_, err = client.ListExpelled(ctx)
	requireNotPermitted(t, "user.list_expelled", err)
}

func infoError(client *userClient.Client) error {
	ctx, cancel := netContext()
	defer cancel()
	_, err := client.Info(ctx)
	return err
}

func requireNotPermitted(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), authapi.ErrNotPermitted.Error()) {
		t.Fatalf("%v: %v; want %v", what, err, authapi.ErrNotPermitted)
	}
}
