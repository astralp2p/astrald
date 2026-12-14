// Command driver claims a node for a User whose key only this process holds,
// through the manager's crypto.register_signer binding and user.bootstrap in
// key mode, has the User sign through the binding, and probes its rules.
//
//	driver <session.json>   prints facts as JSON
package main

import (
	"bytes"
	stdecdsa "crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	apphostcli "github.com/astralp2p/astral-go/api/apphost/client"
	"github.com/astralp2p/astral-go/api/auth"
	authcli "github.com/astralp2p/astral-go/api/auth/client"
	"github.com/astralp2p/astral-go/api/crypto"
	cryptocli "github.com/astralp2p/astral-go/api/crypto/client"
	"github.com/astralp2p/astral-go/api/secp256k1"
	sysapi "github.com/astralp2p/astral-go/api/sys"
	syscli "github.com/astralp2p/astral-go/api/sys/client"
	userapi "github.com/astralp2p/astral-go/api/user"
	usercli "github.com/astralp2p/astral-go/api/user/client"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/apphost"
	"github.com/astralp2p/astral-go/lib/astrald"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astrald/tests/e2e/internal/provider"
	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/ecdsa"
)

const (
	declineText = "decline this"
	forgeText   = "forge this"
	declined    = "declined on the device"
	waitFor     = 15 * time.Second
)

var registerSigner = &auth.Permit{Action: astral.String8(auth.RegisterSignerAction{}.ObjectType())}

type node struct {
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
	Identity string `json:"identity"`
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: driver <session.json>")
		os.Exit(2)
	}

	facts := map[string]bool{}
	user, err := run(os.Args[1], facts)

	out, _ := json.Marshal(map[string]any{"signer_app": facts, "signer_app_user": user})
	fmt.Println(string(out))

	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

func connect(ep, token string) *astrald.Client { return astrald.New(apphost.NewRouter(ep, token)) }

// recordingSigner signs with a key the node never sees and records every request.
type recordingSigner struct {
	key    *crypto.PrivateKey
	forger *crypto.PrivateKey

	mu     sync.Mutex
	texts  []string
	hashes [][]byte
}

func (s *recordingSigner) SignText(_ *astral.Context, req *crypto.SignTextRequest) (*crypto.Signature, error) {
	text := string(req.Text)

	s.mu.Lock()
	s.texts = append(s.texts, text)
	s.mu.Unlock()

	switch text {
	case declineText:
		return nil, errors.New(declined)
	case forgeText:
		return signBIP137(s.forger, text), nil
	}
	return signBIP137(s.key, text), nil
}

// SignHash signs in asn1, the scheme a hardware wallet uses for a raw digest.
func (s *recordingSigner) SignHash(_ *astral.Context, req *crypto.SignHashRequest) (*crypto.Signature, error) {
	s.mu.Lock()
	s.hashes = append(s.hashes, append([]byte(nil), req.Hash...))
	s.mu.Unlock()

	private, _ := btcec.PrivKeyFromBytes(s.key.Key)
	data, err := stdecdsa.SignASN1(rand.Reader, private.ToECDSA(), req.Hash)
	if err != nil {
		return nil, err
	}
	return &crypto.Signature{Scheme: crypto.SchemeASN1, Data: data}, nil
}

func (s *recordingSigner) seenHashes() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.hashes...)
}

func (s *recordingSigner) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.texts...)
}

// signBIP137 is a software stand-in for what a hardware wallet produces.
func signBIP137(key *crypto.PrivateKey, text string) *crypto.Signature {
	private, _ := btcec.PrivKeyFromBytes(key.Key)

	var buf bytes.Buffer
	for _, s := range []string{"Bitcoin Signed Message:\n", text} {
		buf.WriteByte(byte(len(s)))
		buf.WriteString(s)
	}
	first := sha256.Sum256(buf.Bytes())
	second := sha256.Sum256(first[:])

	return &crypto.Signature{Scheme: crypto.SchemeBIP137, Data: ecdsa.SignCompact(private, second[:], true)}
}

