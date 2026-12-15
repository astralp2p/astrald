package sys_test

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	cryptoclient "github.com/astralp2p/astral-go/api/crypto/client"
	"github.com/astralp2p/astral-go/api/secp256k1"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	sysclient "github.com/astralp2p/astral-go/api/sys/client"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/core"
	"github.com/astralp2p/astrald/core/nodetest"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
)

// hashSigner signs hashes with a key only the test holds, as a device does,
// and counts the requests that reach it.
type hashSigner struct {
	key    *crypto.PrivateKey
	hashes atomic.Int32
}

func (s *hashSigner) SignHash(_ *astral.Context, req *crypto.SignHashRequest) (*crypto.Signature, error) {
	s.hashes.Add(1)
	return secp256k1sig.SignASN1(s.key, req.Hash)
}

func (s *hashSigner) SignText(*astral.Context, *crypto.SignTextRequest) (*crypto.Signature, error) {
	return nil, errors.New("this signer signs hashes only")
}

// bootstrapWithKey calls user.bootstrap in key mode for userID as client.
//
// why a raw query: the astral-go client's Bootstrap sends no key argument.
func bootstrapWithKey(ctx *astral.Context, client *astrald.Client, node, userID *astral.Identity) (*user.BootstrapResult, error) {
	ch, err := client.WithTarget(node).QueryChannel(ctx, user.OpBootstrap, query.Args{"key": userID.String()})
	if err != nil {
		return nil, err
	}
	defer ch.Close()

	var result *user.BootstrapResult
	err = ch.Switch(channel.Expect(&result), channel.PassErrors, channel.WithContext(ctx))
	return result, err
}

// TestManagerClaimsThroughASignerBinding: on an unclaimed node wired as
// astrald wires it, the manager binds a user key that no node holds, and
// user.bootstrap in key mode claims the node for that user through the
// binding, which signs each of the three claim contracts once. Once the node
// is claimed, the manager binds the key no more.
func TestManagerClaimsThroughASignerBinding(t *testing.T) {
	n := nodetest.Run(t, nodetest.Config{"user": "", "apphost": ""})
	ctx, cancel := astral.NewContext(nil).WithTimeout(nodetest.Timeout)
	defer cancel()

	token, err := sysclient.New(n.Identity(), core.NewClientAs(n.Node, n.Identity())).
		RegisterManager(ctx, &sysapi.RegisterManagerRequest{Name: "signer"})
	if err != nil {
		t.Fatalf("sys.register_manager: %v", err)
	}
	manager := core.NewClientAs(n.Node, token.Identity)
	signers := cryptoclient.New(n.Identity(), manager)

	signer := &hashSigner{key: secp256k1.New()}
	userKey := secp256k1.PublicKey(signer.key)
	userID := secp256k1.Identity(userKey)
	pair := []*crypto.SignerKey{{Key: userKey, Scheme: crypto.SchemeASN1}}

	binding, err := signers.RegisterSigner(ctx, pair, signer)
	if err != nil {
		t.Fatalf("the manager binds the user key on the unclaimed node: %v", err)
	}
	defer binding.Close()

	result, err := bootstrapWithKey(ctx, manager, n.Identity(), userID)
	if err != nil || !result.Identity.IsEqual(userID) {
		t.Fatalf("user.bootstrap with the key of %v: %v, %v; want the user", userID, result, err)
	}
	if got := signer.hashes.Load(); got != 3 {
		t.Fatalf("the binding signed %d hashes; want the three claim contracts", got)
	}
	info, err := n.User(n.Identity()).Info(ctx)
	if err != nil || info.Contract == nil || !info.Contract.Issuer.IsEqual(userID) {
		t.Fatalf("the node after the claim: %v, %v; want the claim of %v", info, err, userID)
	}

	// why the first binding stays open: the op checks the action before it
	// claims the pair, so the refusal is the action's, not the claimed pair's.
	_, err = signers.RegisterSigner(ctx, pair, signer)
	if err == nil || !strings.Contains(err.Error(), auth.ErrNotPermitted.Error()) {
		t.Fatalf("the manager binds the user key on the claimed node: %v; want %q", err, auth.ErrNotPermitted)
	}
}
