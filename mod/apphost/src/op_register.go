package apphost

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/api/user"
	vfsapi "github.com/astralp2p/astral-go/api/vfs"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/lib/routing"
	"github.com/astralp2p/astrald/mod/apphost"
	"github.com/astralp2p/astrald/mod/log/views"
	secp256k1sig "github.com/astralp2p/astrald/mod/secp256k1"
	usermod "github.com/astralp2p/astrald/mod/user"
)

const RegisterDuration = 10 * 365 * 24 * time.Hour

// The caps on the open registration requests this node files (held decision
// S6, proposed defaults): per web origin and app name, and in all.
const (
	maxOpenPerName  = 4
	maxOpenPerFiler = 64
)

// minNonceLength is the length of the shortest nonce apphost.register takes:
// the length of the nonce astral-go's rand.Text() draws. astral-py sends 32
// hex digits.
//
// why a floor: every member reads the RegistrantHash of a request, so a short
// nonce is guessed offline, and its guesser re-attaches and takes the token.
// note: the rule is a nonce of 128 random bits; the floor is all the node
// checks.
const minNonceLength = 26

// The refusals of apphost.register that name their reason to the caller. Each
// wraps ErrRegistrationDeclined, so a client that matches it still does.
var (
	errUnclaimed = fmt.Errorf("%w: this node is unclaimed and register_self_approve is off", apphost.ErrRegistrationDeclined)
	errNameCap   = fmt.Errorf("%w: %v requests of this name and origin are open", apphost.ErrRegistrationDeclined, maxOpenPerName)
	errFilerCap  = fmt.Errorf("%w: %v registration requests of this node are open", apphost.ErrRegistrationDeclined, maxOpenPerFiler)
)

// errShortNonce refuses a nonce shorter than minNonceLength.
var errShortNonce = fmt.Errorf("nonce shorter than %v characters", minNonceLength)

// errForeignResult refuses the result of a registration that is no hosted_app
// contract from this node to an app whose key this node holds.
var errForeignResult = errors.New("the registration result names no app of this node")

type opRegisterArgs struct {
	In    string
	Out   string
	Nonce string
}

// OpRegister registers an app on this node: it files an
// RegisterIdentityRequest that this node signs, waits for the result of
// the request, the hosted_app contract from this node to the app that the
// MintApp reactor signs once an approver auth allows approves, and answers an
// access token of the app.
//
// The op reads one mod.apphost.register_request after accept. Its Name and the
// caller's web origin are display fields of the request for the approver, and
// the node verifies neither. Its Vfs and Evaluator, both on when omitted, are
// asks of the request: a VFS of the app, and the app as the evaluator of that
// VFS. The request asks for no permits: the app gets its hosted_app contract
// from this node alone, and asks for others with apphost.request_contract.
//
// The optional nonce argument binds the call to its request, which holds the
// SHA-256 of the nonce. A later call that presents the same nonce while the
// request is open re-attaches to it and receives a token of the same app. A
// nonce shorter than minNonceLength is refused with errShortNonce before the
// op reads the request. A call without a nonce, or with another one, files a
// request of its own, and is declined while maxOpenPerName requests of its
// origin and name, or maxOpenPerFiler requests in all, that this node filed
// are open.
//
// On a node no user has claimed, the op files no request: it mints the app
// once auth lets this node approve a registration that names no request, and
// declines the call otherwise (held decision S2). The claim adds the app's
// contract to SwarmState.
//
// why: no named action guards this op; an Approval of the request that auth
// allows decides the registration (decided 2026-12-08).
func (mod *Module) OpRegister(ctx *astral.Context, query *routing.IncomingQuery, args opRegisterArgs) (err error) {
	// why: read the registering web origin before accepting - EnRouteQueryExtras
	// only resolves while the query is en route, and Accept removes that entry.
	extras := mod.EnRouteQueryExtras(query.Nonce())
	origin, _ := extras[apphost.ExtraOriginWeb].(string)

	// why accept before waiting: an approval may wait on a person, and a query
	// still en route is bounded by the router's timeout.
	conn := query.AcceptRaw()
	ch := channel.New(conn, channel.WithFormats(args.In, args.Out))
	defer ch.Close()

	// why: identities minted over a link are indistinguishable from local apps.
	if query.Origin() == astral.OriginNetwork {
		return ch.Send(astral.NewErrOriginNotAllowed(query.Origin()))
	}
	if args.Nonce != "" && len(args.Nonce) < minNonceLength {
		return ch.Send(astral.Err(errShortNonce))
	}

	req, err := receiveRegisterRequest(ch, query.QueryString())
	if err != nil {
		return ch.Send(astral.Err(err))
	}

	// why: an op runs on a context detached from the requester's, and only the
	// conn tells a waiting registration that nobody waits for its answer.
	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	filed, app, err := mod.awaitApp(waitCtx, req, origin, args.Nonce)
	switch {
	case errors.Is(err, apphost.ErrRegistrationDeclined):
		mod.log.Logv(1, "registration refused: %v", err)
		return ch.Send(astral.Err(err))
	case errors.Is(err, usermod.ErrRequestExpired):
		mod.log.Logv(1, "registration refused: %v", err)
		return ch.Send(apphost.ErrRegistrationDeclined)
	case err != nil:
		return ch.Send(astral.Err(err))
	}

	token, err := mod.issueToken(app)
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if err = mod.provisionAppVFS(filed, app); err != nil {
		return ch.Send(astral.Err(err))
	}
	return ch.Send(token)
}