// claim opens a binding by hand and returns what the node answered, because the
// client retries a claimed key for 30 seconds and these probes want the refusal.
func claim(ctx *astral.Context, client *astrald.Client, set *crypto.SignerKeys) string {
	ch, err := client.QueryChannel(ctx, crypto.MethodRegisterSigner, nil)
	if err != nil {
		return err.Error()
	}
	defer ch.Close()

	if err = ch.Send(set); err != nil {
		return err.Error()
	}

	obj, err := ch.Receive()
	switch {
	case err != nil:
		return err.Error()
	case obj.ObjectType() == (astral.Ack{}).ObjectType():
		return "ack"
	}
	if refusal, ok := obj.(error); ok {
		return refusal.Error()
	}
	return obj.ObjectType()
}

type world struct {
	ctx        *astral.Context
	endpoint   string
	apps       *apphostcli.Client
	answerer   *astrald.Client // the User's power on signer1
	userKey    *crypto.PublicKey
	nodeKey    *crypto.PublicKey
	signer     *recordingSigner
	signerApp  *astrald.Client
	userCrypto *cryptocli.Client
}

// appClient registers one app, which asks its host for permits and gets them
// from the User, and returns its session and identity.
func (w *world) appClient(permits ...*auth.Permit) (*astrald.Client, *astral.Identity, error) {
	token, err := w.apps.Register(w.ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("register: %w", err)
	}
	client := connect(w.endpoint, string(token.Token))
	if len(permits) > 0 {
		if err = provider.RequestPermits(w.ctx, client, w.answerer, permits...); err != nil {
			return nil, nil, err
		}
	}
	return client, token.Identity, nil
}

func (w *world) bindUserKey() (*cryptocli.SignerBinding, error) {
	keys := []*crypto.SignerKey{{Key: w.userKey, Scheme: crypto.SchemeBIP137}}
	return cryptocli.New(nil, w.signerApp).RegisterSigner(w.ctx, keys, w.signer)
}

func run(path string, facts map[string]bool) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var s struct {
		Nodes map[string]node `json:"nodes"`
	}
	if err = json.Unmarshal(raw, &s); err != nil {
		return "", err
	}
	n := s.Nodes["signer1"]
	ctx := astral.NewContext(nil)
	admin := connect(n.Endpoint, n.Token)

	nodeID, err := astral.ParseIdentity(n.Identity)
	if err != nil {
		return "", err
	}

	userPrivate := secp256k1.New()
	w := &world{
		ctx:      ctx,
		endpoint: n.Endpoint,
		apps:     apphostcli.New(nil, admin),
		userKey:  secp256k1.PublicKey(userPrivate),
		nodeKey:  secp256k1.FromIdentity(nodeID),
		signer:   &recordingSigner{key: userPrivate, forger: secp256k1.New()},
	}
	userID := secp256k1.Identity(w.userKey)

	// why the manager: on an unclaimed node only the manager holds
	// mod.auth.register_signer_action (AuthorizeRegisterSigner in mod/sys).
	manager, err := syscli.New(nil, admin).RegisterManager(ctx, &sysapi.RegisterManagerRequest{Name: "signer"})
	if err != nil {
		return userID.String(), fmt.Errorf("register manager: %w", err)
	}
	w.signerApp = connect(n.Endpoint, string(manager.Token))

	binding, err := w.bindUserKey()
	if err != nil {
		return userID.String(), fmt.Errorf("bind: %w", err)
	}
	facts["bound"] = true

	token, err := claimNode(w, admin, userID, facts)
	if err != nil {
		return userID.String(), err
	}
	w.answerer = connect(n.Endpoint, token)
	w.userCrypto = cryptocli.New(nil, w.answerer)

	if err = signAsUser(w, facts); err != nil {
		return userID.String(), err
	}

	// why a permit after the claim: the manager holds the action only while
	// the node is unclaimed, and the probes below bind again.
	if err = provider.RequestPermits(ctx, w.signerApp, w.answerer, registerSigner); err != nil {
		return userID.String(), err
	}
	if err = signHashAsUser(w, facts); err != nil {
		return userID.String(), err
	}
	if err = probeAdmission(w, facts); err != nil {
		return userID.String(), err
	}
	if err = probeLocalKey(w, facts); err != nil {
		return userID.String(), err
	}
	probeDecline(w, facts)

	if binding, err = probeForgery(w, binding, facts); err != nil {
		return userID.String(), err
	}

	return userID.String(), probeClose(w, binding, userID, w.answerer, facts)
}

