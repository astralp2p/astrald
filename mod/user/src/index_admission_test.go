package user

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// readAction is a permit action outside the hosted_app, member and management
// permits.
const readAction = "mod.objects.read_action"

// heldKeysCrypto is markerCrypto with a key index that holds the keys of held.
type heldKeysCrypto struct {
	markerCrypto
	held []*astral.Identity
}

func (c *heldKeysCrypto) PrivateKeyID(key *crypto.PublicKey) (*astral.ObjectID, error) {
	if !slices.ContainsFunc(c.held, secp256k1.Identity(key).IsEqual) {
		return nil, errors.New("no private key")
	}
	return &astral.ObjectID{}, nil
}

// indexFixture is a storeFixture whose key index holds no key until hold.
type indexFixture struct {
	*storeFixture
	keys *heldKeysCrypto
}

func newIndexFixture(t *testing.T, claimed bool) *indexFixture {
	t.Helper()
	f := &indexFixture{storeFixture: newStoreFixture(t, claimed), keys: &heldKeysCrypto{}}
	f.mod.Crypto = f.keys
	return f
}

// hold returns a new identity whose key the key index holds.
func (f *indexFixture) hold() *astral.Identity {
	id := astral.GenerateIdentity()
	f.keys.held = append(f.keys.held, id)
	return id
}

// storeMember adds a membership of a new node to the store and returns the
// node.
func (f *indexFixture) storeMember(t *testing.T) *astral.Identity {
	t.Helper()
	node := astral.GenerateIdentity()
	if _, err := f.mod.swarmState.Add(f.mod.ctx, nodeContract(f.userID, node)); err != nil {
		t.Fatalf("add a membership: %v", err)
	}
	return node
}

// indexCase is one contract put to admitToIndex: build returns it; admit
// reports whether the rule admits it.
type indexCase struct {
	name    string
	claimed bool
	build   func(t *testing.T, f *indexFixture) *auth.SignedContract
	admit   bool
}

// runIndexCases puts each case's contract to admitToIndex on a new fixture.
func runIndexCases(t *testing.T, cases []indexCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newIndexFixture(t, tc.claimed)
			err := f.mod.admitToIndex(tc.build(t, f))
			if tc.admit && err != nil {
				t.Fatalf("admitToIndex: %v; want admitted", err)
			}
			if !tc.admit && err == nil {
				t.Fatal("admitToIndex admitted the contract; want a refusal")
			}
		})
	}
}

// TestIndexRefusesForeignContract: the index refuses a contract SwarmState
// would not admit, of any kind; the rule it replaces passed every contract
// without a relay-for permit, so an app that stores objects or a peer that
// pushes them could index one.
func TestIndexRefusesForeignContract(t *testing.T) {
	runIndexCases(t, []indexCase{
		{"strangers on an unclaimed node", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(astral.GenerateIdentity(), astral.GenerateIdentity(), readAction)
		}, false},
		{"strangers on a claimed node", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(astral.GenerateIdentity(), astral.GenerateIdentity(), readAction)
		}, false},
		{"membership another user issued", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return nodeContract(astral.GenerateIdentity(), astral.GenerateIdentity())
		}, false},
		{"relay-for of an app a stranger hosts", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(astral.GenerateIdentity(), astral.GenerateIdentity())
		}, false},
		{"control: the user issued it", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(f.userID, astral.GenerateIdentity(), readAction)
		}, true},
		{"control: a member in the set issued it", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(f.storeMember(t), astral.GenerateIdentity(), readAction)
		}, true},
	})
}

// TestIndexAdmitsAnchorOnceInTheSet: a contract whose party is a member is
// refused while the membership is not in the set, and admitted once it is.
func TestIndexAdmitsAnchorOnceInTheSet(t *testing.T) {
	f := newIndexFixture(t, true)
	member := astral.GenerateIdentity()
	sc := contractWith(member, astral.GenerateIdentity(), readAction)

	if err := f.mod.admitToIndex(sc); !errors.Is(err, swarmstate.ErrNotYet) {
		t.Fatalf("admitToIndex before the membership: %v; want %v", err, swarmstate.ErrNotYet)
	}
	if _, err := f.mod.swarmState.Add(f.mod.ctx, nodeContract(f.userID, member)); err != nil {
		t.Fatalf("add the membership: %v", err)
	}
	if err := f.mod.admitToIndex(sc); err != nil {
		t.Fatalf("admitToIndex after the membership: %v; want admitted", err)
	}
}

