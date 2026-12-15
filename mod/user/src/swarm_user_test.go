package user

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nearby"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// marked returns c with the marker signatures indexAuth accepts.
func marked(c *auth.Contract) *auth.SignedContract {
	return &auth.SignedContract{Contract: c, IssuerSig: validSig(), SubjectSig: validSig()}
}

// holderJoin returns, marker-signed, the chain by which the
// ManageSwarmAction holder brings node into the swarm of u, root first: u
// gives holder a Membership and a ManageSwarmAction contract for two hours.
// It also returns the Membership holder gives node for an hour.
func holderJoin(t *testing.T, u, holder, node *astral.Identity) (chain []*auth.SignedContract, m *auth.SignedContract) {
	t.Helper()
	holderM := membershipContract(t, u, holder, 2*time.Hour)
	holderMS := powerContract(t, u, holder, manageSwarmAction, 2*time.Hour)
	// why: a management contract rests on a Membership of its subject that
	// lasts as long.
	holderMS.ExpiresAt = holderM.ExpiresAt
	chain = []*auth.SignedContract{marked(holderM), marked(holderMS)}
	return chain, marked(membershipContract(t, holder, node, time.Hour))
}

// newClaimFixture is an unclaimed node over newStoreFixture whose objects
// module keeps what the claim stores.
func newClaimFixture(t *testing.T) (*storeFixture, *memObjects) {
	t.Helper()
	f := newStoreFixture(t, false)
	objects := &memObjects{}
	f.mod.Objects = objects
	return f, objects
}

// setIDs returns the IDs of the entries of the module's SwarmState, in
// insertion order.
func setIDs(t *testing.T, mod *Module) (ids []string) {
	t.Helper()
	mod.swarmState.Each(func(id *astral.ObjectID, _ astral.Object) bool {
		ids = append(ids, id.String())
		return true
	})
	return ids
}

// contractIDsOf returns the IDs of contracts, in order.
func contractIDsOf(t *testing.T, contracts ...*auth.SignedContract) (ids []string) {
	t.Helper()
	for _, sc := range contracts {
		ids = append(ids, mustID(t, sc).String())
	}
	return ids
}

// TestIdentityIsTheSwarmUserNotTheIssuer: Identity answers the swarm user
// the claim wrote, not the issuer of the active contract, a holder; a node
// claimed before the swarm user was recorded answers the issuer; a node
// without an active contract answers nil, a recorded user included.
func TestIdentityIsTheSwarmUserNotTheIssuer(t *testing.T) {
	u, holder := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := claimedModule(t, holder)
	if err := mod.config.User.Set(nil, u); err != nil {
		t.Fatal(err)
	}
	if got := mod.Identity(); !got.IsEqual(u) {
		t.Fatalf("Identity = %v; want the swarm user %v, not the issuer %v", got, u, holder)
	}

	if err := mod.config.User.Clear(nil); err != nil {
		t.Fatal(err)
	}
	if got := mod.Identity(); !got.IsEqual(holder) {
		t.Fatalf("Identity without a recorded user = %v; want the issuer %v", got, holder)
	}

	unclaimed := claimedModule(t, nil)
	if err := unclaimed.config.User.Set(nil, u); err != nil {
		t.Fatal(err)
	}
	if got := unclaimed.Identity(); got != nil {
		t.Fatalf("Identity of an unclaimed node = %v; want nil", got)
	}
}

// TestClaimAddsChainBeforeTheMembership: a claim with a holder-issued
// Membership adds the chain, root first, then the Membership, writes the
// root issuer as the swarm user, and sets the Membership as the active
// contract; the node then counts itself a member.
func TestClaimAddsChainBeforeTheMembership(t *testing.T) {
	f, _ := newClaimFixture(t)
	u, holder := astral.GenerateIdentity(), astral.GenerateIdentity()
	chain, m := holderJoin(t, u, holder, f.nodeID)

	if err := f.mod.claim(f.mod.ctx, chain, m); err != nil {
		t.Fatalf("claim: %v", err)
	}

	if want := contractIDsOf(t, append(slices.Clone(chain), m)...); !slices.Equal(setIDs(t, f.mod), want) {
		t.Fatalf("SwarmState holds %v; want the chain then the Membership %v", setIDs(t, f.mod), want)
	}
	if ac := f.mod.ActiveContract(); ac == nil || !mustID(t, ac).IsEqual(mustID(t, m)) {
		t.Fatalf("active contract %v; want the holder-issued Membership", ac)
	}
	if got := f.mod.config.User.Get(); !got.IsEqual(u) {
		t.Fatalf("Config.User = %v; want %v", got, u)
	}
	if got := f.mod.Identity(); !got.IsEqual(u) {
		t.Fatalf("Identity = %v; want %v", got, u)
	}
	if !f.mod.IsSwarmMember(f.nodeID) || !f.mod.IsSwarmMember(holder) {
		t.Fatal("the joined node does not count itself and the holder as members")
	}
}