// awaitApp waits for the result of the registration request of req: the open
// request this node filed for nonce, or a new one. It returns the request and
// the app its result names. An unclaimed node files no request
// (selfApprovedApp).
//
// note: a Decline does not end the wait; the request's Timeout does.
func (mod *Module) awaitApp(ctx *astral.Context, req *apphostapi.RegisterRequest, origin, nonce string) (*apphostapi.RegisterIdentityRequest, *astral.Identity, error) {
	if mod.unclaimed() {
		return mod.selfApprovedApp(ctx, req)
	}
	filed, id, err := mod.registrationRequest(ctx, req, origin, registrantHash(nonce))
	if err != nil {
		return nil, nil, err
	}

	res, err := mod.User.SwarmAwait(ctx, id, nil)
	if err != nil {
		return nil, nil, err
	}
	mod.awaitMint()
	sc, ok := res.(*auth.SignedContract)
	if !ok || sc.IsNil() {
		return nil, nil, astral.NewErrUnexpectedObject(res)
	}
	// why: any two parties can sign a contract that names the request, and a
	// token of an app whose key this node does not hold authenticates as an
	// identity this node cannot act for.
	if !apphost.IsHostedAppContract(sc.Contract) || !sc.Issuer.IsEqual(mod.node.Identity()) || !mod.holdsKey(sc.Subject) {
		return nil, nil, errForeignResult
	}
	return filed.RegisterIdentityRequest, sc.Subject, nil
}

// unclaimed reports whether no user has claimed this node, or the node runs
// without the user module: its SwarmState admits no request.
func (mod *Module) unclaimed() bool {
	return mod.User == nil || mod.User.Identity() == nil
}

// selfApprovedApp mints the app of req with no request once auth lets this
// node approve a registration that names none, which the host clause allows
// on an unclaimed node while register_self_approve is on. It returns the asks
// of req, as the request would hold them, and the app.
//
// why auth and not the switch: the host clause is the one reader of
// register_self_approve.
func (mod *Module) selfApprovedApp(ctx *astral.Context, req *apphostapi.RegisterRequest) (*apphostapi.RegisterIdentityRequest, *astral.Identity, error) {
	approve := &apphostapi.ApproveAppRegistrationAction{Action: auth.NewAction(mod.node.Identity())}
	if !mod.Auth.Authorize(ctx, approve) {
		return nil, nil, errUnclaimed
	}
	hosted, err := mod.storeAppContract(ctx, secp256k1.New(), nil)
	if err != nil {
		return nil, nil, err
	}
	asks := &apphostapi.RegisterIdentityRequest{
		RequestsVFS:       astral.Bool(req.RequestsVFS()),
		RequestsEvaluator: astral.Bool(req.RequestsEvaluator()),
	}
	return asks, hosted.Subject, nil
}

// awaitMint returns once no app is being minted.
//
// why: the mint adds the result of a request to SwarmState from inside mu
// (storeAppContract), so a caller the result wakes waits for the mint to end
// before it answers.
func (mod *Module) awaitMint() {
	mod.mu.Lock()
	defer mod.mu.Unlock()
}