// claimNode claims the node for userID as the manager with user.bootstrap in
// key mode, which the binding signs, and returns the User's token from the
// reply.
func claimNode(w *world, admin *astrald.Client, userID *astral.Identity, facts map[string]bool) (string, error) {
	result, err := bootstrapWithKey(w.ctx, w.signerApp, userID)
	if err != nil {
		return "", fmt.Errorf("bootstrap with the user key: %w", err)
	}
	facts["claim_accepted"] = result.Identity.IsEqual(userID) && result.Token != ""
	// why one text per claim contract: the claim is a Membership and one
	// management contract per userapi.ManagementActions, each signed by the User
	facts["claim_signed"] = len(w.signer.seen()) == 1+len(userapi.ManagementActions)

	info, err := usercli.New(nil, admin).Info(w.ctx)
	if err != nil {
		return "", fmt.Errorf("user info: %w", err)
	}
	c := info.Contract
	facts["claim_issuer_is_bip137"] = c != nil && c.IssuerSig != nil && c.IssuerSig.Scheme == crypto.SchemeBIP137
	facts["claim_subject_is_asn1"] = c != nil && c.SubjectSig != nil && c.SubjectSig.Scheme == crypto.SchemeASN1

	return string(result.Token), nil
}

// bootstrapWithKey calls user.bootstrap in key mode for userID as client.
//
// why a raw query: the astral-go client's Bootstrap sends no key argument.
func bootstrapWithKey(ctx *astral.Context, client *astrald.Client, userID *astral.Identity) (result *userapi.BootstrapResult, err error) {
	ch, err := client.QueryChannel(ctx, userapi.OpBootstrap, query.Args{"key": userID.String()})
	if err != nil {
		return nil, err
	}
	defer ch.Close()

	err = ch.Switch(channel.Expect(&result), channel.PassErrors, channel.WithContext(ctx))
	return result, err
}

func signAsUser(w *world, facts map[string]bool) error {
	const text = "hello from the user"

	signature, err := w.userCrypto.SignText(w.ctx, text, nil, "")
	if err != nil {
		return fmt.Errorf("sign text: %w", err)
	}

	err = w.userCrypto.VerifyTextSignature(w.ctx, text, w.userKey, signature)
	facts["text_signed_and_verified"] = err == nil

	seen := w.signer.seen()
	facts["app_saw_the_text"] = len(seen) > 0 && seen[len(seen)-1] == text

	return nil
}

// signHashAsUser binds the User key for asn1 on a second binding, has the User
// sign a hash through it, and ends that binding.
//
// why a binding of its own, closed after the hash: a live asn1 pair takes
// precedence over bip137 when the node signs an object as the User (Sign in
// mod/crypto/src/module.go), so the rest of the run signs under bip137 alone.
func signHashAsUser(w *world, facts map[string]bool) error {
	keys := []*crypto.SignerKey{{Key: w.userKey, Scheme: crypto.SchemeASN1}}
	binding, err := cryptocli.New(nil, w.signerApp).RegisterSigner(w.ctx, keys, w.signer)
	if err != nil {
		return fmt.Errorf("bind the user key for asn1: %w", err)
	}
	defer binding.Close()

	digest := sha256.Sum256([]byte("a hash for the user to sign"))
	signature, err := w.userCrypto.SignHash(w.ctx, digest[:], nil, "")
	if err != nil {
		return fmt.Errorf("sign hash: %w", err)
	}

	err = w.userCrypto.VerifyHashSignature(w.ctx, digest[:], w.userKey, signature)
	facts["hash_signed_and_verified"] = err == nil && signature.Scheme == crypto.SchemeASN1

	seen := w.signer.seenHashes()
	facts["app_saw_the_hash"] = len(seen) == 1 && bytes.Equal(seen[0], digest[:])

	return nil
}

