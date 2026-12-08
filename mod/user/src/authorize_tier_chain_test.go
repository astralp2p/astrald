package user

import (
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// chainRows are the matrix rows a member held before the tiers, and the rows
// phase 3 adds to the Privileged row, with the verdict for an app holding a
// contract from each column (delegation 0).
//
// A contract from a Trusted node or a Member gives its app nothing, because
// their clauses answer only for the node itself. A Privileged contract carries
// the rights of the Privileged row (operator, 2026-12-08).
//
//	columns: user node privileged trusted member expelled lapsed other stranger
func chainRows() []tierRow {
	byName := map[string]string{
		"ConnectAction": "YYYNNNNNN",
		"AdminNetwork":  "YYYNNNNNN",
		"SeeSwarm":      "YYYNNNNNN",
		"SeeObjects":    "YYYNNNNNN",
		// note: a contract from this node gives its app no discovery, because
		// this node itself holds none.
		"ServiceDiscovery on this node": "YNYNNNNNN",
		"SeeNodeState":                  "YYYNNNNNN",
		"UseBlueprints":                 "YYYNNNNNN",
		"VFS read":                      "YYYNNNNNN",
		"VFS write":                     "YYYNNNNNN",
	}
	var rows []tierRow
	for _, row := range tierRows() {
		if want, ok := byName[row.name]; ok {
			row.want = want
			rows = append(rows, row)
		}
	}
	if len(rows) != len(byName) {
		panic("chainRows names a row tierRows lacks")
	}
	return rows
}

// TestTierChains indexes a contract from each column to an app, one permit per
// action of chainRows, and asks whether the app holds the action.
func TestTierChains(t *testing.T) {
	for _, row := range chainRows() {
		for i := range tierColumns {
			t.Run(row.name+"/from "+tierColumns[i], func(t *testing.T) {
				w := newTierWorld(t)
				app := astral.GenerateIdentity()
				action := row.action(w, app)

				w.grant(w.columns()[i], app, action, 0)

				want := row.want[i] == 'Y'
				if got := w.authorize(action); got != want {
					t.Fatalf("app authorized %v; want %v", got, want)
				}
			})
		}
	}
}

// permitContract is an unexpired issuer→subject contract with one permit for
// action and signatures the test verifier accepts.
func permitContract(issuer, subject *astral.Identity, action string) *auth.SignedContract {
	sig := &crypto.Signature{Scheme: crypto.SchemeASN1, Data: astral.Bytes16("unchecked")}
	return &auth.SignedContract{
		Contract: &auth.Contract{
			Issuer:    issuer,
			Subject:   subject,
			Permits:   []*auth.Permit{{Action: astral.String8(action)}},
			ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
		},
		IssuerSig:  sig,
		SubjectSig: sig,
	}
}

// TestAMemberActsAsItself: the node-local Member clauses still answer when the
// Member is the caller.
func TestAMemberActsAsItself(t *testing.T) {
	w := newTierWorld(t)

	if !w.authorize(&nodes.ConnectAction{Action: auth.NewAction(w.member)}) {
		t.Error("a Member must connect as itself")
	}
	if !w.authorize(&user.SeeSwarmAction{Action: auth.NewAction(w.member)}) {
		t.Error("a Member must see the swarm as itself")
	}
}

// TestAMemberCannotPassItsRightsOnThroughAChain: a Member that delegates its
// Connect and SeeSwarm one hop further gives the far end nothing either.
func TestAMemberCannotPassItsRightsOnThroughAChain(t *testing.T) {
	w := newTierWorld(t)
	mid, app := astral.GenerateIdentity(), astral.GenerateIdentity()

	for _, action := range []auth.ActionObject{
		&nodes.ConnectAction{Action: auth.NewAction(app)},
		&user.SeeSwarmAction{Action: auth.NewAction(app)},
	} {
		w.grant(w.member, mid, action, 1)
		w.grant(mid, app, action, 0)
		if w.authorize(action) {
			t.Errorf("%s: a Member's chain authorized its far end", action.ObjectType())
		}
	}
}

// TestAUserSignedContractStillGivesAMemberMore: the user widens a Member with a
// contract it signs; the tier only sets the default.
func TestAUserSignedContractStillGivesAMemberMore(t *testing.T) {
	w := newTierWorld(t)
	see := &auth.SeeObjectsAction{Action: auth.NewAction(w.member)}

	if w.authorize(see) {
		t.Fatal("fixture: a Member reads objects without a contract")
	}
	w.grant(w.user, w.member, see, 0)
	if !w.authorize(see) {
		t.Fatal("a user-signed SeeObjects contract must authorize the Member")
	}
}

// TestATrustedNodeActsAsItself: the node-local Trusted clauses still answer
// when the Trusted node is the caller.
func TestATrustedNodeActsAsItself(t *testing.T) {
	w := newTierWorld(t)

	if !w.authorize(&auth.SeeObjectsAction{Action: auth.NewAction(w.trusted)}) {
		t.Error("a Trusted node must read objects as itself")
	}
	if !w.authorize(&nodes.ConnectAction{Action: auth.NewAction(w.trusted)}) {
		t.Error("a Trusted node must connect as itself")
	}
	if !w.authorize(&user.SeeSwarmAction{Action: auth.NewAction(w.trusted)}) {
		t.Error("a Trusted node must see the swarm as itself")
	}
}

// TestATrustedNodeCannotPassItsRightsOnThroughAChain: a Trusted node that
// delegates its object reads, Connect and SeeSwarm one hop further gives the
// far end nothing either.
func TestATrustedNodeCannotPassItsRightsOnThroughAChain(t *testing.T) {
	w := newTierWorld(t)
	mid, app := astral.GenerateIdentity(), astral.GenerateIdentity()

	for _, action := range []auth.ActionObject{
		&auth.SeeObjectsAction{Action: auth.NewAction(app)},
		&nodes.ConnectAction{Action: auth.NewAction(app)},
		&user.SeeSwarmAction{Action: auth.NewAction(app)},
	} {
		w.grant(w.trusted, mid, action, 1)
		w.grant(mid, app, action, 0)
		if w.authorize(action) {
			t.Errorf("%s: a Trusted node's chain authorized its far end", action.ObjectType())
		}
	}
}

// TestAUserSignedContractStillGivesATrustedNodeMore: the user widens a Trusted
// node with a contract it signs; the tier only sets the default.
func TestAUserSignedContractStillGivesATrustedNodeMore(t *testing.T) {
	w := newTierWorld(t)
	admin := &auth.AdminNetworkAction{Action: auth.NewAction(w.trusted)}

	if w.authorize(admin) {
		t.Fatal("fixture: a Trusted node administers the network without a contract")
	}
	w.grant(w.user, w.trusted, admin, 0)
	if !w.authorize(admin) {
		t.Fatal("a user-signed AdminNetwork contract must authorize the Trusted node")
	}
}

// TestAPrivilegedContractPassesOnItsRowOnly: a contract from a Privileged
// sibling to an app gives the app exactly the Privileged column of the matrix,
// one action per contract.
func TestAPrivilegedContractPassesOnItsRowOnly(t *testing.T) {
	privileged := -1
	for i, name := range tierColumns {
		if name == "privileged" {
			privileged = i
		}
	}

	for _, row := range tierRows() {
		if row.action == nil {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			w := newTierWorld(t)
			app := astral.GenerateIdentity()
			action := row.action(w, app)

			w.grant(w.privileged, app, action, 0)

			want := row.want[privileged] == 'Y'
			if got := w.authorize(action); got != want {
				t.Fatalf("app authorized %v; want %v", got, want)
			}
		})
	}
}

