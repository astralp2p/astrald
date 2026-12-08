package user

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/lib/policyconf"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// tierArgs pairs each tier argument the ops that add a node accept with the
// tier it names. The empty argument is the default.
var tierArgs = []struct {
	arg  string
	tier user.Tier
}{
	{"", user.TierMember},
	{"member", user.TierMember},
	{"trusted", user.TierTrusted},
	{"privileged_member", user.TierPrivilegedMember},
}

// invalidTierArgs name no tier.
var invalidTierArgs = []string{"owner", "Member", "privileged", "swarm_membership"}

// errIssuerSignStopped ends IssueMembership at the issuer signature.
var errIssuerSignStopped = errors.New("issuer signature stopped by the test")

// issuingAuth authorizes every action and keeps each contract IssueMembership
// asks it to sign as the issuer. It answers errIssuerSignStopped there, so the
// op ends before it reaches the subject over the network.
type issuingAuth struct {
	authmod.Module

	mu     sync.Mutex
	signed []*auth.Contract
}

func (a *issuingAuth) Authorize(*astral.Context, auth.ActionObject) bool { return true }

func (a *issuingAuth) SignIssuer(_ *astral.Context, sc *auth.SignedContract) (*crypto.Signature, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.signed = append(a.signed, sc.Contract)
	return nil, errIssuerSignStopped
}

func (a *issuingAuth) contracts() []*auth.Contract {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]*auth.Contract(nil), a.signed...)
}

// issuingModule is a node claimed by userID whose directory resolves every name
// to nodeID and whose join policy admits every requester.
func issuingModule(t *testing.T, authority *issuingAuth, userID, nodeID *astral.Identity) *Module {
	t.Helper()

	mod := claimedModule(t, userID)
	mod.Deps = Deps{Auth: authority, Dir: &resolvingDir{id: nodeID}}
	mod.db = testDB(t)
	mod.log = log.New(nil)
	mod.file.Policies.SwarmJoin = policyconf.Setting{Mode: policyconf.AcceptAll}
	return mod
}

// requireMembership fails unless c is a membership from issuer to subject that
// carries exactly one permit, the non-delegable permit of tier.
func requireMembership(t *testing.T, c *auth.Contract, issuer, subject *astral.Identity, tier user.Tier) {
	t.Helper()

	if !c.Issuer.IsEqual(issuer) || !c.Subject.IsEqual(subject) {
		t.Fatalf("membership %v -> %v; want %v -> %v", c.Issuer, c.Subject, issuer, subject)
	}
	if len(c.Permits) != 1 || c.Permits[0] == nil {
		t.Fatalf("membership carries %d permits; want exactly one", len(c.Permits))
	}
	if c.Permits[0].Delegation != 0 {
		t.Fatalf("tier permit delegation %v; want 0", c.Permits[0].Delegation)
	}
	if got, ok := user.ContractTier(c); !ok || got != tier {
		t.Fatalf("membership tier %q (%v); want %q", got, ok, tier)
	}
}

// requireRefusal fails unless objs is one error that reads want.
func requireRefusal(t *testing.T, objs []astral.Object, want string) {
	t.Helper()

	if len(objs) != 1 {
		t.Fatalf("answered %v; want one error", objs)
	}
	e, ok := objs[0].(astral.Error)
	if !ok || e.Error() != want {
		t.Fatalf("answered %v; want %q", objs[0], want)
	}
}

// issueAt routes queryString as caller to the op that op selects on a fresh
// issuing module and returns the answer and every contract the issuer was
// asked to sign.
func issueAt(t *testing.T, op func(*Module) any, caller, userID, nodeID *astral.Identity, queryString string) ([]astral.Object, []*auth.Contract) {
	t.Helper()

	authority := &issuingAuth{}
	mod := issuingModule(t, authority, userID, nodeID)
	objs, err := routeOp(t, op(mod), query.New(caller, caller, queryString, nil), "", nil)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	return objs, authority.contracts()
}

func TestParseTier(t *testing.T) {
	for _, tc := range tierArgs {
		got, err := parseTier(tc.arg)
		if err != nil || got != tc.tier {
			t.Errorf("parseTier(%q) = %q, %v; want %q", tc.arg, got, err, tc.tier)
		}
	}
	for _, arg := range invalidTierArgs {
		if got, err := parseTier(arg); !errors.Is(err, errInvalidTier) {
			t.Errorf("parseTier(%q) = %q, %v; want errInvalidTier", arg, got, err)
		}
	}
}

