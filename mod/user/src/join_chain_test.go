package user

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// carrierChain returns, marker-signed and root first, the chain by which
// holders, below u in order, bring carrier in, then carrier's Membership: u
// gives the first holder a Membership and a ManageSwarmAction contract, each
// holder gives the next both, and the last gives carrier a Membership. Each
// link lasts a minute less than the one above it, from two hours.
func carrierChain(t *testing.T, u, carrier *astral.Identity, holders ...*astral.Identity) []*auth.SignedContract {
	t.Helper()
	var chain []*auth.SignedContract
	issuer, validity := u, 2*time.Hour
	for _, h := range holders {
		m := membershipContract(t, issuer, h, validity)
		ms := powerContract(t, issuer, h, manageSwarmAction, validity)
		ms.ExpiresAt = m.ExpiresAt
		chain = append(chain, marked(m), marked(ms))
		issuer, validity = h, validity-time.Minute
	}
	return append(chain, marked(membershipContract(t, issuer, carrier, validity)))
}

// issuingCarrier returns, marker-signed, the Membership and the
// ManageSwarmAction contract u gives carrier, both expiring after validity.
func issuingCarrier(t *testing.T, u, carrier *astral.Identity, validity time.Duration) []*auth.SignedContract {
	t.Helper()
	m := membershipContract(t, u, carrier, validity)
	ms := powerContract(t, u, carrier, manageSwarmAction, validity)
	ms.ExpiresAt = m.ExpiresAt
	return []*auth.SignedContract{marked(m), marked(ms)}
}

// startWith passes the session chain, then a join request the carrier
// carries for the node, as user.carry_join sends them first, and returns the
// ID of the request.
func (f *sessionFixture) startWith(t *testing.T, chain []*auth.SignedContract) *astral.ObjectID {
	t.Helper()
	for i, sc := range chain {
		if _, err := f.receive(t, sc); err != nil {
			t.Fatalf("receive link %d: %v", i, err)
		}
	}
	r := joinRequestAt(f.carrier, f.nodeID, time.Now())
	if _, err := f.receive(t, r); err != nil {
		t.Fatalf("receive the request: %v", err)
	}
	return mustID(t, r)
}

// requireSigned fails unless reply is the node's signature and err is nil.
func requireSigned(t *testing.T, reply astral.Object, err error) {
	t.Helper()
	if sig, ok := reply.(*crypto.Signature); err != nil || !ok || !isValidSig(sig) {
		t.Fatalf("receive the proposal = %v, %v; want the node's signature", reply, err)
	}
}

// TestJoinReadsUserFromCarrierChain: a carrier two node-issued links below
// the user sends its chain root first; the joiner reads the user from the
// root's issuer, signs the user's proposal and takes the user's Membership,
// whose claim needs no chain.
func TestJoinReadsUserFromCarrierChain(t *testing.T) {
	f := newSessionFixture()
	a, b := astral.GenerateIdentity(), astral.GenerateIdentity()
	rid := f.startWith(t, carrierChain(t, f.userID, f.carrier, a, b))

	if !f.s.user.IsEqual(f.userID) {
		t.Fatalf("session user = %v; want the root issuer %v", f.s.user, f.userID)
	}
	reply, err := f.receive(t, f.proposal(membership(t, f.userID, f.nodeID, rid)))
	requireSigned(t, reply, err)

	m := membership(t, f.userID, f.nodeID, rid)
	if _, err := f.receive(t, m); err != nil || f.s.membership != m {
		t.Fatalf("receive = %v, took %v; want the membership taken", err, f.s.membership)
	}
	if chain := f.s.claimChain(); chain != nil {
		t.Fatalf("claim chain = %v; want none for a user-issued Membership", chain)
	}
}

// TestJoinRefusesBrokenChain: a chain with a gap, a second root, a link that
// outlives the one above it or a fourth node-issued link ends the join at the
// request; a forged link ends it at once. The joiner signs nothing.
func TestJoinRefusesBrokenChain(t *testing.T) {
	a, b, c, d := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	cases := []struct {
		name  string
		chain func(t *testing.T, f *sessionFixture) []*auth.SignedContract
	}{
		{"a gap", func(t *testing.T, f *sessionFixture) []*auth.SignedContract {
			chain := carrierChain(t, f.userID, f.carrier, a, b)
			return slices.Delete(chain, 1, 2)
		}},
		{"two roots", func(t *testing.T, f *sessionFixture) []*auth.SignedContract {
			chain := carrierChain(t, f.userID, f.carrier, a, b)
			ms := powerContract(t, astral.GenerateIdentity(), a, manageSwarmAction, 2*time.Hour)
			ms.ExpiresAt = chain[0].ExpiresAt
			chain[1] = marked(ms)
			return chain
		}},
		{"a link outliving its parent", func(t *testing.T, f *sessionFixture) []*auth.SignedContract {
			chain := carrierChain(t, f.userID, f.carrier, a, b)
			chain[len(chain)-1] = marked(membershipContract(t, b, f.carrier, 3*time.Hour))
			return chain
		}},
		{"four node links", func(t *testing.T, f *sessionFixture) []*auth.SignedContract {
			return carrierChain(t, f.userID, f.carrier, a, b, c, d)
		}},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			f := newSessionFixture()
			for i, sc := range row.chain(t, f) {
				if _, err := f.receive(t, sc); err != nil {
					t.Fatalf("receive link %d: %v", i, err)
				}
			}
			if _, err := f.receive(t, joinRequestAt(f.carrier, f.nodeID, time.Now())); !errors.Is(err, usermod.ErrCarrierNotMember) {
				t.Fatalf("receive the request = %v; want %v", err, usermod.ErrCarrierNotMember)
			}
			if len(f.crypto.calls) != 0 {
				t.Fatalf("signed %d times; want none", len(f.crypto.calls))
			}
		})
	}

	t.Run("a forged link", func(t *testing.T) {
		f := newSessionFixture()
		chain := carrierChain(t, f.userID, f.carrier, a, b)
		chain[2].IssuerSig = forgedSig()
		for i, sc := range chain[:2] {
			if _, err := f.receive(t, sc); err != nil {
				t.Fatalf("receive link %d: %v", i, err)
			}
		}
		if _, err := f.receive(t, chain[2]); !errors.Is(err, usermod.ErrCarrierNotMember) {
			t.Fatalf("receive the forged link = %v; want %v", err, usermod.ErrCarrierNotMember)
		}
	})
}