// TestJoinedNodeAdmitsUserEntries: a node a holder brought in admits the
// entries of the swarm's user: another node's Membership the user issued, and
// the user's ban, which it enforces; the holder's own ban is no ban.
func TestJoinedNodeAdmitsUserEntries(t *testing.T) {
	f, _ := newClaimFixture(t)
	u, holder, other, stranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	chain, m := holderJoin(t, u, holder, f.nodeID)
	if err := f.mod.claim(f.mod.ctx, chain, m); err != nil {
		t.Fatalf("claim: %v", err)
	}

	if _, err := f.mod.swarmState.Add(f.mod.ctx, marked(membershipContract(t, u, other, time.Hour))); err != nil {
		t.Fatalf("add the user's Membership of another node: %v", err)
	}
	if !f.mod.IsSwarmMember(other) {
		t.Fatal("the node the user admitted is no member")
	}

	if _, err := f.mod.swarmState.Add(f.mod.ctx, sampleSignedValid(holder, stranger)); !errors.Is(err, swarmstate.ErrRejected) {
		t.Fatalf("add the holder's ban: %v; want it rejected", err)
	}
	if _, err := f.mod.swarmState.Add(f.mod.ctx, sampleSignedValid(u, other)); err != nil {
		t.Fatalf("add the user's ban: %v", err)
	}
	if !f.mod.isBanned(other) || f.mod.IsSwarmMember(other) {
		t.Fatal("the user's ban does not ban the node")
	}
}

// TestClaimRefusesBrokenChain: a claim whose Membership does not rest on the
// root issuer of its chain through the chain alone, or whose chain carries a
// forged signature, is refused, and the node stays unclaimed with nothing
// stored, added or recorded.
func TestClaimRefusesBrokenChain(t *testing.T) {
	cases := []struct {
		name  string
		claim func(t *testing.T, u, holder, node *astral.Identity) ([]*auth.SignedContract, *auth.SignedContract)
	}{
		{"a gap", func(t *testing.T, u, holder, node *astral.Identity) ([]*auth.SignedContract, *auth.SignedContract) {
			chain, m := holderJoin(t, u, holder, node)
			return chain[:1], m
		}},
		{"two roots", func(t *testing.T, u, holder, node *astral.Identity) ([]*auth.SignedContract, *auth.SignedContract) {
			chain, m := holderJoin(t, u, holder, node)
			chain[1] = marked(powerContract(t, astral.GenerateIdentity(), holder, manageSwarmAction, 2*time.Hour))
			return chain, m
		}},
		{"a Membership outliving its issuer's", func(t *testing.T, u, holder, node *astral.Identity) ([]*auth.SignedContract, *auth.SignedContract) {
			chain, _ := holderJoin(t, u, holder, node)
			return chain, marked(membershipContract(t, holder, node, 3*time.Hour))
		}},
		{"a forged link", func(t *testing.T, u, holder, node *astral.Identity) ([]*auth.SignedContract, *auth.SignedContract) {
			chain, m := holderJoin(t, u, holder, node)
			chain[0].IssuerSig = forgedSig()
			return chain, m
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, objects := newClaimFixture(t)
			chain, m := c.claim(t, astral.GenerateIdentity(), astral.GenerateIdentity(), f.nodeID)

			if err := f.mod.claim(f.mod.ctx, chain, m); !errors.Is(err, errClaimChain) {
				t.Fatalf("claim: %v; want %v", err, errClaimChain)
			}
			switch {
			case f.mod.ActiveContract() != nil:
				t.Fatal("the node is claimed")
			case !f.mod.config.User.Get().IsZero():
				t.Fatalf("Config.User = %v; want none", f.mod.config.User.Get())
			case len(setIDs(t, f.mod)) != 0:
				t.Fatalf("SwarmState holds %d entries; want none", len(setIDs(t, f.mod)))
			case len(objects.objects()) != 0:
				t.Fatalf("the node stored %d objects; want none", len(objects.objects()))
			}
		})
	}
}

