package user_test

import (
	"errors"
	"io"
	"testing"
	"time"

	objectsClient "github.com/astralp2p/astral-go/api/objects/client"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
)

// readOn reads the object id from target's objects.read as from itself, through from's links.
func readOn(from, target *nodetest.Node, id *astral.ObjectID) ([]byte, error) {
	ctx, cancel := astral.NewContext(nil).IncludeZone(astral.ZoneNetwork).WithTimeout(nodetest.Timeout)
	defer cancel()
	client := objectsClient.New(target.Identity(), core.NewClientAs(from.Node, from.Identity()))
	r, err := client.Read(ctx, id, 0, 0)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// TestMemberCannotReadUserKeyObjectOnSibling: after its claim, a holds the user's private key as
// an ordinary object (op_bootstrap.go). A sibling m that the user made a Member is refused
// objects.read of that key on a, as itself. A sibling that the user gave ManageUserDataAction reads the same
// object over the same path, so the refusal comes from m's lack of ManageUserDataAction and not from the route.
//
// note: the ManageUserDataAction read is the known exposure of a software key (operator, 2026-12-08), kept
// here as the control.
func TestMemberCannotReadUserKeyObjectOnSibling(t *testing.T) {
	a := nodetest.Run(t, connectConfig)
	m, dataManager := nodetest.Run(t, connectConfig), nodetest.Run(t, connectConfig)
	userID := a.Bootstrap("").Identity
	for _, sibling := range []*nodetest.Node{m, dataManager} {
		sibling.AddEndpoint(a)
		membership, err := user.NewMembership(userID, sibling.Identity(), nil, time.Hour)
		if err != nil {
			t.Fatalf("new membership: %v", err)
		}
		storeSigned(t, membership, a, sibling, a)
		if !a.InSwarm(sibling.Identity()) {
			t.Fatalf("the sibling %v is not in a's swarm", sibling.Identity())
		}
	}
	// why the swarm state: a indexes a management contract only once the set
	// holds the Membership of its subject.
	storeSigned(t, powerTo(t, userID, dataManager.Identity(), manageUserDataAction), a, dataManager, a)

	keyID, err := a.Modules().Find("crypto").(cryptomod.Module).PrivateKeyID(secp256k1.FromIdentity(userID))
	if err != nil {
		t.Fatalf("find the user's key on a: %v", err)
	}

	_, err = readOn(m, a, keyID)
	var rejected *astral.ErrRejected
	if !errors.As(err, &rejected) || rejected.Code != astral.CodeRejected {
		t.Fatalf("the Member m reads the user's key on a: %v; want the query rejected with code %v", err, astral.CodeRejected)
	}

	key, err := readOn(dataManager, a, keyID)
	if err != nil {
		t.Fatalf("the ManageUserDataAction holder sibling reads the user's key on a: %v", err)
	}
	if len(key) == 0 || keyID.Size != uint64(len(key)) {
		t.Fatalf("the ManageUserDataAction holder sibling read %d bytes of the user's key; want %d", len(key), keyID.Size)
	}
}