// TestAPrivilegedChainThroughAHostingNode walks the chain shape user →
// Privileged node → hosting node → app, with a Member as the host. A
// Privileged contract delegable one hop carries the Privileged row to the app;
// one that is not delegable, or the host's contract alone, carries nothing.
func TestAPrivilegedChainThroughAHostingNode(t *testing.T) {
	privileged := -1
	for i, name := range tierColumns {
		if name == "privileged" {
			privileged = i
		}
	}

	cases := []struct {
		name    string
		chain   func(w *tierWorld, app *astral.Identity, action auth.ActionObject)
		fromRow bool
	}{
		{"delegable one hop", func(w *tierWorld, app *astral.Identity, action auth.ActionObject) {
			w.grant(w.privileged, w.member, action, 1)
			w.grant(w.member, app, action, 0)
		}, true},
		{"not delegable", func(w *tierWorld, app *astral.Identity, action auth.ActionObject) {
			w.grant(w.privileged, w.member, action, 0)
			w.grant(w.member, app, action, 0)
		}, false},
		{"the host's contract alone", func(w *tierWorld, app *astral.Identity, action auth.ActionObject) {
			w.grant(w.member, app, action, 0)
		}, false},
	}

	for _, row := range tierRows() {
		if row.action == nil {
			continue
		}
		for _, c := range cases {
			t.Run(row.name+"/"+c.name, func(t *testing.T) {
				w := newTierWorld(t)
				app := astral.GenerateIdentity()
				action := row.action(w, app)

				c.chain(w, app, action)

				want := c.fromRow && row.want[privileged] == 'Y'
				if got := w.authorize(action); got != want {
					t.Fatalf("app authorized %v; want %v", got, want)
				}
			})
		}
	}
}

// TestTheClaimContractCarriesNoManagementPermit: the claim bootstrap issues is
// a Privileged membership and nothing else, so the rights of a claimed sibling
// come from the tier clauses alone.
func TestTheClaimContractCarriesNoManagementPermit(t *testing.T) {
	c := newClaimContract(astral.GenerateIdentity(), astral.GenerateIdentity())

	if len(c.Permits) != 1 || string(c.Permits[0].Action) != user.TierPrivilegedMember.Action() {
		t.Fatalf("claim permits %v; want the Privileged membership permit alone", c.Permits)
	}
	if tier, ok := user.ContractTier(c); !ok || tier != user.TierPrivilegedMember {
		t.Fatalf("claim tier %q, %v; want %q", tier, ok, user.TierPrivilegedMember)
	}
}

