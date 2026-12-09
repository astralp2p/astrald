package user

import (
	"sync/atomic"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
)

// grantingIndexAuth is an auth index that grants every action and counts the
// authorizations it is asked for.
type grantingIndexAuth struct {
	*indexAuth
	asked atomic.Uint64
}

func (a *grantingIndexAuth) Authorize(*astral.Context, auth.ActionObject) bool {
	a.asked.Add(1)
	return true
}

// expelFixture is a node claimed by the user whose directory names one node
// "peer" and whose authority grants every action. The push of the peer's ban
// and the link enforcement after the peer answers it are logged on steps.
type expelFixture struct {
	*receiverFixture
	authority *grantingIndexAuth
	peerID    *astral.Identity
	steps     chan string
}

func newExpelFixture(t *testing.T) *expelFixture {
	t.Helper()

	peerID := astral.GenerateIdentity()
	rf, steps := orderedFixture(t, peerID)
	f := &expelFixture{
		receiverFixture: rf,
		authority:       &grantingIndexAuth{indexAuth: rf.auth},
		peerID:          peerID,
		steps:           steps,
	}
	f.mod.Deps.Auth = f.authority
	f.mod.Deps.Crypto = signingCrypto{}
	f.mod.Deps.Dir = &namedDir{names: map[string]*astral.Identity{"peer": peerID}}

	return f
}

// expel routes user.expel of the peer from the user with origin and answers
// what the op sent.
func (f *expelFixture) expel(t *testing.T, origin string) []astral.Object {
	t.Helper()

	q := query.New(f.userID, f.nodeID, user.OpExpel+"?identity=peer", nil)
	objs, err := routeOp(t, f.mod.OpExpel, q, origin, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs
}

// bans answers every ban the user issued that this node stored.
func (f *expelFixture) bans(t *testing.T) []*user.SignedExpulsion {
	t.Helper()

	list, err := f.mod.db.Expulsions(f.userID)
	if err != nil {
		t.Fatalf("expulsions: %v", err)
	}
	return list
}

// adoptWithOrigin routes user.adopt from userID with origin to a node claimed
// by userID that resolves every name to nodeID. It answers what the op sent and
// every contract the issuer was asked to sign.
func adoptWithOrigin(t *testing.T, userID, nodeID *astral.Identity, origin string) ([]astral.Object, []*auth.Contract) {
	t.Helper()

	authority := &issuingAuth{}
	mod := issuingModule(t, authority, userID, nodeID)
	q := query.New(userID, userID, user.OpAdopt+"?identity=node", nil)
	objs, err := routeOp(t, mod.OpAdopt, q, origin, nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs, authority.contracts()
}

// TestExpelRefusesNetworkOrigin: user.expel that a member relays as the user
// arrives with the network origin and is refused before authorization; no ban
// is stored and nothing is pushed.
func TestExpelRefusesNetworkOrigin(t *testing.T) {
	f := newExpelFixture(t)

	objs := f.expel(t, astral.OriginNetwork)

	requireRefusal(t, objs, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error())
	if n := f.authority.asked.Load(); n != 0 {
		t.Fatalf("asked %d authorizations; want none", n)
	}
	if bans := f.bans(t); len(bans) != 0 {
		t.Fatalf("stored %d bans; want none", len(bans))
	}
	if head := f.mod.swarmState.Head(); head != 0 {
		t.Fatalf("the swarm state holds %d entries; want none", head)
	}
	requireSteps(t, f.steps)
}

// TestAdoptRefusesNetworkOrigin: user.adopt that a member relays as the user
// arrives with the network origin and is refused before the issuer is asked to
// sign a membership.
func TestAdoptRefusesNetworkOrigin(t *testing.T) {
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()

	objs, signed := adoptWithOrigin(t, userID, nodeID, astral.OriginNetwork)

	requireRefusal(t, objs, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error())
	if len(signed) != 0 {
		t.Fatalf("asked the issuer to sign %d contracts; want none", len(signed))
	}
}

// TestExpelAndAdoptLocalOriginStillWork: every origin but network passes.
// user.expel answers the ban, stores it and pushes it to the peer; user.adopt
// reaches the issuer signature, where the test stops it.
func TestExpelAndAdoptLocalOriginStillWork(t *testing.T) {
	for _, origin := range []string{"", astral.OriginLocal, astral.OriginMCP} {
		t.Run("user.expel origin="+origin, func(t *testing.T) {
			f := newExpelFixture(t)

			objs := f.expel(t, origin)

			if len(objs) != 1 {
				t.Fatalf("the op answered %v; want one ban", objs)
			}
			if ban, ok := objs[0].(*user.SignedExpulsion); !ok || !ban.Subject.IsEqual(f.peerID) {
				t.Fatalf("the op answered %v; want the ban of %v", objs[0], f.peerID)
			}
			if bans := f.bans(t); len(bans) != 1 || !bans[0].Subject.IsEqual(f.peerID) {
				t.Fatalf("stored %v; want the ban of %v", bans, f.peerID)
			}
			requireSteps(t, f.steps, "close", "push", "enforce")
		})

		t.Run("user.adopt origin="+origin, func(t *testing.T) {
			userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()

			objs, signed := adoptWithOrigin(t, userID, nodeID, origin)

			requireRefusal(t, objs, errIssuerSignStopped.Error())
			if len(signed) != 1 {
				t.Fatalf("asked the issuer to sign %d contracts; want one", len(signed))
			}
			requireMembership(t, signed[0], userID, nodeID, user.TierMember)
		})
	}
}
