package apphost

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/crypto"
	"github.com/astralp2p/astral-go/api/secp256k1"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/lib/query"
	"github.com/astralp2p/astral-go/lib/routing"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
)

// signedAsKeys records the identity each object is signed as.
type signedAsKeys struct {
	hostingKeys
	signers *[]*astral.Identity
}

func (k signedAsKeys) Sign(ctx *astral.Context, key *crypto.PublicKey, body crypto.SignableTextObject) (*crypto.Signature, error) {
	*k.signers = append(*k.signers, secp256k1.Identity(key))
	return k.hostingKeys.Sign(ctx, key, body)
}

// raiseAppRequest routes apphost.raise_app_request of the subject and intent
// from caller and returns every object the op answered once it closed.
func raiseAppRequest(t *testing.T, mod *Module, caller, subject *astral.Identity, intent string) []astral.Object {
	t.Helper()
	q := fmt.Sprintf("apphost.raise_app_request?subject=%v&intent=%v", subject, url.QueryEscape(intent))
	return raiseAppRequestQuery(t, mod, astral.Launch(query.New(caller, caller, q, nil)))
}

// raiseAppRequestQuery is raiseAppRequest for an already built query.
func raiseAppRequestQuery(t *testing.T, mod *Module, q *astral.InFlightQuery) []astral.Object {
	t.Helper()
	op, err := routing.NewOp(mod.OpRaiseAppRequest)
	if err != nil {
		t.Fatalf("new op: %v", err)
	}
	ctx, cancel := astral.NewContext(nil).WithTimeout(10 * time.Second)
	t.Cleanup(cancel)

	w := newRecordingWriter()
	if _, err = op.RouteQuery(ctx, q, w); err != nil {
		t.Fatalf("route: %v", err)
	}
	awaitClose(t, w)
	return answersOf(t, w)
}

// openAppRequestBy returns an AppRequest app filed for a subject that times out
// at timeout.
func openAppRequestBy(app *astral.Identity, timeout time.Time) *apphostapi.SignedAppRequest {
	body := apphostapi.NewAppRequest(app, astral.GenerateIdentity(), "play")
	body.Timeout = astral.Time(timeout)
	return &apphostapi.SignedAppRequest{AppRequest: body, FiledBySig: fakeSig}
}

// TestRaiseAppRequestFilesTheRequestAsTheApp: the op files one AppRequest of
// the caller for the subject and the intent, open for an hour, signed with the
// key of the app, and answers its entry ID alone.
func TestRaiseAppRequestFilesTheRequestAsTheApp(t *testing.T) {
	h := newContractHost(t, astral.GenerateIdentity())
	var signers []*astral.Identity
	h.mod.Crypto = signedAsKeys{signers: &signers}
	subject := astral.GenerateIdentity()

	answers := raiseAppRequest(t, h.mod, h.app, subject, "play the video")

	filed := h.user.filedApps
	if len(filed) != 1 {
		t.Fatalf("filed %d app requests; want 1", len(filed))
	}
	r := filed[0]
	if !r.FiledBy.IsEqual(h.app) || !r.Subject.IsEqual(subject) || string(r.Intent) != "play the video" || !r.ValidBody() || r.FiledBySig == nil {
		t.Fatalf("filed %+v; want a valid, signed request of the app for the subject and the intent", r.AppRequest)
	}
	if want := time.Hour; r.Timeout.Time().Sub(r.FiledAt.Time()) != want {
		t.Errorf("open for %v; want %v", r.Timeout.Time().Sub(r.FiledAt.Time()), want)
	}
	if len(signers) != 1 || !signers[0].IsEqual(h.app) {
		t.Errorf("signed as %v; want the app", signers)
	}
	if len(answers) != 1 {
		t.Fatalf("the op answered %v; want the entry ID alone", answers)
	}
	if id, ok := answers[0].(*astral.ObjectID); !ok || !id.IsEqual(entryID(t, r)) {
		t.Fatalf("the op answered %v; want the entry ID %v", answers[0], entryID(t, r))
	}
}

