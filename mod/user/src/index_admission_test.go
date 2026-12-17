package user

import (
	"errors"
	"slices"
	"testing"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/mod/user/src/swarmstate"
)

// readAction is a permit action outside the relay-for, member and management permits.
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
		{"hosted_app of an app a stranger hosts", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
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

// TestIndexAdmitsMembershipOnlyFromTheSet: a membership the user issued,
// which SwarmState would admit, enters the index only once the set holds it,
// so no walk grants power by a membership the member set does not count.
func TestIndexAdmitsMembershipOnlyFromTheSet(t *testing.T) {
	f := newIndexFixture(t, true)
	m := nodeContract(f.userID, astral.GenerateIdentity())

	if err := f.mod.admitToIndex(m); !errors.Is(err, swarmstate.ErrNotYet) {
		t.Fatalf("admitToIndex before the set holds it: %v; want %v", err, swarmstate.ErrNotYet)
	}
	if _, err := f.mod.swarmState.Add(f.mod.ctx, m); err != nil {
		t.Fatalf("add the membership: %v", err)
	}
	if err := f.mod.admitToIndex(m); err != nil {
		t.Fatalf("admitToIndex once the set holds it: %v; want admitted", err)
	}
}

// TestIndexRefusesHostingTheUser: the index refuses a hosted_app contract to
// the user, a member or this node, self clause or not.
func TestIndexRefusesHostingTheUser(t *testing.T) {
	cases := []struct {
		name    string
		claimed bool
		build   func(t *testing.T, f *indexFixture) *auth.SignedContract
	}{
		{"a member hosts the user", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.storeMember(t), f.userID)
		}},
		{"this node hosts the user", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.nodeID, f.userID)
		}},
		{"a member hosts the user, beside another permit", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return contractWith(f.storeMember(t), f.userID, readAction, apphost.HostedAppAction{}.ObjectType())
		}},
		{"an app this node holds hosts the user, whose key this node holds", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			f.keys.held = append(f.keys.held, f.userID)
			return hostedAppContract(f.hold(), f.userID)
		}},
		{"a member hosts another member", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.storeMember(t), f.storeMember(t))
		}},
		{"this node hosts a member", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.nodeID, f.storeMember(t))
		}},
		{"an app hosts this node, claimed", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(astral.GenerateIdentity(), f.nodeID)
		}},
		{"an app hosts this node, unclaimed", false, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(astral.GenerateIdentity(), f.nodeID)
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

// TestIndexStillAdmitsHostedApp: the index admits the hosted_app contract of
// an app this node or a member hosts.
func TestIndexStillAdmitsHostedApp(t *testing.T) {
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
	})
}

// TestIndexAdmitsContractsOfThisNode: the self clause admits a contract this
// node issued or received, with no anchor.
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
// another app, a hosted_app contract among them, and nothing where one party's
// key is elsewhere.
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
		}, true},
		{"hosted_app held to held on a claimed node", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
			return hostedAppContract(f.hold(), f.hold())
		}, true},
		{"hosted_app from a stranger to a held app", true, func(t *testing.T, f *indexFixture) *auth.SignedContract {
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