// registrantHash is the RegistrantHash of a request filed for nonce: its
// SHA-256, or empty for no nonce.
func registrantHash(nonce string) astral.Bytes8 {
	if nonce == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(nonce))
	return sum[:]
}

// registrationRequest returns the open registration request this node filed
// whose RegistrantHash is hash, or files one for req with origin and hash
// while no cap refuses it, and the entry ID of the request. An empty hash
// matches no request.
//
// why mu: two calls with one nonce would each find no request and file one,
// and two calls under a cap would each count the open requests without the
// other's.
// why no registry of waiting callers: the hash in the request is the binding,
// and it survives a restart.
func (mod *Module) registrationRequest(ctx *astral.Context, req *apphostapi.RegisterRequest, origin string, hash astral.Bytes8) (*apphostapi.SignedRegisterIdentityRequest, *astral.ObjectID, error) {
	mod.mu.Lock()
	defer mod.mu.Unlock()

	open, id, err := mod.openRegistration(ctx, hash)
	if err != nil || open != nil {
		return open, id, err
	}
	if err = mod.refuseOverCap(ctx, origin, req.Name); err != nil {
		return nil, nil, err
	}
	return mod.fileRegistration(ctx, req, origin, hash)
}

// refuseOverCap returns errNameCap when maxOpenPerName registration requests
// of origin and name that this node filed are open, and errFilerCap when
// maxOpenPerFiler of them are open in all.
//
// why two caps: this node files every request and apphost.register is
// tokenless, so a cap by filer alone lets one local caller block every other
// app until its requests time out (held decision S6).
func (mod *Module) refuseOverCap(ctx *astral.Context, origin string, name astral.String8) error {
	ofName, all, err := mod.countOpen(ctx, origin, name)
	switch {
	case err != nil:
		return err
	case ofName >= maxOpenPerName:
		return errNameCap
	case all >= maxOpenPerFiler:
		return errFilerCap
	}
	return nil
}

// countOpen returns the number of open registration requests this node filed:
// those of origin and name, and all of them. A request is open until its
// Timeout passes or the set holds its result.
//
// why open only: the set keeps every request (D9), so a cap on all of them
// would refuse registrations for good.
func (mod *Module) countOpen(ctx *astral.Context, origin string, name astral.String8) (ofName, all int, err error) {
	self, now := mod.node.Identity(), time.Now()
	open, done := map[astral.ObjectID]bool{}, map[astral.ObjectID]bool{}
	err = mod.User.SwarmEach(ctx, func(id *astral.ObjectID, obj astral.Object) bool {
		switch e := obj.(type) {
		case *apphostapi.SignedRegisterIdentityRequest:
			if !e.IsNil() && e.FiledBy.IsEqual(self) && now.Before(e.Timeout.Time()) {
				open[*id] = string(e.Origin) == origin && e.Name == name
			}
		case *auth.SignedContract:
			// why the issuer: this node issues the hosted_app contract that
			// ends its registration.
			if !e.IsNil() && e.RequestID != nil && e.Issuer.IsEqual(self) {
				done[*e.RequestID] = true
			}
		}
		return true
	})
	for id, same := range open {
		if done[id] {
			continue
		}
		all++
		if same {
			ofName++
		}
	}
	return ofName, all, err
}

// openRegistration returns the registration request this node filed whose
// RegistrantHash is hash and whose Timeout has not passed, and its entry ID,
// or nil. An empty hash matches no request.
func (mod *Module) openRegistration(ctx *astral.Context, hash astral.Bytes8) (open *apphostapi.SignedRegisterIdentityRequest, openID *astral.ObjectID, err error) {
	if len(hash) == 0 {
		return nil, nil, nil
	}
	self, now := mod.node.Identity(), time.Now()
	err = mod.User.SwarmEach(ctx, func(id *astral.ObjectID, obj astral.Object) bool {
		r, ok := obj.(*apphostapi.SignedRegisterIdentityRequest)
		if ok && !r.IsNil() && r.FiledBy.IsEqual(self) && now.Before(r.Timeout.Time()) && bytes.Equal(r.RegistrantHash, hash) {
			open, openID = r, id
		}
		return open == nil
	})
	return open, openID, err
}

