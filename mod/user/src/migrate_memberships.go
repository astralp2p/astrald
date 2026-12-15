package user

import (
	"github.com/astralp2p/astral-go/astral"
)

// migrateIndexMemberships adds to SwarmState, once per node, every Membership
// of the active user in force that the auth index holds, and then sets the
// marker MembershipsMigrated. It does nothing on an unclaimed node, and once
// the marker is set.
//
// why: the members are read from SwarmState alone (activeMemberships), while
// a node that ran an earlier build may hold a Membership in the auth index
// only; without the move such a member would leave the swarm at the upgrade
// (c8_upgrade).
// why no marker when the index cannot be read: the next start tries again.
// note: admission still decides; Add of an entry the set holds is a no-op.
// todo: delete with the marker in the release after the next one.
func (mod *Module) migrateIndexMemberships() {
	swarmUser := mod.Identity()
	if swarmUser == nil || mod.membershipsMigrated() {
		return
	}

	memberships, err := mod.indexedMemberships(swarmUser)
	if err != nil {
		mod.log.Error("find the memberships to add to the swarm state: %v", err)
		return
	}
	now := mod.now()
	for _, sc := range memberships {
		if now.Before(sc.ExpiresAt.Time()) {
			mod.addSwarmEntry(sc)
		}
	}

	done := astral.Bool(true)
	if err := mod.config.MembershipsMigrated.Set(mod.ctx, &done); err != nil {
		mod.log.Error("mark the memberships migrated: %v", err)
	}
}

// membershipsMigrated reports whether migrateIndexMemberships has run.
func (mod *Module) membershipsMigrated() bool {
	done := mod.config.MembershipsMigrated.Get()
	return done != nil && bool(*done)
}
