package messaging

import (
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	usermod "github.com/astralp2p/astrald/mod/user"
)

// swarmUser is the user module of a node that a user has claimed, a member of
// that user's swarm while member is set. It records each SwarmAdd.
// note: the embedded nil interface panics on any other method.
type swarmUser struct {
	usermod.Module
	owner  *astral.Identity
	member bool
	added  []astral.Object
}

func (u *swarmUser) Identity() *astral.Identity { return u.owner }

func (u *swarmUser) IsSwarmMember(*astral.Identity) bool { return u.member }

func (u *swarmUser) SwarmAdd(_ *astral.Context, obj astral.Object) (*astral.ObjectID, error) {
	u.added = append(u.added, obj)
	return astral.ResolveObjectID(obj)
}

// TestMintedIdentityContractReachesSwarmState: on a node that is a member of
// its swarm, create_mailbox adds the hosted_app contract this node issued the
// participant to SwarmState, and adds nothing else.
func TestMintedIdentityContractReachesSwarmState(t *testing.T) {
	mod, _, _ := testIdentityModule(t)
	u := &swarmUser{owner: astral.GenerateIdentity(), member: true}
	mod.User = u

	cred, err := mod.CreateMailbox(mod.ctx, "", 0)
	if err != nil {
		t.Fatalf("create mailbox: %v", err)
	}

	if len(u.added) != 1 {
		t.Fatalf("create_mailbox added %d entries to SwarmState; want the hosted_app contract alone", len(u.added))
	}
	sc, ok := u.added[0].(*auth.SignedContract)
	if !ok || !sc.Issuer.IsEqual(mod.node.Identity()) || !sc.Subject.IsEqual(cred.Identity) ||
		len(sc.HasPermit(apphost.HostedAppAction{}.ObjectType())) == 0 {
		t.Fatalf("create_mailbox added %v; want the hosted_app contract of this node to the participant", u.added[0])
	}
}

// TestMintedIdentityAddsNothingOutsideASwarm: create_mailbox adds nothing to
// SwarmState on a node that is not a member of its swarm, on an unclaimed
// node, and on a node without the user module, and creates the mailbox.
func TestMintedIdentityAddsNothingOutsideASwarm(t *testing.T) {
	for name, u := range map[string]*swarmUser{
		"not a member": {owner: astral.GenerateIdentity()},
		"unclaimed":    {member: true},
		"no user":      nil,
	} {
		t.Run(name, func(t *testing.T) {
			mod, _, _ := testIdentityModule(t)
			if u != nil {
				mod.User = u
			}

			if _, err := mod.CreateMailbox(mod.ctx, "", 0); err != nil {
				t.Fatalf("create mailbox: %v", err)
			}
			if u != nil && len(u.added) != 0 {
				t.Fatalf("create_mailbox added %v to SwarmState; want nothing", u.added)
			}
		})
	}
}
