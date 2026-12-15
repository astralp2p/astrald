package apphost

import (
	"errors"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
)

const ModuleName = "apphost"
const DBPrefix = "apphost__"

// DefaultTokenDuration is the lifetime of an access token issued without a
// lifetime named.
const DefaultTokenDuration = astral.Duration(time.Hour * 24 * 365) // 1 year

// Extra keys apphost sets on an inbound guest query so ops can apply their own
// authorization. Each is set only when true; absence carries the negative.
const (
	ExtraOriginWeb  = "origin-web"  // browser Origin header; set for WebSocket guests
	ExtraAnonymous  = "anonymous"   // set when the guest session presented no token
	ExtraHTTPRemote = "http-remote" // set on an HTTP query from a non-loopback TCP client
)

// Module is the public API surface of the apphost module.
type Module interface {
	CreateAccessToken(*astral.Identity, astral.Duration) (*apphost.AccessToken, error)
	AuthenticateToken(string) (*astral.Identity, error)
	DeleteAccessToken(string) error

	// DeleteAccessTokens removes every access token issued for identity,
	// expired ones included. An identity holding none is not an error.
	DeleteAccessTokens(identity *astral.Identity) error

	// ProvisionApp mints an App identity with no registration request: a key
	// pair, a signed app contract, a node→app contract holding permits, with
	// the Delegation each carries, and an access token. Before it writes
	// anything, it refuses a permit that RequestablePermit (mod/auth) refuses;
	// allowSudo lifts the refusal of mod.auth.sudo_action alone.
	ProvisionApp(ctx *astral.Context, permits []*auth.Permit, allowSudo bool) (*apphost.AccessToken, error)

	// IsSwarmApp reports whether app is an app hosted on this node or on a
	// ManageSwarmAction holder of the local swarm: the subject of an active
	// hosted_app contract whose issuer is such a node. A node without a user has
	// no swarm apps.
	IsSwarmApp(ctx *astral.Context, app *astral.Identity) bool
}

var ErrMissingAppIdentity = errors.New("missing app identity")
var ErrMissingObjectID = errors.New("missing object id")
var ErrInvalidIdentity = errors.New("invalid identity")
var ErrInvalidPermit = errors.New("invalid permit")

// ErrRegistrationDeclined is the answer apphost.register sends once it has
// accepted the query and the registration is refused.
//
// why astral.NewError: a client matches the refusal by its text, which
// astral.ErrorMessage.Is compares across the wire.
var ErrRegistrationDeclined = astral.NewError("registration declined")

// ErrAppNotHosted refuses an approval of an app request whose filer issued
// its app no hosted_app contract that SwarmState holds.
//
// why: the host's claim that it hosts the app is part of the request, and the
// contract in SwarmState is the one record of it every member reads.
var ErrAppNotHosted = errors.New("the app is not hosted by the filer")