// TestRaiseAppRequestRefusalRows: the op refuses a query off a link, a query
// from a web origin, a caller this node does not host, this node, an unclaimed
// node, a request ValidBody refuses and an app at the cap, and files nothing.
func TestRaiseAppRequestRefusalRows(t *testing.T) {
	subject := astral.GenerateIdentity()
	now := time.Now()
	for name, tc := range map[string]struct {
		call func(*testing.T, *contractHost) []astral.Object
		want string
		// reads is whether the call may read SwarmState.
		reads bool
	}{
		"off a link": {func(t *testing.T, h *contractHost) []astral.Object {
			q := astral.Launch(query.New(h.app, h.app, "apphost.raise_app_request?subject="+subject.String()+"&intent=play", nil))
			q.Extra.Set("origin", astral.OriginNetwork)
			return raiseAppRequestQuery(t, h.mod, q)
		}, astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(), false},
		"from a web origin": {func(t *testing.T, h *contractHost) []astral.Object {
			q := astral.Launch(query.New(h.app, h.app, "apphost.raise_app_request?subject="+subject.String()+"&intent=play", nil))
			q.Extra.Set(apphostmod.ExtraOriginWeb, "https://player.example")
			h.mod.enRoute.Set(q.Nonce, &queryEnRoute{query: q, cancel: func(error) {}})
			return raiseAppRequestQuery(t, h.mod, q)
		}, astral.NewErrOriginNotAllowed("https://player.example").Error(), false},
		"a caller this node does not host": {func(t *testing.T, h *contractHost) []astral.Object {
			return raiseAppRequest(t, h.mod, astral.GenerateIdentity(), subject, "play")
		}, auth.ErrNotPermitted.Error(), false},
		"this node": {func(t *testing.T, h *contractHost) []astral.Object {
			return raiseAppRequest(t, h.mod, h.mod.node.Identity(), subject, "play")
		}, auth.ErrNotPermitted.Error(), false},
		"an unclaimed node": {func(t *testing.T, h *contractHost) []astral.Object {
			h.mod.User = nil
			return raiseAppRequest(t, h.mod, h.app, subject, "play")
		}, ErrNoUser.Error(), false},
		"an intent past the limit": {func(t *testing.T, h *contractHost) []astral.Object {
			return raiseAppRequest(t, h.mod, h.app, subject, strings.Repeat("a", apphostapi.MaxAppIntent+1))
		}, ErrInvalidAppRequest.Error(), false},
		"an intent that is not printable ASCII": {func(t *testing.T, h *contractHost) []astral.Object {
			return raiseAppRequest(t, h.mod, h.app, subject, "zażółć")
		}, ErrInvalidAppRequest.Error(), false},
		"the app at the cap": {func(t *testing.T, h *contractHost) []astral.Object {
			for range maxOpenAppRequestsPerApp {
				h.user.seeded = append(h.user.seeded, openAppRequestBy(h.app, now.Add(time.Hour)))
			}
			return raiseAppRequest(t, h.mod, h.app, subject, "play")
		}, ErrTooManyOpenAppRequests.Error(), true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newContractHost(t, astral.GenerateIdentity())
			answers := tc.call(t, h)

			if got := refusalOf(t, answers); got != tc.want {
				t.Fatalf("answered %q; want %q", got, tc.want)
			}
			if n := len(h.user.filedApps); n != 0 {
				t.Fatalf("filed %d app requests; want none", n)
			}
			if n := h.user.called(); !tc.reads && n != 0 {
				t.Fatalf("a refused call read or wrote SwarmState %d times; want none", n)
			}
		})
	}
}

// TestRaiseAppRequestCountsOnlyTheOpenRequestsOfTheApp: the cap counts the
// AppRequests the calling app filed whose Timeout has not passed. A request
// that timed out, one of another app and a contract request do not count.
func TestRaiseAppRequestCountsOnlyTheOpenRequestsOfTheApp(t *testing.T) {
	now := time.Now()
	for name, tc := range map[string]struct {
		seed func(app *astral.Identity) *apphostapi.SignedAppRequest
		want string // empty: the request is filed
	}{
		"open ones of the app": {func(app *astral.Identity) *apphostapi.SignedAppRequest {
			return openAppRequestBy(app, now.Add(time.Hour))
		}, ErrTooManyOpenAppRequests.Error()},
		"timed out ones": {func(app *astral.Identity) *apphostapi.SignedAppRequest {
			return openAppRequestBy(app, now.Add(-time.Minute))
		}, ""},
		"open ones of another app": {func(*astral.Identity) *apphostapi.SignedAppRequest {
			return openAppRequestBy(astral.GenerateIdentity(), now.Add(time.Hour))
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := newContractHost(t, astral.GenerateIdentity())
			for range maxOpenAppRequestsPerApp {
				h.user.seeded = append(h.user.seeded, tc.seed(h.app))
			}

			answers := raiseAppRequest(t, h.mod, h.app, astral.GenerateIdentity(), "play")

			if tc.want != "" {
				if got := refusalOf(t, answers); got != tc.want {
					t.Fatalf("answered %q; want %q", got, tc.want)
				}
				return
			}
			if len(h.user.filedApps) != 1 {
				t.Fatalf("filed %d app requests; want 1", len(h.user.filedApps))
			}
		})
	}
}