// fileRegistration signs, as this node, the registration request of req with
// origin and hash, adds it to SwarmState, and returns it and its entry ID.
func (mod *Module) fileRegistration(ctx *astral.Context, req *apphostapi.RegisterRequest, origin string, hash astral.Bytes8) (*apphostapi.SignedRegisterIdentityRequest, *astral.ObjectID, error) {
	self, now := mod.node.Identity(), astral.Now()
	body := &apphostapi.RegisterIdentityRequest{
		FiledBy:           self,
		Name:              req.Name,
		Origin:            astral.String8(origin),
		RegistrantHash:    hash,
		RequestsVFS:       astral.Bool(req.RequestsVFS()),
		RequestsEvaluator: astral.Bool(req.RequestsEvaluator()),
		FiledAt:           now,
		Timeout:           user.RequestDeadline(now),
	}
	sig, err := mod.Crypto.Sign(ctx, secp256k1.FromIdentity(self), body)
	if err != nil {
		return nil, nil, fmt.Errorf("sign the registration request: %w", err)
	}

	signed := &apphostapi.SignedRegisterIdentityRequest{RegisterIdentityRequest: body, FiledBySig: sig}
	id, err := mod.User.SwarmAdd(ctx, signed)
	if err != nil {
		return nil, nil, fmt.Errorf("file the registration request: %w", err)
	}
	return signed, id, nil
}

// provisionApp creates an App identity with no registration request: a key
// pair, a signed hosted_app contract, a node→app contract of permits, and an
// access token.
//
// A write failure returns the error rather than a token, because a token for
// an identity holding less than it was given is a registration the app cannot
// detect went wrong.
func (mod *Module) provisionApp(ctx *astral.Context, permits []*auth.Permit) (*apphostapi.AccessToken, error) {
	// why: every app receives the hosted_app contract; the contract is part
	// of registration (decided 2026-11-06).
	hosted, err := mod.storeAppContract(ctx, secp256k1.New(), nil)
	if err != nil {
		return nil, err
	}
	if err = mod.writeAppAuthority(ctx, hosted.Subject, permits); err != nil {
		return nil, err
	}
	return mod.issueToken(hosted.Subject)
}

// issueToken returns an access token of app.
//
// note: a call that re-attaches to a request with a result issues another
// token of the same app.
func (mod *Module) issueToken(app *astral.Identity) (*apphostapi.AccessToken, error) {
	token, err := mod.CreateAccessToken(app, astral.Duration(RegisterDuration))
	if err != nil {
		return nil, err
	}

	tv := views.NewTimeView(&token.ExpiresAt)
	tv.Layout = views.LongTimeLayout

	mod.log.Logv(1, "registered guest %v until %v", token.Identity, tv)
	return token, nil
}

// storeAppContract signs the hosted_app contract from this node to the
// identity of key as both parties, with requestID as its RequestID: the node
// key as the issuer, key in memory as the subject. It stores and indexes key,
// then indexes and stores the contract, adds it to SwarmState (addToSwarm),
// and returns the signed contract.
// note: a sibling learns the contract through the swarm state; the
// host_relays reactor adds a contract this add missed.
// why the key before the contract: an indexed contract becomes the result of
// requestID in the swarm state (addToSwarm, or host_relays at the next start),
// and a result whose key is lost is never minted again. A failed index leaves an unused key and no result, and the next pass
// mints a fresh app. This reverses the order 81b510b0 chose (D71); see
// https://wiki.satforge.dev/doc/apphost-a-reactor-minted-app-can-be-visible-before-its-key-is-held-23SYkEFfkb
func (mod *Module) storeAppContract(ctx *astral.Context, key *crypto.PrivateKey, requestID *astral.ObjectID) (*auth.SignedContract, error) {
	contract := apphost.NewHostedAppContract(mod.node.Identity(), secp256k1.Identity(secp256k1.PublicKey(key)), RegisterDuration)
	contract.RequestID = requestID

	var err error
	signed := &auth.SignedContract{Contract: contract}
	if _, err = mod.Auth.SignIssuer(ctx, signed); err != nil {
		return nil, err
	}
	if signed.SubjectSig, err = secp256k1sig.SignASN1(key, contract.SignableHash()); err != nil {
		return nil, err
	}
	if _, err = mod.Objects.Store(ctx, mod.Objects.WriteDefault(), key); err != nil {
		return nil, err
	}
	if err = mod.Crypto.AddToIndex(key); err != nil {
		return nil, err
	}
	if err = mod.Auth.IndexContract(ctx, signed); err != nil {
		return nil, err
	}
	if _, err = mod.Objects.Store(ctx, mod.Objects.WriteDefault(), signed); err != nil {
		return nil, err
	}
	mod.addToSwarm(ctx, signed)
	return signed, nil
}