// TestLeaveSwarmClearsTheSwarmUser: once leaveSwarm clears the active
// contract and its change reaches the module, the swarm user is cleared too.
func TestLeaveSwarmClearsTheSwarmUser(t *testing.T) {
	f, _ := newClaimFixture(t)
	u, holder := astral.GenerateIdentity(), astral.GenerateIdentity()
	chain, m := holderJoin(t, u, holder, f.nodeID)
	if err := f.mod.claim(f.mod.ctx, chain, m); err != nil {
		t.Fatalf("claim: %v", err)
	}

	f.mod.leaveSwarm()
	f.mod.onActiveContractChanged(f.mod.ActiveContract())

	if got := f.mod.config.User.Get(); got != nil {
		t.Fatalf("Config.User = %v after the leave; want none", got)
	}
	if got := f.mod.Identity(); got != nil {
		t.Fatalf("Identity = %v after the leave; want nil", got)
	}
}

// TestReclaimRewritesTheSwarmUser: a claim after a leave writes its own
// swarm user, and the late change of the leave does not clear it.
func TestReclaimRewritesTheSwarmUser(t *testing.T) {
	f, _ := newClaimFixture(t)
	u, holder, next := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	chain, m := holderJoin(t, u, holder, f.nodeID)
	if err := f.mod.claim(f.mod.ctx, chain, m); err != nil {
		t.Fatalf("claim: %v", err)
	}
	f.mod.leaveSwarm()

	if err := f.mod.claim(f.mod.ctx, nil, marked(membershipContract(t, next, f.nodeID, time.Hour))); err != nil {
		t.Fatalf("claim again: %v", err)
	}
	f.mod.onActiveContractChanged(nil) // the change of the leave, late

	if got := f.mod.config.User.Get(); !got.IsEqual(next) {
		t.Fatalf("Config.User = %v; want the new user %v", got, next)
	}
	if got := f.mod.Identity(); !got.IsEqual(next) {
		t.Fatalf("Identity = %v; want the new user %v", got, next)
	}
}

// userNamingDir is a resolvingDir that names the user "owner" and no other
// identity.
type userNamingDir struct {
	*resolvingDir
	user *astral.Identity
}

func (d userNamingDir) DisplayName(id *astral.Identity) string {
	if id.IsEqual(d.user) {
		return "owner"
	}
	return ""
}

// TestInfoUserIsTheSwarmUser: user.info on a node a holder brought in names
// the swarm user, and the user's alias, not the holder that issued the
// active contract.
func TestInfoUserIsTheSwarmUser(t *testing.T) {
	u, holder := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := swarmModule(t, &recordingAuth{verdict: true}, holder)
	mod.Dir = userNamingDir{resolvingDir: mod.Dir.(*resolvingDir), user: u}
	if err := mod.config.User.Set(nil, u); err != nil {
		t.Fatal(err)
	}

	objs, err := routeOp(t, mod.OpInfo, query.New(u, astral.GenerateIdentity(), "user.info", nil), "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	info, ok := objs[0].(*user.Info)
	if !ok {
		t.Fatalf("answered %v; want mod.user.info", objs)
	}
	if !info.User.IsEqual(u) || info.UserAlias != "owner" {
		t.Fatalf("info names the user %v (%q); want %v (owner)", info.User, info.UserAlias, u)
	}
}

// TestNearbyProfileNamesTheSwarmUser: the public profile of a node a holder
// brought in names the swarm user, not the holder.
func TestNearbyProfileNamesTheSwarmUser(t *testing.T) {
	u, holder := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := composerModule(t, holder, nearby.ModeVisible)
	if err := mod.config.User.Set(nil, u); err != nil {
		t.Fatal(err)
	}

	got := compose(mod)
	if len(got) != 1 {
		t.Fatalf("attached %v objects; want the profile alone", len(got))
	}
	requireProfile(t, got[0], &nearby.PublicProfile{NodeID: mod.node.Identity(), UserID: u, NodeAlias: "kitchen"})
}
