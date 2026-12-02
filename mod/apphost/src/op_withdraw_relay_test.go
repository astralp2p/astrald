package apphost

import (
	"errors"
	"testing"

	"github.com/astralp2p/astral-go/api/auth"
	"github.com/astralp2p/astral-go/api/nodes"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
	authmod "github.com/astralp2p/astrald/mod/auth"
)

// withdrawingAuth records the contract withdrawal an op asks of the auth module.
// note: a non-nil err fails the withdrawal.
type withdrawingAuth struct {
	*recordingAuth
	count     int
	err       error
	issuer    *astral.Identity
	action    string
	withdrawn int
}

func (a *withdrawingAuth) WithdrawContracts(issuer *astral.Identity, action astral.Object) (int, error) {
	a.issuer, a.action = issuer, action.ObjectType()
	a.withdrawn++
	return a.count, a.err
}

var _ authmod.Module = &withdrawingAuth{}

// TestWithdrawRelayWithdrawsRelayContractOfIdentity: an authorized operator's
// call withdraws the RelayForAction contracts of the named identity and
// answers; with none to withdraw it answers an error.
func TestWithdrawRelayWithdrawsRelayContractOfIdentity(t *testing.T) {
	for _, c := range []struct {
		name  string
		count int
		fails bool
	}{{"contract held", 1, false}, {"no contract", 0, true}} {
		t.Run(c.name, func(t *testing.T) {
			auth := &withdrawingAuth{recordingAuth: &recordingAuth{verdict: true}, count: c.count}
			mod := &Module{Deps: Deps{Auth: auth, Dir: &namingDir{}}, log: log.New(nil)}
			app, caller := astral.GenerateIdentity(), astral.GenerateIdentity()
			w := newRecordingWriter()

			err := route(t, mod.OpWithdrawRelay, caller, "apphost.withdraw_relay?identity="+app.String(), w)
			if err != nil {
				t.Fatalf("route: %v", err)
			}
			if c.fails {
				if got, want := w.refusal(t), "relay contract not found"; got != want {
					t.Fatalf("answered %q; want %q", got, want)
				}
			} else {
				waitAdminManageAppsAnswer(t, w)
				if w.written() == 0 {
					t.Fatal("the op answered nothing")
				}
			}

			if auth.withdrawn != 1 || !auth.issuer.IsEqual(app) || auth.action != (nodes.RelayForAction{}).ObjectType() {
				t.Fatalf("withdrew %v time(s) for %v action %q; want once for %v relay_for", auth.withdrawn, auth.issuer, auth.action, app)
			}
		})
	}
}

// note: each refusal before the withdrawal is answered as that refusal, and no
// contract is withdrawn.
func TestWithdrawRelayRefusesWithoutWithdrawing(t *testing.T) {
	app := astral.GenerateIdentity()
	for _, c := range []struct {
		name     string
		verdict  bool
		network  bool
		identity string
		want     string
	}{
		{"query off a link", true, true, app.String(), astral.NewErrOriginNotAllowed(astral.OriginNetwork).Error()},
		{"caller without AdminManageApps", false, false, app.String(), auth.ErrNotPermitted.Error()},
		{"unknown identity", true, false, "nobody", "unknown identity: nobody"},
	} {
		t.Run(c.name, func(t *testing.T) {
			authority := &withdrawingAuth{recordingAuth: &recordingAuth{verdict: c.verdict}, count: 1}
			mod := &Module{Deps: Deps{Auth: authority, Dir: &namingDir{}}, log: log.New(nil)}
			w := newRecordingWriter()
			fn, caller, q := mod.OpWithdrawRelay, astral.GenerateIdentity(), "apphost.withdraw_relay?identity="+c.identity

			var err error
			if c.network {
				err = routeAdminManageAppsFromNetwork(t, fn, caller, q, w)
			} else {
				err = route(t, fn, caller, q, w)
			}
			if err != nil {
				t.Fatalf("route: %v", err)
			}

			if got := w.refusal(t); got != c.want {
				t.Fatalf("answered %q; want %q", got, c.want)
			}
			if authority.withdrawn != 0 {
				t.Fatalf("withdrew %d time(s) on a refused call; want none", authority.withdrawn)
			}
		})
	}
}

// note: a failed withdrawal is answered as that failure.
func TestWithdrawRelayAnswersTheWithdrawalError(t *testing.T) {
	authority := &withdrawingAuth{recordingAuth: &recordingAuth{verdict: true}, err: errors.New("contract index unavailable")}
	mod := &Module{Deps: Deps{Auth: authority, Dir: &namingDir{}}, log: log.New(nil)}
	app := astral.GenerateIdentity()
	w := newRecordingWriter()

	if err := route(t, mod.OpWithdrawRelay, astral.GenerateIdentity(), "apphost.withdraw_relay?identity="+app.String(), w); err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := w.refusal(t), "contract index unavailable"; got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if authority.withdrawn != 1 || !authority.issuer.IsEqual(app) {
		t.Fatalf("withdrew %d time(s) for %v; want once for %v", authority.withdrawn, authority.issuer, app)
	}
}