func probeAdmission(w *world, facts map[string]bool) error {
	stranger, _, err := w.appClient()
	if err != nil {
		return err
	}
	strangerCrypto := cryptocli.New(nil, stranger)

	before := len(w.signer.seen())
	_, err = strangerCrypto.SignText(w.ctx, "not mine", w.userKey, "")
	facts["foreign_caller_refused"] = err != nil && strings.Contains(err.Error(), "another identity")
	facts["foreign_caller_never_reached_the_app"] = len(w.signer.seen()) == before

	userPair := &crypto.SignerKeys{Keys: []*crypto.SignerKey{{Key: w.userKey, Scheme: crypto.SchemeBIP137}}}
	facts["no_permit_refused"] = claim(w.ctx, stranger, userPair) == auth.ErrNotPermitted.Error()

	permitted, _, err := w.appClient(registerSigner)
	if err != nil {
		return err
	}

	nodePair := &crypto.SignerKeys{Keys: []*crypto.SignerKey{{Key: w.nodeKey, Scheme: crypto.SchemeBIP137}}}
	facts["node_key_refused"] = strings.Contains(claim(w.ctx, permitted, nodePair), "node's key")
	facts["claimed_key_refused"] = claim(w.ctx, permitted, userPair) == crypto.ErrKeyClaimed.Error()
	facts["empty_set_refused"] = strings.Contains(claim(w.ctx, permitted, &crypto.SignerKeys{}), "claims no keys")

	return nil
}

// countingSigner counts the requests that reach it, and signs none of them.
type countingSigner struct {
	mu    sync.Mutex
	count int
}

func (s *countingSigner) SignText(*astral.Context, *crypto.SignTextRequest) (*crypto.Signature, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count++
	return nil, errors.New("this app signs nothing")
}

func (s *countingSigner) SignHash(*astral.Context, *crypto.SignHashRequest) (*crypto.Signature, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count++
	return nil, errors.New("this app signs nothing")
}

// probeLocalKey has an app claim its own key, which the node generated and holds.
func probeLocalKey(w *world, facts map[string]bool) error {
	app, id, err := w.appClient(registerSigner)
	if err != nil {
		return err
	}

	counter := &countingSigner{}
	key := secp256k1.FromIdentity(id)
	binding, err := cryptocli.New(nil, app).RegisterSigner(w.ctx, []*crypto.SignerKey{{Key: key, Scheme: crypto.SchemeBIP137}}, counter)
	if err != nil {
		return fmt.Errorf("claim the app's own key: %w", err)
	}
	defer binding.Close()

	signature, err := cryptocli.New(nil, app).SignText(w.ctx, "my own key", nil, "")
	facts["local_key_signed_locally"] = err == nil && signature != nil

	counter.mu.Lock()
	defer counter.mu.Unlock()
	facts["local_key_never_reached_the_app"] = counter.count == 0

	return nil
}

func probeDecline(w *world, facts map[string]bool) {
	before := len(w.signer.seen())
	_, err := w.userCrypto.SignText(w.ctx, declineText, nil, "")
	facts["decline_reached_the_caller"] = err != nil && strings.Contains(err.Error(), declined)
	facts["decline_asked_once"] = len(w.signer.seen()) == before+1
}

func probeForgery(w *world, binding *cryptocli.SignerBinding, facts map[string]bool) (*cryptocli.SignerBinding, error) {
	_, err := w.userCrypto.SignText(w.ctx, forgeText, nil, "")
	facts["forgery_refused"] = err != nil && strings.Contains(err.Error(), "invalid signature")

	select {
	case <-binding.Done():
		facts["forgery_ended_the_binding"] = true
	case <-time.After(waitFor):
	}

	rebound, err := w.bindUserKey()
	if err != nil {
		return nil, fmt.Errorf("rebind: %w", err)
	}

	_, err = w.userCrypto.SignText(w.ctx, "after the forgery", nil, "")
	facts["rebound_after_forgery"] = err == nil

	return rebound, nil
}

// probeClose closes the binding and asks for a contract signature, which names
// the held-key error in full.
func probeClose(w *world, binding *cryptocli.SignerBinding, userID *astral.Identity, asUser *astrald.Client, facts map[string]bool) error {
	if err := binding.Close(); err != nil {
		return err
	}

	contract := &auth.Contract{
		Issuer:    userID,
		Subject:   userID,
		ExpiresAt: astral.Time(time.Now().Add(time.Hour)),
	}

	deadline := time.Now().Add(waitFor)
	for time.Now().Before(deadline) {
		_, err := authcli.New(nil, asUser).SignContract(w.ctx, contract)
		if err != nil && strings.Contains(err.Error(), "no signing scheme available") {
			facts["closed_binding_holds_nothing"] = true
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}

	return nil
}