// addToSwarm adds signed, a hosted_app contract this node issued, to
// SwarmState while this node is a member of its swarm, and does nothing
// otherwise. A refused add is logged and fails nothing.
//
// why: a sibling routes to the app through this contract, and the contract
// reaches the sibling only through SwarmState (operator, 2026-12-14).
// why only a member: the contract rests on this node as a member, so an add
// before the claim's Membership is in the set answers NotYet; host_relays
// adds it once this node is a member.
// why a refusal fails nothing: the contract is indexed and stored, and
// host_relays adds a contract the view lacks at the next start.
func (mod *Module) addToSwarm(ctx *astral.Context, signed *auth.SignedContract) {
	if mod.unclaimed() || !mod.User.IsSwarmMember(mod.node.Identity()) {
		return
	}
	if _, err := mod.User.SwarmAdd(ctx, signed); err != nil {
		mod.log.Error("add the hosted_app contract of %v to the swarm state: %v", signed.Subject, err)
	}
}

// writeAppAuthority signs permits as one node→app contract of guestID, and
// signs none for an empty list.
//
// why the contract expires with the registration: an identity's authority
// ages with the token that reaches it.
func (mod *Module) writeAppAuthority(ctx *astral.Context, guestID *astral.Identity, permits []*auth.Permit) error {
	if len(permits) == 0 {
		return nil
	}
	return mod.storePermitContract(ctx, guestID, permits, time.Now().UTC().Add(RegisterDuration))
}

// storePermitContract signs, indexes and stores a node→app contract carrying
// permits, so the app's authority for those actions chains back through the
// node.
func (mod *Module) storePermitContract(ctx *astral.Context, guestID *astral.Identity, permits []*auth.Permit, expiresAt time.Time) error {
	signed := &auth.SignedContract{Contract: &auth.Contract{
		Issuer:    mod.node.Identity(),
		Subject:   guestID,
		Permits:   permits,
		ExpiresAt: astral.Time(expiresAt),
	}}

	if err := mod.Auth.SignContract(ctx, signed); err != nil {
		return err
	}
	if err := mod.Auth.IndexContract(ctx, signed); err != nil {
		return err
	}
	_, err := mod.Objects.Store(ctx, mod.Objects.WriteDefault(), signed)
	return err
}

// receiveRegisterRequest refuses a removed argument in queryString and reads
// one mod.apphost.register_request from ch.
func receiveRegisterRequest(ch *channel.Channel, queryString string) (*apphostapi.RegisterRequest, error) {
	if err := refuseRemovedArgs(queryString, "name", "grant_permits", "contract_permits"); err != nil {
		return nil, err
	}

	var req *apphostapi.RegisterRequest
	if err := ch.Switch(channel.Expect(&req), channel.FailOnEOF()); err != nil {
		return nil, err
	}
	return req, nil
}

// provisionAppVFS creates the VFS of a new app when the request r asks for
// one, and names the app the evaluator of it when r asks for that too.
//
// why here: sys.register_manager shares provisionApp through ProvisionApp,
// and the manager app gets no VFS (decided 2026-11-12).
// why a direct call: the VFS belongs to the identity just made, and the
// call is not an authorized query (VFS 6, section 11).
// why the request and not the call: the approver approved the asks of the
// request, and a call that re-attaches may ask for others.
// why no rollback: a failure after this step leaves an empty VFS, and a
// repeated registration is harmless because creating a VFS that exists
// succeeds.
// note: removing an app must remove its VFS; astrald has no way to remove
// an app yet.
func (mod *Module) provisionAppVFS(r *apphostapi.RegisterIdentityRequest, app *astral.Identity) error {
	if !r.RequestsVFS {
		return nil
	}
	if err := mod.VFS.CreateVFS(app); err != nil {
		return err
	}
	if !r.RequestsEvaluator {
		return nil
	}

	return mod.VFS.SetEvaluator(app, appEvaluatorEndpoint(app))
}

// appEvaluatorEndpoint is the endpoint at which an app evaluates access to
// its own VFS: astral://<app identity>:vfs.authorize.
func appEvaluatorEndpoint(app *astral.Identity) string {
	return "astral://" + app.String() + ":" + vfsapi.MethodAuthorize
}
