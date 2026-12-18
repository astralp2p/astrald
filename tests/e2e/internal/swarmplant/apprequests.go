package swarmplant

import (
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/user"
	"github.com/astralp2p/astral-go/astral"
)

// HostedApp returns the hosting contract that host issues to app: the
// HostedIdentityRole alone, signed by both, as a node signs the contract of an
// app it mints.
func HostedApp(ctx *astral.Context, host, app Signer) (*auth.SignedContract, error) {
	c := &auth.Contract{
		Issuer:    host.ID,
		Subject:   app.ID,
		Clauses:   []*auth.Clause{{Type: astral.String8(apphost.HostedIdentityRole{}.ObjectType())}},
		ExpiresAt: astral.Time(time.Now().Add(validity)),
	}
	issuerSig, err := host.Sign(ctx, c)
	if err != nil {
		return nil, err
	}
	subjectSig, err := app.Sign(ctx, c)
	if err != nil {
		return nil, err
	}
	return &auth.SignedContract{Contract: c, IssuerSig: issuerSig, SubjectSig: subjectSig}, nil
}

// AppRequest returns the AppRequest that app files for subject at filedAt,
// open for the whole window a request may last (user.RequestTimeout), signed by
// app. A filedAt in the past makes a request whose window has passed, which no
// op files: apphost.raise_app_request files one at the time of the call.
func AppRequest(ctx *astral.Context, app Signer, subject *astral.Identity, intent string, filedAt time.Time) (*apphost.SignedAppRequest, error) {
	body := apphost.NewAppRequest(app.ID, subject, intent)
	body.FiledAt = astral.Time(filedAt)
	body.Timeout = user.RequestDeadline(body.FiledAt)
	sig, err := app.Sign(ctx, body)
	if err != nil {
		return nil, err
	}
	return &apphost.SignedAppRequest{AppRequest: body, FiledBySig: sig}, nil
}

// ExpiryScene is the entries of the app-request-expired scenario, signed and not
// yet planted: a throwaway member hosts a throwaway app, and the app files two
// requests, one whose window passed and one whose window is open.
//
// why a throwaway host and app: an app request is signed with the app's key,
// which only the node that minted the app holds, and a node signs for no app
// but its own. The window of a request is an hour whatever the app asks
// (user.RequestTimeout), so no config or request field shortens it, and the
// only expired request a test can read is one that was filed more than an hour
// ago. A set never reads the clock to admit an entry, so it holds both.
type ExpiryScene struct {
	// Entries is every entry of the scene, in the order a set admits them.
	Entries []astral.Object
	// App and Host are the identities of the throwaway app and of its host.
	App, Host *astral.Identity
	// Late is the entry ID of the request whose window passed; Fresh of the
	// one whose window is open.
	Late, Fresh *astral.ObjectID
}

// ExpiredAge is how long before the scene the late request was filed: the
// window of an hour and half as much again.
const ExpiredAge = 90 * time.Minute

// NewExpiryScene returns the entries of the scenario, with the user as
// userSigner; both requests are for subject.
func NewExpiryScene(ctx *astral.Context, userSigner Signer, subject *astral.Identity) (*ExpiryScene, error) {
	host, app := Throwaway(), Throwaway()
	s := &ExpiryScene{App: app.ID, Host: host.ID}

	membership, err := Membership(ctx, userSigner, host)
	if err != nil {
		return nil, err
	}
	hosted, err := HostedApp(ctx, host, app)
	if err != nil {
		return nil, err
	}
	late, err := AppRequest(ctx, app, subject, "open the door", time.Now().Add(-ExpiredAge))
	if err != nil {
		return nil, err
	}
	fresh, err := AppRequest(ctx, app, subject, "open the window", time.Now())
	if err != nil {
		return nil, err
	}
	if s.Late, err = astral.ResolveObjectID(late); err != nil {
		return nil, err
	}
	if s.Fresh, err = astral.ResolveObjectID(fresh); err != nil {
		return nil, err
	}
	s.Entries = []astral.Object{membership, hosted, late, fresh}
	return s, nil
}

// Plant writes every entry of the scene into the files of n.
func (s *ExpiryScene) Plant(ctx *astral.Context, n *Node) error {
	for _, e := range s.Entries {
		if _, err := n.Plant(ctx, e); err != nil {
			return err
		}
	}
	return nil
}