// TestJoinAcceptsCarrierIssuedMembershipOnlyWhenCarrierIssues: the joiner
// signs and takes a Membership the carrier issues only while the carrier's
// chain holds its ManageSwarmAction contract and both of its contracts last
// as long; the claim of that Membership adds the carrier's chain.
func TestJoinAcceptsCarrierIssuedMembershipOnlyWhenCarrierIssues(t *testing.T) {
	t.Run("the carrier holds ManageSwarm", func(t *testing.T) {
		f := newSessionFixture()
		chain := issuingCarrier(t, f.userID, f.carrier, 2*time.Hour)
		rid := f.startWith(t, chain)

		reply, err := f.receive(t, f.proposal(membership(t, f.carrier, f.nodeID, rid)))
		requireSigned(t, reply, err)
		m := membership(t, f.carrier, f.nodeID, rid)
		if _, err := f.receive(t, m); err != nil || f.s.membership != m {
			t.Fatalf("receive = %v, took %v; want the membership taken", err, f.s.membership)
		}
		if got := f.s.claimChain(); !slices.Equal(contractIDsOf(t, got...), contractIDsOf(t, chain...)) {
			t.Fatalf("claim chain = %v; want the carrier's chain", got)
		}
	})

	for name, chain := range map[string]func(t *testing.T, f *sessionFixture) []*auth.SignedContract{
		"without ManageSwarm": func(t *testing.T, f *sessionFixture) []*auth.SignedContract {
			return issuingCarrier(t, f.userID, f.carrier, 2*time.Hour)[:1]
		},
		"outliving the carrier's contracts": func(t *testing.T, f *sessionFixture) []*auth.SignedContract {
			return issuingCarrier(t, f.userID, f.carrier, 30*time.Minute)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSessionFixture()
			rid := f.startWith(t, chain(t, f))

			reply, err := f.receive(t, f.proposal(membership(t, f.carrier, f.nodeID, rid)))
			if !errors.Is(err, usermod.ErrMembershipMismatch) || reply != nil || len(f.crypto.calls) != 0 {
				t.Fatalf("receive = %v, %v after %d signatures; want %v and none", reply, err, len(f.crypto.calls), usermod.ErrMembershipMismatch)
			}
			_, err = f.receive(t, membership(t, f.carrier, f.nodeID, rid))
			if !errors.Is(err, usermod.ErrMembershipMismatch) || f.s.membership != nil {
				t.Fatalf("receive the membership = %v, took %v; want %v", err, f.s.membership, usermod.ErrMembershipMismatch)
			}
		})
	}
}

// TestJoinRefusesThirdNodeIssuer: a Membership a holder above the carrier
// issues is refused, though the holder holds ManageSwarm in the chain.
func TestJoinRefusesThirdNodeIssuer(t *testing.T) {
	f := newSessionFixture()
	a := astral.GenerateIdentity()
	rid := f.startWith(t, carrierChain(t, f.userID, f.carrier, a))

	reply, err := f.receive(t, f.proposal(membership(t, a, f.nodeID, rid)))
	if !errors.Is(err, usermod.ErrMembershipMismatch) || reply != nil || len(f.crypto.calls) != 0 {
		t.Fatalf("receive = %v, %v after %d signatures; want %v and none", reply, err, len(f.crypto.calls), usermod.ErrMembershipMismatch)
	}
}

