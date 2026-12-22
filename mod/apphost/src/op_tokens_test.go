package apphost

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/api/apphost"
	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/channel"
	"github.com/astralp2p/astral-go/astral/log"
	apphostmod "github.com/astralp2p/astrald/mod/apphost"
)

// note: opTokensModule is a token module that authorizes every caller, logs nowhere,
// and resolves the alias "holder" to holder.
func opTokensModule(t *testing.T, holder *astral.Identity) *Module {
	t.Helper()

	mod := testTokenModule(t)
	mod.log = log.New(nil)
	mod.Auth = &recordingAuth{verdict: true}
	mod.Dir = &namingDir{aliases: map[string]*astral.Identity{"holder": holder}}
	return mod
}

// note: opTokensDropTable drops the access-token table, so every token read or write
// fails with a database error other than gorm.ErrRecordNotFound.
func opTokensDropTable(t *testing.T, mod *Module) {
	t.Helper()

	if err := mod.db.Migrator().DropTable(&dbAccessToken{}); err != nil {
		t.Fatalf("drop the access-token table: %v", err)
	}
}

// note: answeredObject waits for the op to close the caller's end and returns the
// first object it answered.
func answeredObject(t *testing.T, w *recordingWriter) astral.Object {
	t.Helper()

	select {
	case <-w.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the op never closed the caller's connection")
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	obj, err := channel.NewReceiver(bytes.NewReader(w.buf.Bytes())).Receive()
	if err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	return obj
}

// note: an authorized delete of a held token
// answers Ack, and the token no longer authenticates.
func TestOpDeleteTokenDeletesAnExistingToken(t *testing.T) {
	mod := opTokensModule(t, astral.GenerateIdentity())
	token, err := mod.CreateAccessToken(astral.GenerateIdentity(), astral.Duration(time.Hour))
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	w := newRecordingWriter()

	if err = route(t, mod.OpDeleteToken, astral.GenerateIdentity(), "apphost.delete_token?token="+string(token.Token), w); err != nil {
		t.Fatalf("route: %v", err)
	}

	if obj := answeredObject(t, w); obj.ObjectType() != (&astral.Ack{}).ObjectType() {
		t.Fatalf("answered %v; want an ack", obj)
	}
	if _, err = mod.AuthenticateToken(string(token.Token)); err == nil {
		t.Fatal("the token still authenticates after an acknowledged delete")
	}
}

// note: a token no row holds is answered
// "token not found", and the tokens the node holds stay.
func TestOpDeleteTokenAnswersTokenNotFound(t *testing.T) {
	mod := opTokensModule(t, astral.GenerateIdentity())
	kept, err := mod.CreateAccessToken(astral.GenerateIdentity(), astral.Duration(time.Hour))
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	w := newRecordingWriter()

	if err = route(t, mod.OpDeleteToken, astral.GenerateIdentity(), "apphost.delete_token?token=nope", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := w.refusal(t), "token not found"; got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
	if _, err = mod.AuthenticateToken(string(kept.Token)); err != nil {
		t.Fatalf("another token stopped authenticating: %v", err)
	}
}

// note: a database failure is answered as
// that failure, never as "token not found".
func TestOpDeleteTokenAnswersTheDatabaseError(t *testing.T) {
	mod := opTokensModule(t, astral.GenerateIdentity())
	opTokensDropTable(t, mod)
	w := newRecordingWriter()

	if err := route(t, mod.OpDeleteToken, astral.GenerateIdentity(), "apphost.delete_token?token=nope", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	got := w.refusal(t)
	if got == "token not found" || !strings.Contains(got, "no such table") {
		t.Fatalf("answered %q; want the database error", got)
	}
}

// note: an authorized create answers the
// token it stored, issued for the resolved alias and valid for
// DefaultTokenDuration when no duration is given.
func TestOpCreateTokenAnswersTheIssuedToken(t *testing.T) {
	holder := astral.GenerateIdentity()
	mod := opTokensModule(t, holder)
	w := newRecordingWriter()
	before := time.Now()

	if err := route(t, mod.OpCreateToken, astral.GenerateIdentity(), "apphost.create_token?identity=holder", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	token, ok := answeredObject(t, w).(*apphost.AccessToken)
	after := time.Now()
	if !ok {
		t.Fatal("apphost.create_token answered no access token")
	}
	if !token.Identity.IsEqual(holder) {
		t.Fatalf("the token was issued for %v; want %v", token.Identity, holder)
	}
	// note: Round(0) strips the monotonic reading, so both bounds compare wall-clock time.
	earliest := before.Round(0).Add(time.Duration(apphostmod.DefaultTokenDuration))
	latest := after.Round(0).Add(time.Duration(apphostmod.DefaultTokenDuration))
	if expires := time.Time(token.ExpiresAt); expires.Before(earliest) || expires.After(latest) {
		t.Fatalf("the token expires at %v; want within [%v, %v]", expires, earliest, latest)
	}
	if id, err := mod.AuthenticateToken(string(token.Token)); err != nil || !id.IsEqual(holder) {
		t.Fatalf("the answered token authenticates as %v (%v); want %v", id, err, holder)
	}
}

// note: a name that does not resolve, the
// zero identity, and a database failure are each answered an error, and no
// token is stored.
func TestOpCreateTokenRefusesWithoutIssuing(t *testing.T) {
	for _, c := range []struct {
		name     string
		identity string
		broken   bool
		want     string
	}{
		{"unknown identity", "nobody", false, "unknown identity: nobody"},
		{"zero identity", "anyone", false, "missing identity"},
		{"database failure", "holder", true, "no such table"},
	} {
		t.Run(c.name, func(t *testing.T) {
			mod := opTokensModule(t, astral.GenerateIdentity())
			if c.broken {
				opTokensDropTable(t, mod)
			}
			w := newRecordingWriter()

			if err := route(t, mod.OpCreateToken, astral.GenerateIdentity(), "apphost.create_token?identity="+c.identity, w); err != nil {
				t.Fatalf("route: %v", err)
			}

			if got := w.refusal(t); !strings.Contains(got, c.want) {
				t.Fatalf("answered %q; want %q", got, c.want)
			}
			if c.broken {
				return
			}
			if tokens, err := mod.ListAccessTokens(); err != nil || len(tokens) != 0 {
				t.Fatalf("the node holds %d tokens (%v) after a refused create; want none", len(tokens), err)
			}
		})
	}
}

// note: an empty token is answered "missing token" before the database is read.
func TestOpDeleteTokenRefusesAnEmptyToken(t *testing.T) {
	mod := opTokensModule(t, astral.GenerateIdentity())
	opTokensDropTable(t, mod)
	w := newRecordingWriter()

	if err := route(t, mod.OpDeleteToken, astral.GenerateIdentity(), "apphost.delete_token?token=", w); err != nil {
		t.Fatalf("route: %v", err)
	}

	if got, want := w.refusal(t), "missing token"; got != want {
		t.Fatalf("answered %q; want %q", got, want)
	}
}
