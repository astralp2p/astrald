package user

import (
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

// TestIsSwarmMember: a member with an active node contract is a member; an
// expelled node, a stranger and the zero identity are not.
func TestIsSwarmMember(t *testing.T) {
	e := newMemberEnv(t)
	self, sibling, banned, stranger := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	e.stage(t,
		memberContract(t, e.issuer, self),
		memberContract(t, e.issuer, sibling),
		memberContract(t, e.issuer, banned),
	)
	seedBans(t, e.mod, sampleSigned(e.issuer, banned))

	for _, c := range []struct {
		name string
		id   *astral.Identity
		want bool
	}{
		{"this node", self, true},
		{"a sibling", sibling, true},
		{"an expelled node", banned, false},
		{"a stranger", stranger, false},
		{"the zero identity", &astral.Identity{}, false},
		{"nil", nil, false},
	} {
		if got := e.mod.IsSwarmMember(c.id); got != c.want {
			t.Errorf("%s: IsSwarmMember = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestIsSwarmMemberOnAnUnclaimedNode: a node without an active contract has no
// swarm, so no identity is a member.
func TestIsSwarmMemberOnAnUnclaimedNode(t *testing.T) {
	sibling := astral.GenerateIdentity()
	mod := &Module{}
	stageMembers(t, mod, memberContract(t, astral.GenerateIdentity(), sibling))

	if mod.IsSwarmMember(sibling) {
		t.Fatal("an unclaimed node reports a member")
	}
}

// TestIsSwarmMemberFailsClosed: before Run builds the ban set, no identity
// is a member, even one SwarmState holds a membership of.
func TestIsSwarmMemberFailsClosed(t *testing.T) {
	e := newMemberEnv(t)
	e.mod.log = log.New(nil)
	sibling := astral.GenerateIdentity()
	e.stage(t, memberContract(t, e.issuer, sibling))
	e.mod.bans.Store(nil)

	if e.mod.IsSwarmMember(sibling) {
		t.Fatal("IsSwarmMember reported a member before the ban set was built")
	}
}

// BenchmarkIsSwarmMember measures the per-frame cost of the inbound relay
// check on a 10-node swarm with one ban, over an in-memory SwarmState.
func BenchmarkIsSwarmMember(b *testing.B) {
	issuer := astral.GenerateIdentity()
	mod := banModule(b, issuer)
	var last *astral.Identity
	var members []*auth.SignedContract
	for range 10 {
		last = astral.GenerateIdentity()
		members = append(members, memberContract(b, issuer, last))
	}
	stageMembers(b, mod, members...)
	seedBans(b, mod, sampleSigned(issuer, astral.GenerateIdentity()))

	b.ResetTimer()
	for range b.N {
		if !mod.IsSwarmMember(last) {
			b.Fatal("member not found")
		}
	}
}
