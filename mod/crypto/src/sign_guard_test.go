package crypto

import (
	"errors"
	"io"
	"strings"
	"testing"

	authapi "github.com/astralp2p/astral-go/api/auth"
	cryptoapi "github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/shell"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	authmod "github.com/astralp2p/astrald/mod/auth"
	cryptomod "github.com/astralp2p/astrald/mod/crypto"
)

// identityNode is an astral.Node that answers Identity only.
type identityNode struct {
	astral.Node
	id *astral.Identity
}

func (n *identityNode) Identity() *astral.Identity { return n.id }

// sudoTable answers shell.SudoAction for the listed actor→target pairs and nothing
// else. Every other auth method panics through the embedded nil interface.
type sudoTable struct {
	authmod.Module
	pairs map[[2]string]bool
}

func (s *sudoTable) Authorize(_ *astral.Context, object astral.Object) bool {
	action, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	sudo, ok := action.(*shell.SudoAction)
	return ok && s.pairs[[2]string{sudo.Actor().String(), sudo.AsID.String()}]
}

// TestAuthorizeSigner pins the signer rule every signing op shares: the
// caller's own key unless it is the node's, or a key the caller may sudo to.
func TestAuthorizeSigner(t *testing.T) {
	node := astral.GenerateIdentity()
	app := astral.GenerateIdentity()
	user := astral.GenerateIdentity()
	sudoer := astral.GenerateIdentity()

	mod := &Module{
		node: &identityNode{id: node},
		Deps: Deps{Auth: &sudoTable{pairs: map[[2]string]bool{
			{sudoer.String(), user.String()}: true,
			{sudoer.String(), node.String()}: true,
			// note: an identity may sudo to itself, so the node always holds sudo for itself; the self branch refuses first.
			{node.String(), node.String()}: true,
		}}},
	}

	for _, tc := range []struct {
		name   string
		caller *astral.Identity
		key    *cryptoapi.PublicKey
		want   error
	}{
		{"self", app, secp256k1.FromIdentity(app), nil},
		{"the node as itself, holding sudo for itself", node, secp256k1.FromIdentity(node), cryptomod.ErrNodeKeyNotSignable},
		{"a foreign identity", app, secp256k1.FromIdentity(user), cryptomod.ErrForeignKey},
		{"the node key without sudo", app, secp256k1.FromIdentity(node), cryptomod.ErrForeignKey},
		{"sudo to a user", sudoer, secp256k1.FromIdentity(user), nil},
		{"sudo to the node", sudoer, secp256k1.FromIdentity(node), nil},
		{"the node as another identity", node, secp256k1.FromIdentity(user), cryptomod.ErrForeignKey},
		{"a key of another type", app, &cryptoapi.PublicKey{Type: "ed25519", Key: []byte{1, 2, 3}}, cryptomod.ErrForeignKey},
		{"a malformed key", app, &cryptoapi.PublicKey{Type: secp256k1.KeyType, Key: []byte{1}}, cryptomod.ErrForeignKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := mod.AuthorizeSigner(astral.NewContext(nil), tc.caller, tc.key)
			if !errors.Is(err, tc.want) {
				t.Fatalf("AuthorizeSigner = %v; want %v", err, tc.want)
			}
		})
	}
}

// localManagerSudo lets manager sudo to node on a local query only, as the mod/sys row does.
type localManagerSudo struct {
	authmod.Module
	manager, node *astral.Identity
}

func (a *localManagerSudo) Authorize(ctx *astral.Context, object astral.Object) bool {
	action, ok := object.(authapi.Authorizable)
	if !ok {
		return false
	}

	sudo, ok := action.(*shell.SudoAction)
	return ok && authmod.IsLocalQuery(ctx) && sudo.Actor().IsEqual(a.manager) && sudo.AsID.IsEqual(a.node)
}

// TestManagerSignsAsTheNodeOnLocalQueries: sign_hash and sign_text let the manager sign under the node key on a
// local query and refuse it on one of an unknown origin.
func TestManagerSignsAsTheNodeOnLocalQueries(t *testing.T) {
	node, manager := astral.GenerateIdentity(), astral.GenerateIdentity()
	nodeKey := secp256k1.FromIdentity(node)
	mod := &Module{
		node: &identityNode{id: node},
		Deps: Deps{Auth: &localManagerSudo{manager: manager, node: node}},
	}
	mod.AddEngine(&localEngine{key: nodeKey})
	key, _ := nodeKey.MarshalText()

	for _, op := range []struct {
		name string
		fn   any
		args map[string]string
	}{
		{"crypto.sign_hash", mod.OpSignHash, map[string]string{"hash": "00", "key": string(key)}},
		{"crypto.sign_text", mod.OpSignText, map[string]string{"text": "hello", "key": string(key)}},
	} {
		for _, tc := range []struct {
			origin string
			signs  bool
		}{
			{"", true},
			{astral.OriginLocal, true},
			{"new", false},
		} {
			t.Run(op.name+" origin "+tc.origin, func(t *testing.T) {
				routed, err := routing.NewOp(op.fn)
				if err != nil {
					t.Fatal(err)
				}
				q := astral.Launch(query.New(manager, node, op.name, op.args))
				if tc.origin != "" {
					q.Extra.Set("origin", tc.origin)
				}
				out, outWriter := io.Pipe()
				in, err := routed.RouteQuery(astral.NewContext(nil), q, outWriter)
				if err != nil {
					t.Fatalf("route: %v", err)
				}
				defer in.Close()
				defer out.Close()

				answer, err := channel.NewReceiver(out).Receive()
				if err != nil {
					t.Fatalf("receive: %v", err)
				}
				if tc.signs {
					if sig, ok := answer.(*cryptoapi.Signature); !ok || string(sig.Data) != "local" {
						t.Fatalf("answered %v; want the node key's signature", answer)
					}
					return
				}
				if refusal, ok := answer.(astral.Error); !ok || !strings.HasSuffix(refusal.Error(), cryptomod.ErrForeignKey.Error()) {
					t.Fatalf("answered %v; want %v", answer, cryptomod.ErrForeignKey)
				}
			})
		}
	}
}