// forbiddenRows are the actions no tier holds, by the matrix, with what each
// is asked about.
func forbiddenRows(w *tierWorld, actor *astral.Identity) []auth.ActionObject {
	return []auth.ActionObject{
		&user.AdminSwarmAction{Action: auth.NewAction(actor)},
		&auth.SudoAction{Action: auth.NewAction(actor), AsID: w.user},
		&nodes.RelayForAction{Action: auth.NewAction(actor), ForID: w.user},
		&shell.ShellAction{Action: auth.NewAction(actor)},
		&auth.ConfigureNodeStateAction{Action: auth.NewAction(actor)},
		&auth.AdminManageAppsAction{Action: auth.NewAction(actor)},
	}
}

// TestTheClaimContractLeadsToNoForbiddenRight: a sibling holding the contract
// a claim issues holds none of AdminSwarm, Sudo as the user, relaying as the
// user, Shell, ConfigureNodeState and AdminManageApps, and a contract it signs
// passes none of them on.
func TestTheClaimContractLeadsToNoForbiddenRight(t *testing.T) {
	w := newTierWorld(t)

	for _, action := range forbiddenRows(w, w.privileged) {
		if w.authorize(action) {
			t.Errorf("%s: the claimed sibling holds it", action.ObjectType())
		}
	}

	app := astral.GenerateIdentity()
	for _, action := range forbiddenRows(w, app) {
		w.grant(w.privileged, app, action, 0)
		if w.authorize(action) {
			t.Errorf("%s: a contract from the claimed sibling passes it on", action.ObjectType())
		}
	}
}

// TestALegacyManagementContractLeadsToNoForbiddenRightButAdminSwarm: a node
// holding a legacy management contract, user.NewNodeContract(true), holds none
// of Sudo as the user, relaying as the user, Shell, ConfigureNodeState and
// AdminManageApps, and passes none of them on.
//
// fixme: the walk still honours the legacy contract's user-signed AdminSwarm
// permit, delegable one hop, so its holder and an app it signs for hold
// AdminSwarm. The memberships PR stops issuing it; indexed copies stay live
// until they expire. Pinned here as a known finding, not fixed in phase 1.
func TestALegacyManagementContractLeadsToNoForbiddenRightButAdminSwarm(t *testing.T) {
	w := newTierWorld(t)
	adminSwarm := user.AdminSwarmAction{}.ObjectType()

	for _, action := range forbiddenRows(w, w.legacy) {
		want := action.ObjectType() == adminSwarm
		if got := w.authorize(action); got != want {
			t.Errorf("%s: the legacy holder authorized %v; want %v", action.ObjectType(), got, want)
		}
	}

	app := astral.GenerateIdentity()
	for _, action := range forbiddenRows(w, app) {
		w.grant(w.legacy, app, action, 0)
		want := action.ObjectType() == adminSwarm
		if got := w.authorize(action); got != want {
			t.Errorf("%s: a contract from the legacy holder authorized %v; want %v", action.ObjectType(), got, want)
		}
	}
}

// TestKnownIdentityLendingPaths pins the two paths by which a node still lends
// its whole identity, and with it the node-local clauses, to another one. They
// are known and not closed in phase 1.
//
// note: a Sudo contract whose AsID is its issuer lets the subject act as the
// issuer (mod/auth AuthorizeSudo answers the issuer at the chain's top).
// note: a Trusted-to-Member relay-for contract, which AdmitRelayContract admits
// because it checks only the subject and the sender, lets the Member relay
// queries whose caller is the Trusted node; the peer runs them as that node.
func TestKnownIdentityLendingPaths(t *testing.T) {
	w := newTierWorld(t)
	app := astral.GenerateIdentity()

	sudo := &auth.SudoAction{Action: auth.NewAction(app), AsID: w.member}
	w.grant(w.member, app, sudo, 0)
	if !w.authorize(sudo) {
		t.Error("a Sudo contract from a Member no longer lets its subject act as the Member")
	}

	sc := permitContract(w.trusted, w.member, nodes.RelayForAction{}.ObjectType())
	if err := w.mod.AdmitRelayContract(w.member, sc); err != nil {
		t.Fatalf("the Trusted-to-Member relay-for contract is not admitted: %v", err)
	}
	if err := w.authority.IndexContract(astral.NewContext(nil), sc); err != nil {
		t.Fatalf("index: %v", err)
	}
	relay := &nodes.RelayForAction{Action: auth.NewAction(w.member), ForID: w.trusted}
	if !w.authorize(relay) {
		t.Error("a relay-for contract from a Trusted node no longer lets a Member relay as it")
	}
}
