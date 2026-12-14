package apphost

import (
	"testing"

	apphostapi "github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// withdrawingAuth records the contract withdrawal an op asks of the auth module.
type withdrawingAuth struct {
	*recordingAuth
	count     int
	subject   *astral.Identity
	action    string
	withdrawn int
}

func (a *withdrawingAuth) WithdrawContractsTo(subject *astral.Identity, action astral.Object) (int, error) {
	a.subject, a.action = subject, action.ObjectType()
	a.withdrawn++
	return a.count, nil
}

var _ authmod.Module = &withdrawingAuth{}

var hostedAppType = apphostapi.HostedAppAction{}.ObjectType()

// TestWithdrawHostedAppTakesOnlyThatApp: an authorized operator's call takes
// back the hosted_app contract this node issued to the named app, so this node
// no longer counts as its host; the contract of another app it hosts stays.
func TestWithdrawHostedAppTakesOnlyThatApp(t *testing.T) {
	self, app, other := astral.GenerateIdentity(), astral.GenerateIdentity(), astral.GenerateIdentity()
	authority, mod := hostingWalk(t, self)
	mod.Dir = &namingDir{}
	authority.Add(authmod.Func[*auth.AdminManageAppsAction](func(*astral.Context, *auth.AdminManageAppsAction) bool { return true }))
	indexContract(t, authority, self, app, hostedAppType)
	indexContract(t, authority, self, other, hostedAppType)
	ctx := astral.NewContext(nil)
	hosted := func(id *astral.Identity) bool {
		return authority.Authorize(ctx, &apphostapi.HostedAppAction{Action: auth.NewAction(id), Host: self})
	}
	w := newRecordingWriter()

	err := route(t, mod.OpWithdrawHostedApp, astral.GenerateIdentity(), "apphost.withdraw_hosted_app?identity="+app.String(), w)
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	waitAdminManageAppsAnswer(t, w)

	if hosted(app) || authority.Authorize(ctx, newServeApps(app)) {
		t.Fatal("this node still hosts the app whose hosted_app contract it withdrew")
	}
	if !hosted(other) || !authority.Authorize(ctx, newServeApps(other)) {
		t.Fatal("withdrawing one app's hosted_app contract took another app's")
	}
}

// TestWithdrawHostedAppNotFound: the call withdraws the hosted_app contracts
// issued to the named identity, and with none to withdraw it answers
// "hosted_app contract not found".
func TestWithdrawHostedAppNotFound(t *testing.T) {
	for _, c := range []struct {
		name  string
		count int
		fails bool
	}{{"contract held", 1, false}, {"no contract", 0, true}} {
		t.Run(c.name, func(t *testing.T) {
			authority := &withdrawingAuth{recordingAuth: &recordingAuth{verdict: true}, count: c.count}
			mod := &Module{Deps: Deps{Auth: authority, Dir: &namingDir{}}, log: log.New(nil)}
			app, caller := astral.GenerateIdentity(), astral.GenerateIdentity()
			w := newRecordingWriter()

			err := route(t, mod.OpWithdrawHostedApp, caller, "apphost.withdraw_hosted_app?identity="+app.String(), w)
			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if c.fails {
				if got, want := w.refusal(t), "hosted_app contract not found"; got != want {
					t.Fatalf("answered %q; want %q", got, want)
				}
			} else {
				waitAdminManageAppsAnswer(t, w)
				if w.written() == 0 {
					t.Fatal("the op answered nothing")
				}
			}

			if authority.withdrawn != 1 || !authority.subject.IsEqual(app) || authority.action != hostedAppType {
				t.Fatalf("withdrew %v time(s) for %v action %q; want once for %v hosted_app", authority.withdrawn, authority.subject, authority.action, app)
			}
		})
	}
}

// TestWithdrawHostedAppGates: a query off a link is refused before the
// authority is asked, and a caller the authority refuses AdminManageApps is
// refused; neither withdraws anything.
func TestWithdrawHostedAppGates(t *testing.T) {
	app := astral.GenerateIdentity()
	query := "apphost.withdraw_hosted_app?identity=" + app.String()

	t.Run("off a link", func(t *testing.T) {
		authority := &withdrawingAuth{recordingAuth: &recordingAuth{verdict: true}, count: 1}
		mod := &Module{Deps: Deps{Auth: authority, Dir: &namingDir{}}, log: log.New(nil)}
		w := newRecordingWriter()

		if err := routeAdminManageAppsFromNetwork(t, mod.OpWithdrawHostedApp, astral.GenerateIdentity(), query, w); err != nil {
			t.Fatalf("route: %v", err)
		}
		if got, want := w.refusal(t), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error(); got != want {
			t.Fatalf("answered %q; want %q", got, want)
		}
		if n := len(authority.recorded()); n != 0 || authority.withdrawn != 0 {
			t.Fatalf("asked the authority %d times and withdrew %d times; want neither", n, authority.withdrawn)
		}
	})

	t.Run("without AdminManageApps", func(t *testing.T) {
		authority := &withdrawingAuth{recordingAuth: &recordingAuth{verdict: false}, count: 1}
		mod := &Module{Deps: Deps{Auth: authority, Dir: &namingDir{}}, log: log.New(nil)}
		caller := astral.GenerateIdentity()
		w := newRecordingWriter()

		if err := route(t, mod.OpWithdrawHostedApp, caller, query, w); err != nil {
			t.Fatalf("route: %v", err)
		}
		if got, want := w.refusal(t), auth.ErrNotPermitted.Error(); got != want {
			t.Fatalf("answered %q; want %q", got, want)
		}
		checkAdminManageAppsAsked(t, "apphost.withdraw_hosted_app", authority.recordingAuth, caller)
		if authority.withdrawn != 0 {
			t.Fatal("a refused caller withdrew a contract")
		}
	})
}