// TestJoinRefusesExpelledBySwarmUser: a node the swarm's user expelled ends
// the join at the root of a node-issued carrier's chain; a ban by a holder in
// the chain refuses nothing.
func TestJoinRefusesExpelledBySwarmUser(t *testing.T) {
	a := astral.GenerateIdentity()

	f := newSessionFixture()
	f.s.mod.bans.Store(&banSet{f.nodeID.String(): {sampleSignedValid(f.userID, f.nodeID)}})
	chain := carrierChain(t, f.userID, f.carrier, a)
	if _, err := f.receive(t, chain[0]); !errors.Is(err, user.ErrExpelled) || f.s.user != nil {
		t.Fatalf("receive the root = %v, user %v; want %v and no user", err, f.s.user, user.ErrExpelled)
	}

	f = newSessionFixture()
	f.s.mod.bans.Store(&banSet{f.nodeID.String(): {sampleSignedValid(a, f.nodeID)}})
	f.startWith(t, carrierChain(t, f.userID, f.carrier, a))
}

// TestJoinClaimsCarrierIssuedMembershipWithItsChain: the joiner claims a
// Membership the carrier issued with the carrier's chain, so its SwarmState
// holds the chain before the Membership, and the swarm's user is the root
// issuer, not the carrier.
func TestJoinClaimsCarrierIssuedMembershipWithItsChain(t *testing.T) {
	f := newSessionFixture()
	mod := f.s.mod
	mod.ctx = astral.NewContext(nil)
	mod.Objects = &memObjects{}
	mod.swarmState = mod.newSwarmState(newMemFiles())
	chain := issuingCarrier(t, f.userID, f.carrier, 2*time.Hour)
	rid := f.startWith(t, chain)
	m := membership(t, f.carrier, f.nodeID, rid)
	if _, err := f.receive(t, m); err != nil {
		t.Fatalf("receive the membership: %v", err)
	}

	if err := mod.claim(mod.ctx, f.s.claimChain(), f.s.membership); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if want := contractIDsOf(t, append(slices.Clone(chain), m)...); !slices.Equal(setIDs(t, mod), want) {
		t.Fatalf("SwarmState holds %v; want the chain then the Membership %v", setIDs(t, mod), want)
	}
	if got := mod.Identity(); !got.IsEqual(f.userID) {
		t.Fatalf("Identity = %v; want the user %v, not the carrier", got, f.userID)
	}
}

// newHolderCarryFixture is a carry fixture whose carrier a ManageSwarmAction
// holder brought into the swarm of the fixture's user: its active contract is
// the holder's Membership, and SwarmState holds the chain, root first. It
// returns the chain.
func newHolderCarryFixture(t *testing.T) (*carryFixture, []*auth.SignedContract) {
	t.Helper()
	u := astral.GenerateIdentity()
	f := &carryFixture{storeFixture: newStoreFixture(t, false), joiner: astral.GenerateIdentity()}
	f.userID = u
	f.mod.Objects = &memObjects{}
	chain, m := holderJoin(t, u, astral.GenerateIdentity(), f.nodeID)
	if err := f.mod.claim(f.mod.ctx, chain, m); err != nil {
		t.Fatalf("claim: %v", err)
	}
	f.mod.Crypto = signingCrypto{}
	f.mod.Objects = &targetPusher{pushes: make(chan pushed, testPushBuffer)}
	f.mod.ready = make(chan struct{})
	close(f.mod.ready)
	f.nodes.linked = []*astral.Identity{f.joiner}
	return f, chain
}

// TestCarrierSendsItsChainRootFirst: a carrier a holder brought in sends its
// chain, root first, then its membership, then the join it files for the
// caller.
func TestCarrierSendsItsChainRootFirst(t *testing.T) {
	f, chain := newHolderCarryFixture(t)

	objs := f.carry(t, f.joiner)
	if len(objs) != len(chain)+4 {
		t.Fatalf("answered %v; want the chain, the membership, a request, a proposal and an end", objs)
	}
	for i, want := range chain {
		if sc, ok := objs[i].(*auth.SignedContract); !ok || !mustID(t, sc).IsEqual(mustID(t, want)) {
			t.Fatalf("object %d is %v; want link %d of the chain", i, objs[i], i)
		}
	}
	f.requireCarrierMembership(t, objs[len(chain)])
	f.requireJoin(t, objs[len(chain)+1:len(chain)+3], f.joiner)

	joiner := &Module{Deps: Deps{Auth: &indexAuth{}, Crypto: &recordingCrypto{}}, node: &identityNode{id: f.joiner}, log: log.New(f.joiner)}
	joiner.bans.Store(&banSet{})
	s := &joinSession{mod: joiner, carrier: f.nodeID}
	for i, obj := range objs[:len(chain)+2] {
		if _, err := s.receive(astral.NewContext(nil), obj); err != nil {
			t.Fatalf("the joiner refused object %d: %v", i, err)
		}
	}
	if !s.user.IsEqual(f.userID) {
		t.Fatalf("the joiner read the user %v; want %v", s.user, f.userID)
	}
}

// TestUserIssuedCarrierSendsOneObject: a carrier whose membership the user
// issued sends that membership alone before the join it files.
func TestUserIssuedCarrierSendsOneObject(t *testing.T) {
	f := newCarryFixture(t)

	objs := f.carry(t, f.joiner)
	f.requireCarrierMembership(t, objs[0])
	if _, ok := objs[1].(*user.SignedJoinRequest); !ok {
		t.Fatalf("answered %v after the membership; want the join request", objs[1])
	}
}