// TestManagementEntersIndexOnlyThroughSwarmState: a management contract
// enters the index only when SwarmState would admit it, though it names this
// node or passes between held keys: it waits for the Membership of its
// subject, and one that outlasts that Membership never enters. A contract of
// another permit to this node is node-local and enters at once.
func TestManagementEntersIndexOnlyThroughSwarmState(t *testing.T) {
	f := newIndexFixture(t, true)
	membership := nodeContract(f.userID, f.nodeID)
	power := contractWith(f.userID, f.nodeID, manageSwarmAction)
	power.ExpiresAt = membership.ExpiresAt
	longer := contractWith(f.userID, f.nodeID, manageUserDataAction)
	longer.ExpiresAt = astral.Time(membership.ExpiresAt.Time().Add(time.Hour))
	held, other := f.hold(), f.hold()
	between := contractWith(held, other, manageUserDataAction)

	if err := f.mod.admitToIndex(contractWith(f.userID, f.nodeID, readAction)); err != nil {
		t.Fatalf("admitToIndex of a node-local read permit: %v; want admitted", err)
	}
	for name, sc := range map[string]*auth.SignedContract{
		"to this node": power, "between held keys": between,
	} {
		if err := f.mod.admitToIndex(sc); !errors.Is(err, swarmstate.ErrNotYet) {
			t.Errorf("admitToIndex of a management contract %v before the Membership: %v; want %v", name, err, swarmstate.ErrNotYet)
		}
	}

	if _, err := f.mod.swarmState.Add(f.mod.ctx, membership); err != nil {
		t.Fatalf("add the Membership of this node: %v", err)
	}
	if err := f.mod.admitToIndex(power); err != nil {
		t.Errorf("admitToIndex once the Membership is in the set: %v; want admitted", err)
	}
	if err := f.mod.admitToIndex(longer); !errors.Is(err, swarmstate.ErrNotYet) {
		t.Errorf("admitToIndex of a contract that outlasts the Membership: %v; want %v", err, swarmstate.ErrNotYet)
	}
}

// TestHostedAppToNodeUserOrMemberNotIndexed: the index refuses a hosted_app
// contract to the user, a member or this node, whoever issued it, since its
// issuer would relay as that identity (child 10); the self clause and the held
// keys do not open it. A mailbox's hosting contract takes the same guard
// (c10_mailbox).
func TestHostedAppToNodeUserOrMemberNotIndexed(t *testing.T) {
	hostedApp := apphost.HostedAppAction{}.ObjectType()
	cases := []struct {
		name    string
		claimed bool
		build   func(t *testing.T, f *indexFixture) *auth.SignedContract
	}{
		{"a member to the user", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.storeMember(t), f.userID)
		}},
		{"this node to the user", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.nodeID, f.userID)
		}},
		{"a member to the user beside another permit", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(f.storeMember(t), f.userID, readAction, hostedApp)
		}},
		{"an app this node holds to the user, whose key it holds", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			f.keys.held = append(f.keys.held, f.userID)
			return hostedAppContract(f.hold(), f.userID)
		}},
		{"a member to another member", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.storeMember(t), f.storeMember(t))
		}},
		{"this node to a member", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.nodeID, f.storeMember(t))
		}},
		{"a host to this node on a claimed node", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(astral.GenerateIdentity(), f.nodeID)
		}},
		{"a host to this node on an unclaimed node", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(astral.GenerateIdentity(), f.nodeID)
		}},
		{"a mailbox hosting contract of a member to the user", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return mailboxHostingContract(f.storeMember(t), f.userID)
		}},
		{"a mailbox hosting contract of this node to the user", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return mailboxHostingContract(f.nodeID, f.userID)
		}},
		{"a mailbox hosting contract of this node to a member", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return mailboxHostingContract(f.nodeID, f.storeMember(t))
		}},
		{"a mailbox hosting contract to this node", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return mailboxHostingContract(astral.GenerateIdentity(), f.nodeID)
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newIndexFixture(t, tc.claimed)
			if err := f.mod.admitToIndex(tc.build(t, f)); !errors.Is(err, errHostsSwarmIdentity) {
				t.Fatalf("admitToIndex: %v; want %v", err, errHostsSwarmIdentity)
			}
		})
	}
}

// TestIndexStillAdmitsHostedAppContract: the index admits the hosted_app
// contract of an app this node hosts, claimed or not, and of an app a member
// in the set hosts.
func TestIndexStillAdmitsHostedAppContract(t *testing.T) {
	runIndexCases(t, []indexCase{
		{"app on this unclaimed node", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.nodeID, astral.GenerateIdentity())
		}, true},
		{"app on this claimed node", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.nodeID, astral.GenerateIdentity())
		}, true},
		{"app on a member", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.storeMember(t), astral.GenerateIdentity())
		}, true},
		{"app on a node outside the set", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(astral.GenerateIdentity(), astral.GenerateIdentity())
		}, false},
		{"app on another node, this node unclaimed", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(astral.GenerateIdentity(), astral.GenerateIdentity())
		}, false},
		{"mailbox on this unclaimed node", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return mailboxHostingContract(f.nodeID, astral.GenerateIdentity())
		}, true},
		{"mailbox on this claimed node", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return mailboxHostingContract(f.nodeID, astral.GenerateIdentity())
		}, true},
		{"mailbox on a member", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return mailboxHostingContract(f.storeMember(t), astral.GenerateIdentity())
		}, true},
		{"mailbox on a node outside the set", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return mailboxHostingContract(astral.GenerateIdentity(), astral.GenerateIdentity())
		}, false},
	})
}