// TestAdoptIssuesTheRequestedTier: user.adopt has the user key sign a
// membership at the requested tier, member by default, and refuses an invalid
// tier before anything is signed.
func TestAdoptIssuesTheRequestedTier(t *testing.T) {
	adopt := func(m *Module) any { return m.OpAdopt }
	userID, nodeID := astral.GenerateIdentity(), astral.GenerateIdentity()

	for _, tc := range tierArgs {
		t.Run("tier="+tc.arg, func(t *testing.T) {
			objs, signed := issueAt(t, adopt, userID, userID, nodeID, "user.adopt?identity=node&tier="+tc.arg)
			requireRefusal(t, objs, errIssuerSignStopped.Error())
			if len(signed) != 1 {
				t.Fatalf("asked the issuer to sign %d contracts; want one", len(signed))
			}
			requireMembership(t, signed[0], userID, nodeID, tc.tier)
		})
	}

	for _, arg := range invalidTierArgs {
		t.Run("invalid "+arg, func(t *testing.T) {
			objs, signed := issueAt(t, adopt, userID, userID, nodeID, "user.adopt?identity=node&tier="+arg)
			requireRefusal(t, objs, errInvalidTier.Error())
			if len(signed) != 0 {
				t.Fatalf("asked the issuer to sign %d contracts; want none", len(signed))
			}
		})
	}
}

// TestRequestMembershipIssuesMemberOnly: user.request_membership has the user
// key sign a Member membership for the requester, for an empty or a member tier
// argument. A higher tier and an invalid tier are refused before anything is
// signed.
func TestRequestMembershipIssuesMemberOnly(t *testing.T) {
	request := func(m *Module) any { return m.OpRequestMembership }
	userID, requester := astral.GenerateIdentity(), astral.GenerateIdentity()

	for _, tc := range tierArgs {
		t.Run("tier="+tc.arg, func(t *testing.T) {
			objs, signed := issueAt(t, request, requester, userID, requester, "user.request_membership?tier="+tc.arg)
			if tc.tier != user.TierMember {
				requireRefusal(t, objs, errRequestTierNotMember.Error())
				if len(signed) != 0 {
					t.Fatalf("asked the issuer to sign %d contracts; want none", len(signed))
				}
				return
			}
			requireRefusal(t, objs, errIssuerSignStopped.Error())
			if len(signed) != 1 {
				t.Fatalf("asked the issuer to sign %d contracts; want one", len(signed))
			}
			requireMembership(t, signed[0], userID, requester, user.TierMember)
		})
	}

	for _, arg := range invalidTierArgs {
		t.Run("invalid "+arg, func(t *testing.T) {
			objs, signed := issueAt(t, request, requester, userID, requester, "user.request_membership?tier="+arg)
			requireRefusal(t, objs, errInvalidTier.Error())
			if len(signed) != 0 {
				t.Fatalf("asked the issuer to sign %d contracts; want none", len(signed))
			}
		})
	}
}

// TestRequestMembershipRefusesAHigherTierBeforeThePolicy: under a join policy
// that declines everyone, a request for a higher tier still answers the tier
// refusal, so the tier is checked before the policy is asked.
func TestRequestMembershipRefusesAHigherTierBeforeThePolicy(t *testing.T) {
	userID, requester := astral.GenerateIdentity(), astral.GenerateIdentity()

	for _, tc := range tierArgs {
		authority := &issuingAuth{}
		mod := issuingModule(t, authority, userID, requester)
		mod.file.Policies.SwarmJoin = policyconf.Setting{Mode: policyconf.RejectAll}

		objs, err := routeOp(t, mod.OpRequestMembership, query.New(requester, requester, "user.request_membership?tier="+tc.arg, nil), "", nil)
		if err != nil {
			t.Fatalf("tier=%s: route: %v", tc.arg, err)
		}
		want := user.ErrRequestDeclined.Error()
		if tc.tier != user.TierMember {
			want = errRequestTierNotMember.Error()
		}
		requireRefusal(t, objs, want)
		if len(authority.contracts()) != 0 {
			t.Fatalf("tier=%s: asked the issuer to sign; want nothing signed", tc.arg)
		}
	}
}

// TestNewNodeContractBuildsTheRequestedTier: user.new_node_contract answers a
// membership from the user at the requested tier, member by default, and an
// error for an invalid tier.
func TestNewNodeContractBuildsTheRequestedTier(t *testing.T) {
	userID := astral.GenerateIdentity()

	for _, tc := range tierArgs {
		t.Run("tier="+tc.arg, func(t *testing.T) {
			mod := newNodeContractModule(t, &recordingAuth{verdict: true}, userID, userID)
			objs := askNewNodeContract(t, mod, astral.GenerateIdentity(), "", "user.new_node_contract?user=u&tier="+tc.arg)

			contract, ok := objs[0].(*auth.Contract)
			if !ok {
				t.Fatalf("answered %v; want a contract", objs[0])
			}
			requireMembership(t, contract, userID, mod.node.Identity(), tc.tier)
		})
	}

	for _, arg := range invalidTierArgs {
		t.Run("invalid "+arg, func(t *testing.T) {
			mod := newNodeContractModule(t, &recordingAuth{verdict: true}, userID, userID)
			objs := askNewNodeContract(t, mod, astral.GenerateIdentity(), "", "user.new_node_contract?user=u&tier="+arg)
			requireRefusal(t, objs, errInvalidTier.Error())
		})
	}
}

