package apphost

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/nodes"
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

// The refusals of apphost.register that name their reason to the caller. Each
// wraps ErrRegistrationDeclined, so a client that matches it still does.
var (
	errUnclaimed = fmt.Errorf("%w: this node is unclaimed and register_self_approve is off", apphostapi.ErrRegistrationDeclined)
	errNameCap   = fmt.Errorf("%w: %v requests of this name and origin are open", apphostapi.ErrRegistrationDeclined, maxOpenPerName)
	errFilerCap  = fmt.Errorf("%w: %v registration requests of this node are open", apphostapi.ErrRegistrationDeclined, maxOpenPerFiler)
)

type opRegisterArgs struct {
	In    string
	Out   string
	Nonce string
}

// OpRegister registers an app on this node: it files an
// ApphostRegisterIdentityRequest that this node signs, waits for the result of
// the request, the app's RelayFor contract that the MintApp reactor signs once
// an approver auth allows approves, and answers an access token of the app.
//
// The op reads one mod.apphost.register_request after accept. Its Name and the
// caller's web origin are display fields of the request for the approver, and
// the node verifies neither. Its GrantPermits are signed into a node→app
// contract once the app exists, a call from a web origin may ask for none, and
// its ContractPermits are ignored. Its Vfs and Evaluator, both on when
// omitted, are asks of the request: a VFS of the app, and the app as the
// evaluator of that VFS.
//
// The optional nonce argument binds the call to its request, which holds the
// SHA-256 of the nonce. A later call that presents the same nonce while the
// request is open re-attaches to it and receives a token of the same app. A
// call without a nonce, or with another one, files a request of its own, and
// is declined while maxOpenPerName requests of its origin and name, or
// maxOpenPerFiler requests in all, that this node filed are open.
//
// On a node no user has claimed, the op files no request: it mints the app
// once auth lets this node approve a registration that names no request, and
// declines the call otherwise (held decision S2). The claim adds the app's
// contract to SwarmState.
//
// why: no named action guards this op; an Approval of the request that auth
// allows decides the registration (decided 2026-12-08).
// fixme: the node signs only the permits an approver saw. The request shows no
// GrantPermits, yet the node signs those of the call into the node→app
// contract once the request has a result, and a call that re-attaches signs
// its own. The gap closes when GrantPermits leave the register request; until
// then a call from a web origin may ask for none (validateGrantPermits).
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

	req, err := receiveRegisterRequest(ch, query.QueryString())
	if err != nil {
		return ch.Send(astral.Err(err))
	}
	if err = validateGrantPermits(origin, req.GrantPermits); err != nil {
		mod.log.Logv(1, "registration refused: %v", err)
		return ch.Send(apphostapi.ErrRegistrationDeclined)
	}

	// why: an op runs on a context detached from the requester's, and only the
	// conn tells a waiting registration that nobody waits for its answer.
	waitCtx, stop := routing.UntilDisconnect(ctx, conn)
	defer stop()

	filed, app, err := mod.awaitApp(waitCtx, req, origin, args.Nonce)
	switch {
	case errors.Is(err, apphostapi.ErrRegistrationDeclined):
		mod.log.Logv(1, "registration refused: %v", err)
		return ch.Send(astral.Err(err))
	case errors.Is(err, usermod.ErrRequestExpired):
		mod.log.Logv(1, "registration refused: %v", err)
		return ch.Send(apphostapi.ErrRegistrationDeclined)
	case err != nil:
		return ch.Send(astral.Err(err))
	}

	token, err := mod.issueApp(ctx, app, withHostingPermits(req.GrantPermits), nil)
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
func (mod *Module) awaitApp(ctx *astral.Context, req *apphostapi.RegisterRequest, origin, nonce string) (*user.ApphostRegisterIdentityRequest, *astral.Identity, error) {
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
	return filed.ApphostRegisterIdentityRequest, sc.Issuer, nil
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
func (mod *Module) selfApprovedApp(ctx *astral.Context, req *apphostapi.RegisterRequest) (*user.ApphostRegisterIdentityRequest, *astral.Identity, error) {
	approve := &user.ApproveAppRegistrationAction{Action: auth.NewAction(mod.node.Identity())}
	if !mod.Auth.Authorize(ctx, approve) {
		return nil, nil, errUnclaimed
	}
	relay, err := mod.storeAppContract(ctx, secp256k1.New(), nil)
	if err != nil {
		return nil, nil, err
	}
	asks := &user.ApphostRegisterIdentityRequest{
		RequestsVFS:       astral.Bool(req.RequestsVFS()),
		RequestsEvaluator: astral.Bool(req.RequestsEvaluator()),
	}
	return asks, relay.Issuer, nil
}

// awaitMint returns once no app is being minted.
//
// why: the result of a request is in SwarmState before its app's key is held
// (mint), and issueApp signs a contract as the app.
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
func (mod *Module) registrationRequest(ctx *astral.Context, req *apphostapi.RegisterRequest, origin string, hash astral.Bytes8) (*user.SignedApphostRegisterIdentityRequest, *astral.ObjectID, error) {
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
		case *user.SignedApphostRegisterIdentityRequest:
			if !e.IsNil() && e.FiledBy.IsEqual(self) && now.Before(e.Timeout.Time()) {
				open[*id] = string(e.Origin) == origin && e.Name == name
			}
		case *auth.SignedContract:
			if !e.IsNil() && e.RequestID != nil && e.Subject.IsEqual(self) {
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
func (mod *Module) openRegistration(ctx *astral.Context, hash astral.Bytes8) (open *user.SignedApphostRegisterIdentityRequest, openID *astral.ObjectID, err error) {
	if len(hash) == 0 {
		return nil, nil, nil
	}
	self, now := mod.node.Identity(), time.Now()
	err = mod.User.SwarmEach(ctx, func(id *astral.ObjectID, obj astral.Object) bool {
		r, ok := obj.(*user.SignedApphostRegisterIdentityRequest)
		if ok && !r.IsNil() && r.FiledBy.IsEqual(self) && now.Before(r.Timeout.Time()) && bytes.Equal(r.RegistrantHash, hash) {
			open, openID = r, id
		}
		return open == nil
	})
	return open, openID, err
}

// fileRegistration signs, as this node, the registration request of req with
// origin and hash, adds it to SwarmState, and returns it and its entry ID.
func (mod *Module) fileRegistration(ctx *astral.Context, req *apphostapi.RegisterRequest, origin string, hash astral.Bytes8) (*user.SignedApphostRegisterIdentityRequest, *astral.ObjectID, error) {
	self, now := mod.node.Identity(), astral.Now()
	body := &user.ApphostRegisterIdentityRequest{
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

	signed := &user.SignedApphostRegisterIdentityRequest{ApphostRegisterIdentityRequest: body, FiledBySig: sig}
	id, err := mod.User.SwarmAdd(ctx, signed)
	if err != nil {
		return nil, nil, fmt.Errorf("file the registration request: %w", err)
	}
	return signed, id, nil
}

// validateGrantPermits returns the first reason the node cannot sign the grant
// permits asked of an apphost.register into the node→app contract: any permit
// asked from a web origin, or a permit for mod.auth.sudo_action or
// mod.nodes.relay_for_action. The hosting permits are signed regardless.
//
// why a web origin asks for none: any page the browser loads reaches the
// loopback WebSocket, and the approver does not see the grant permits (fixme
// on OpRegister).
// why sudo_action: the node signs every permit of the contract as issuer, and
// a node-signed mod.auth.sudo_action lets the app act and sign as the node
// (decided 2026-11-06).
// why relay_for_action: the node→app contract names the app as subject, which
// is no swarm member, so the relay admission rule refuses to index it
// (astral-docs topics/app-routing.md, Reach); refusing here writes nothing.
// why not in provisionApp: sys.register_manager shares it through ProvisionApp,
// and the manager may hold any permit it asks for.
func validateGrantPermits(origin string, asked []*auth.Permit) error {
	if origin != "" && len(asked) > 0 {
		return fmt.Errorf("register request: web origin %v asks for grant permits", origin)
	}
	refused := []string{auth.SudoAction{}.ObjectType(), nodes.RelayForAction{}.ObjectType()}
	for _, p := range asked {
		if p != nil && slices.Contains(refused, string(p.Action)) {
			return fmt.Errorf("register request: a grant permit names %v", p.Action)
		}
	}
	return nil
}

// provisionApp creates an App identity with no registration request: a key
// pair, a signed app contract, and the node→app contract and the token of
// issueApp.
func (mod *Module) provisionApp(ctx *astral.Context, grantPermits, contractPermits []*auth.Permit) (*apphostapi.AccessToken, error) {
	// why: every app receives the relay contract; the contract is part of
	// registration (decided 2026-11-06).
	relay, err := mod.storeAppContract(ctx, secp256k1.New(), nil)
	if err != nil {
		return nil, err
	}
	return mod.issueApp(ctx, relay.Issuer, grantPermits, contractPermits)
}

// issueApp signs the grant and contract permits into one node→app contract of
// app, and returns an access token of app.
//
// A write failure returns the error rather than a token, because a token for
// an identity holding less than it was given is a registration the app cannot
// detect went wrong.
// note: a call that re-attaches to a request with a result issues another
// token and another node→app contract of the same app.
func (mod *Module) issueApp(ctx *astral.Context, app *astral.Identity, grantPermits, contractPermits []*auth.Permit) (*apphostapi.AccessToken, error) {
	if err := mod.writeAppAuthority(ctx, app, grantPermits, contractPermits); err != nil {
		return nil, err
	}

	token, err := mod.CreateAccessToken(app, astral.Duration(RegisterDuration))
	if err != nil {
		return nil, err
	}

	tv := views.NewTimeView(&token.ExpiresAt)
	tv.Layout = views.LongTimeLayout

	mod.log.Logv(1, "registered guest %v until %v", token.Identity, tv)
	return token, nil
}

// storeAppContract signs the relay contract between the identity of key and
// the node as both parties, with requestID as its RequestID, indexes it, and
// stores it and key. It returns the signed contract.
// note: a sibling learns the contract through the swarm state (user.onContractIndexed).
// why the contract before the key: a failed index leaves no key behind.
// fixme: the contract is visible before its key is held. Indexing adds it to
// the swarm state, where it is the result of requestID, so a crash or a write
// error before the key is stored and indexed leaves an app whose key this
// node does not hold.
func (mod *Module) storeAppContract(ctx *astral.Context, key *crypto.PrivateKey, requestID *astral.ObjectID) (*auth.SignedContract, error) {
	contract, err := apphost.NewAppContract(secp256k1.Identity(secp256k1.PublicKey(key)), mod.node.Identity(), RegisterDuration)
	if err != nil {
		return nil, err
	}
	contract.RequestID = requestID

	signed := &auth.SignedContract{Contract: contract}
	if signed.IssuerSig, err = secp256k1sig.SignASN1(key, contract.SignableHash()); err != nil {
		return nil, err
	}
	if _, err = mod.Auth.SignSubject(ctx, signed); err != nil {
		return nil, err
	}
	if err = mod.Auth.IndexContract(ctx, signed); err != nil {
		return nil, err
	}
	if _, err = mod.Objects.Store(ctx, mod.Objects.WriteDefault(), key); err != nil {
		return nil, err
	}
	if err = mod.Crypto.AddToIndex(key); err != nil {
		return nil, err
	}
	if _, err = mod.Objects.Store(ctx, mod.Objects.WriteDefault(), signed); err != nil {
		return nil, err
	}
	return signed, nil
}

// writeAppAuthority signs the grant and contract permits as one node→app
// contract of guestID.
//
// why the grant permits go into the contract: the node keeps no node-local
// grants; an app's permits come from its contract chain.
// why the contract expires with the registration: an identity's authority
// ages with the token that reaches it.
func (mod *Module) writeAppAuthority(ctx *astral.Context, guestID *astral.Identity, grantPermits, contractPermits []*auth.Permit) error {
	permits := slices.Concat(undelegable(grantPermits), contractPermits)
	if len(permits) == 0 {
		return nil
	}
	return mod.storePermitContract(ctx, guestID, permits, time.Now().UTC().Add(RegisterDuration))
}

// undelegable returns a copy of each permit with Delegation zero.
//
// why: a grant permit asks for authority the app holds and does not pass on,
// so the contract carries it without the hop count the request wrote.
func undelegable(permits []*auth.Permit) []*auth.Permit {
	out := make([]*auth.Permit, 0, len(permits))
	for _, permit := range permits {
		if permit == nil {
			continue
		}
		p := *permit
		p.Delegation = 0
		out = append(out, &p)
	}
	return out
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
// one mod.apphost.register_request from ch. A request with an invalid permit
// is refused before a request is filed.
func receiveRegisterRequest(ch *channel.Channel, queryString string) (*apphostapi.RegisterRequest, error) {
	if err := refuseRemovedArgs(queryString, "name", "grant_permits", "contract_permits"); err != nil {
		return nil, err
	}

	var req *apphostapi.RegisterRequest
	if err := ch.Switch(channel.Expect(&req), channel.FailOnEOF()); err != nil {
		return nil, err
	}
	if err := validatePermits(req.GrantPermits); err != nil {
		return nil, err
	}
	if err := validatePermits(req.ContractPermits); err != nil {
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
func (mod *Module) provisionAppVFS(r *user.ApphostRegisterIdentityRequest, app *astral.Identity) error {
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