// TestIndexAdmitsContractsOfThisNode: the self clause admits a contract this
// node issued or received, with no anchor: the permit contract
// sys.register_manager writes through ProvisionApp on a fresh node among them.
func TestIndexAdmitsContractsOfThisNode(t *testing.T) {
	runIndexCases(t, []indexCase{
		{"node to app on an unclaimed node", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(f.nodeID, astral.GenerateIdentity(), auth.ServeAppsAction{}.ObjectType())
		}, true},
		{"node to app on a claimed node", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(f.nodeID, astral.GenerateIdentity(), auth.ServeAppsAction{}.ObjectType())
		}, true},
		{"identity to node on an unclaimed node", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(astral.GenerateIdentity(), f.nodeID, readAction)
		}, true},
		{"claim of an unclaimed node", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return nodeContract(astral.GenerateIdentity(), f.nodeID)
		}, true},
	})
}

// TestIndexAdmitsContractsBetweenHeldKeys: the self clause admits a contract
// between two identities whose keys this node holds, as a VFS shared with
// another app; it admits no hosted_app contract between them, whose issuer
// would host an app without being this node or a member, and nothing where one
// party's key is elsewhere.
func TestIndexAdmitsContractsBetweenHeldKeys(t *testing.T) {
	runIndexCases(t, []indexCase{
		{"held to held on an unclaimed node", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(f.hold(), f.hold(), readAction)
		}, true},
		{"held to held on a claimed node", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(f.hold(), f.hold(), readAction)
		}, true},
		{"hosted_app held to held on an unclaimed node", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.hold(), f.hold())
		}, false},
		{"hosted_app held to held on a claimed node", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.hold(), f.hold())
		}, false},
		{"hosted_app of a stranger to a held app", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(astral.GenerateIdentity(), f.hold())
		}, false},
		{"held to a stranger", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(f.hold(), astral.GenerateIdentity(), readAction)
		}, false},
		{"a stranger to held", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(astral.GenerateIdentity(), f.hold(), readAction)
		}, false},
	})
}

// TestHostedAppOfExpelledIssuerNotIndexed: the index refuses the hosted_app
// contract that a host the user expelled issued, though the set keeps the
// host's membership; the rule it replaced read the local swarm, which leaves
// out expelled nodes. Any other contract of the host keeps the store's rule.
func TestHostedAppOfExpelledIssuerNotIndexed(t *testing.T) {
	f := newIndexFixture(t, true)
	expelled, member := f.storeMember(t), f.storeMember(t)
	if _, err := f.mod.swarmState.Add(f.mod.ctx, sampleSignedValid(f.userID, expelled)); err != nil {
		t.Fatalf("add the expulsion: %v", err)
	}

	if err := f.mod.admitToIndex(hostedAppContract(expelled, astral.GenerateIdentity())); !errors.Is(err, errHostingExpelledHost) {
		t.Errorf("hosted_app of an app on the expelled host: %v; want %v", err, errHostingExpelledHost)
	}
	if err := f.mod.admitToIndex(hostedAppContract(member, astral.GenerateIdentity())); err != nil {
		t.Errorf("hosted_app of an app on a member: %v; want admitted", err)
	}
	if err := f.mod.admitToIndex(mailboxHostingContract(expelled, astral.GenerateIdentity())); !errors.Is(err, errHostingExpelledHost) {
		t.Errorf("hosting contract of a mailbox on the expelled host: %v; want %v", err, errHostingExpelledHost)
	}
	if err := f.mod.admitToIndex(contractWith(expelled, astral.GenerateIdentity(), readAction)); err != nil {
		t.Errorf("another contract of the expelled host: %v; want admitted", err)
	}
}

// TestIndexRefusesContractWithNilPermit: a contract holding a nil permit is
// refused, not read. The rule it replaces read every permit of any contract
// and panicked on a nil one, which the indexer meets in any object an app
// stores.
func TestIndexRefusesContractWithNilPermit(t *testing.T) {
	for _, claimed := range []bool{false, true} {
		f := newIndexFixture(t, claimed)
		sc := hostedAppContract(f.nodeID, astral.GenerateIdentity())
		sc.Permits = append(sc.Permits, nil)

		if err := f.mod.admitToIndex(sc); !errors.Is(err, errNilPermit) {
			t.Errorf("claimed %v: admitToIndex: %v; want %v", claimed, err, errNilPermit)
		}
	}
}

// TestIndexRefusesIncompleteContract: a contract without a body, an issuer or
// a subject is refused.
func TestIndexRefusesIncompleteContract(t *testing.T) {
	f := newIndexFixture(t, true)
	for name, sc := range map[string]*auth.SignedContract{
		"no body":    {},
		"no issuer":  contractWith(nil, f.nodeID, readAction),
		"no subject": contractWith(f.nodeID, nil, readAction),
	} {
		if err := f.mod.admitToIndex(sc); !errors.Is(err, errIncompleteContract) {
			t.Errorf("%v: admitToIndex: %v; want %v", name, err, errIncompleteContract)
		}
	}
}
