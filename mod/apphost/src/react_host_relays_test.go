package apphost

import (
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

// hostedAppUntil returns the hosted_app contract that makes host the host of
// app until expires.
func hostedAppUntil(host, app *astral.Identity, expires time.Time) *auth.SignedContract {
	sc := hostedAppContract(host, app)
	sc.ExpiresAt = astral.Time(expires)
	return sc
}

// relaysHost returns the module of node self whose auth index holds
// contracts and whose user module is u, and its host_relays reactor.
func relaysHost(self *astral.Identity, u *requestsUser, contracts ...*auth.SignedContract) (*Module, *contractIndex, *hostRelays) {
	mod, index := hostsModule(self, contracts...)
	mod.User = u
	return mod, index, &hostRelays{mod: mod}
}

// relayPass runs r over v once and returns what it writes.
func relayPass(t *testing.T, r *hostRelays, v *answerView) []astral.Object {
	t.Helper()
	out, err := r.React(astral.NewContext(nil), v)
	if err != nil {
		t.Fatalf("react: %v", err)
	}
	return out
}

// requireWrites fails unless out holds exactly want, in order.
func requireWrites(t *testing.T, out []astral.Object, want ...*auth.SignedContract) {
	t.Helper()
	if !slices.EqualFunc(out, want, func(obj astral.Object, sc *auth.SignedContract) bool { return obj == astral.Object(sc) }) {
		t.Fatalf("host_relays wrote %v; want %v", out, want)
	}
}

// TestHostRelaysAddsHeldContractsTheViewLacks: on a node that is a member of
// its swarm, the reactor writes each hosted_app contract in force this node
// issued that the view lacks, and leaves out the one the view holds.
func TestHostRelaysAddsHeldContractsTheViewLacks(t *testing.T) {
	self := astral.GenerateIdentity()
	until := time.Now().Add(time.Hour)
	held := hostedAppUntil(self, astral.GenerateIdentity(), until)
	lacked := hostedAppUntil(self, astral.GenerateIdentity(), until)
	_, _, r := relaysHost(self, &requestsUser{owner: astral.GenerateIdentity()}, held, lacked)

	requireWrites(t, relayPass(t, r, &answerView{entries: []astral.Object{held}}), lacked)
}

// TestHostRelaysAddsNothingUnclaimed: the reactor reads no index and writes
// nothing on an unclaimed node, nor while this node is no member of its
// swarm, and it writes the contracts once the node is a member.
func TestHostRelaysAddsNothingUnclaimed(t *testing.T) {
	self := astral.GenerateIdentity()
	sc := hostedAppUntil(self, astral.GenerateIdentity(), time.Now().Add(time.Hour))
	u := &requestsUser{outside: true}
	_, index, r := relaysHost(self, u, sc)
	v := &answerView{}

	requireWrites(t, relayPass(t, r, v))
	u.owner = astral.GenerateIdentity()
	requireWrites(t, relayPass(t, r, v))
	if n := len(index.recorded()); n != 0 {
		t.Fatalf("host_relays looked up the index %d times before this node was a member; want none", n)
	}

	u.outside = false
	requireWrites(t, relayPass(t, r, v), sc)
}

// TestHostRelaysRunsOncePerUser: after one pass that read the index for a
// user, the reactor reads it again only for another user, such as one that
// claims the node after the first expelled it.
func TestHostRelaysRunsOncePerUser(t *testing.T) {
	self := astral.GenerateIdentity()
	sc := hostedAppUntil(self, astral.GenerateIdentity(), time.Now().Add(time.Hour))
	u := &requestsUser{owner: astral.GenerateIdentity()}
	_, index, r := relaysHost(self, u, sc)
	v := &answerView{}

	requireWrites(t, relayPass(t, r, v), sc)
	requireWrites(t, relayPass(t, r, v))
	if n := len(index.recorded()); n != 1 {
		t.Fatalf("host_relays looked up the index %d times for one user; want once", n)
	}

	u.owner = astral.GenerateIdentity()
	requireWrites(t, relayPass(t, r, v), sc)
}

// TestHostRelaysLeavesOutExpiredAndOtherIssuers: the reactor writes neither
// an expired hosted_app contract of this node nor a hosted_app contract
// another member issued, and it asks the index for this node's alone.
func TestHostRelaysLeavesOutExpiredAndOtherIssuers(t *testing.T) {
	self, member := astral.GenerateIdentity(), astral.GenerateIdentity()
	now := time.Now()
	expired := hostedAppUntil(self, astral.GenerateIdentity(), now.Add(-time.Minute))
	foreign := hostedAppUntil(member, astral.GenerateIdentity(), now.Add(time.Hour))
	own := hostedAppUntil(self, astral.GenerateIdentity(), now.Add(time.Hour))
	_, index, r := relaysHost(self, &requestsUser{owner: astral.GenerateIdentity()}, expired, foreign, own)

	requireWrites(t, relayPass(t, r, &answerView{}), own)
	lookups := index.recorded()
	if len(lookups) != 1 || !lookups[0].issuer.IsEqual(self) || !slices.Equal(lookups[0].actions, []string{hostedAppType}) {
		t.Fatalf("host_relays looked up %v; want the hosted_app contracts this node issued", lookups)
	}
}
