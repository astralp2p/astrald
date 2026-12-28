package services_test

import (
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	userapi "github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core/nodetest"
)

// TestAppOnAMemberNodeFindsOpenProvidersOfTheSwarm: b joins the swarm of a, a
// manager, for no power or as a trusted member. An app hosted on b finds the
// open provider of a with reach=swarm and not the private one, and the user on
// b finds the same, since a sends b open offerings alone.
func TestAppOnAMemberNodeFindsOpenProvidersOfTheSwarm(t *testing.T) {
	for _, powers := range []string{"", "manage_user_data"} {
		t.Run("powers "+powers, func(t *testing.T) {
			a, b, userID := joinedPair(t, powers)
			advertiseOn(t, a, false)
			open := advertiseOn(t, a, true)

			app := provisionApp(t, b)
			nodetest.WaitFor(t, "a holds the app's hosting contract", func() bool {
				return holdsHostedApp(a, b.Identity(), app)
			})
			for _, caller := range []*astral.Identity{app, userID} {
				if got := discoverOn(t, b, caller); !sameIDs(got, open) {
					t.Fatalf("the swarm discovery of %v on b lists %v; want a's open %v alone", caller, got, open)
				}
			}
		})
	}
}

// joinedPair runs a node a claimed with user.bootstrap, and a node b that joins
// its swarm for powers, and waits until each counts the other as a member and a
// reads the powers of b.
func joinedPair(t *testing.T, powers string) (a, b *nodetest.Node, userID *astral.Identity) {
	t.Helper()

	config := nodetest.Config{"user": "", "apphost": ""}
	a, b = nodetest.Run(t, config), nodetest.Run(t, config)
	userID = a.Bootstrap("").Identity
	b.AddEndpoint(a)

	ctx, cancel := netContext()
	defer cancel()
	joined := make(chan error, 1)
	go func() {
		_, err := b.User(b.Identity()).Join(ctx, a.Identity().String(), powers)
		joined <- err
	}()
	a.AnswerAsUser(userID, b.Identity(), true)
	if err := <-joined; err != nil {
		t.Fatalf("user.join on %v: %v", b.Identity(), err)
	}
	nodetest.WaitFor(t, "a and b count each other as swarm members", func() bool {
		return a.InSwarm(b.Identity()) && b.InSwarm(a.Identity())
	})
	if powers != "" {
		role := &userapi.SwarmTrustedMemberRole{RoleCheck: authapi.RoleCheck{Check: authapi.NewCheck(b.Identity())}}
		nodetest.WaitFor(t, "a reads b as a trusted member", func() bool {
			return authOf(a).Authorize(astral.NewContext(nil), role)
		})
	}
	return a, b, userID
}