// TestIssueMembershipRefusesAnInvalidTier: a tier outside user.Tiers is refused
// before the issuer is asked to sign.
func TestIssueMembershipRefusesAnInvalidTier(t *testing.T) {
	authority := &issuingAuth{}
	mod := issuingModule(t, authority, astral.GenerateIdentity(), astral.GenerateIdentity())

	_, err := mod.IssueMembership(astral.NewContext(nil), astral.GenerateIdentity(), "owner")
	if !errors.Is(err, errInvalidTier) {
		t.Fatalf("IssueMembership = %v; want errInvalidTier", err)
	}
	if n := len(authority.contracts()); n != 0 {
		t.Fatalf("asked the issuer to sign %d contracts; want none", n)
	}
}

// TestPushedMembershipFromAnotherIssuerIsRefusedAtEveryTier: a membership that
// the current user did not issue is refused on push, whatever its tier, and
// the same membership from the user is admitted.
func TestPushedMembershipFromAnotherIssuerIsRefusedAtEveryTier(t *testing.T) {
	for _, tier := range user.Tiers {
		t.Run(tier.String(), func(t *testing.T) {
			userID := astral.GenerateIdentity()
			f := newReceiverFixture(t, userID)
			sibling := astral.GenerateIdentity()
			f.auth.seed(contractWith(userID, sibling, tier.Action()))

			for _, issuer := range []*astral.Identity{astral.GenerateIdentity(), sibling, f.nodeID} {
				sc := contractWith(issuer, astral.GenerateIdentity(), tier.Action())
				if err := f.mod.checkNodeContract(sc); err == nil {
					t.Fatalf("checkNodeContract admitted a %v membership issued by %v", tier, issuer)
				}

				drop := &recordingDrop{sender: sibling, object: sc}
				if err := f.mod.ReceiveObject(drop); err != nil {
					t.Fatalf("ReceiveObject: %v", err)
				}
				f.requireNoEffect(t, drop)
			}

			if err := f.mod.checkNodeContract(contractWith(userID, astral.GenerateIdentity(), tier.Action())); err != nil {
				t.Fatalf("checkNodeContract refused the user's %v membership: %v", tier, err)
			}
		})
	}
}

// TestMemberSetHoldsOnlyUserIssuedMemberships: the member set lists the subject
// of every membership the user issued, at any tier, and leaves out a
// membership of any tier from another issuer, a contract with two tier
// permits, and a node contract.
func TestMemberSetHoldsOnlyUserIssuedMemberships(t *testing.T) {
	userID := astral.GenerateIdentity()
	f := newReceiverFixture(t, userID)

	var members []*astral.Identity
	for _, tier := range user.Tiers {
		id := astral.GenerateIdentity()
		members = append(members, id)
		f.auth.seed(contractWith(userID, id, tier.Action()))
	}

	var outsiders []*astral.Identity
	outside := func(issuer *astral.Identity, actions ...string) {
		id := astral.GenerateIdentity()
		outsiders = append(outsiders, id)
		f.auth.seed(contractWith(issuer, id, actions...))
	}
	for _, tier := range user.Tiers {
		outside(astral.GenerateIdentity(), tier.Action())
		outside(members[0], tier.Action())
	}
	outside(userID, user.TierMember.Action(), user.TierPrivilegedMember.Action())
	// note: the action of the node contract that a membership replaced.
	outside(userID, "mod.user.swarm_membership_action")

	swarm := f.mod.LocalSwarm()
	for _, id := range members {
		if !slices.ContainsFunc(swarm, id.IsEqual) || !f.mod.IsSwarmMember(id) {
			t.Errorf("member %v is not in the member set", id)
		}
	}
	for _, id := range outsiders {
		if slices.ContainsFunc(swarm, id.IsEqual) || f.mod.IsSwarmMember(id) {
			t.Errorf("%v is in the member set without a membership from the user", id)
		}
	}
	if len(swarm) != len(members) {
		t.Errorf("member set lists %d nodes; want %d", len(swarm), len(members))
	}
}
