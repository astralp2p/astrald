package apphost

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/astralp2p/astral-go/astral"
	"github.com/astralp2p/astral-go/astral/log"
)

func testPrepareModule(t *testing.T, tokens map[string]string, aliases map[string]*astral.Identity) *Module {
	t.Helper()

	mod := testTokenModule(t)
	mod.log = log.New(nil)
	mod.Dir = &namingDir{aliases: aliases}
	mod.config.Tokens = tokens
	return mod
}

func TestPrepareSeedsAConfiguredToken(t *testing.T) {
	app := astral.GenerateIdentity()
	mod := testPrepareModule(t, map[string]string{"tok": "scout"}, map[string]*astral.Identity{"scout": app})

	if err := mod.Prepare(context.Background()); err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	got, err := mod.AuthenticateToken("tok")
	if err != nil {
		t.Fatalf("AuthenticateToken(tok): %v", err)
	}
	if !got.IsEqual(app) {
		t.Fatalf("AuthenticateToken(tok) = %v, want %v", got, app)
	}
}

func TestPrepareTwiceKeepsOneTokenRow(t *testing.T) {
	app := astral.GenerateIdentity()
	mod := testPrepareModule(t, map[string]string{"tok": "scout"}, map[string]*astral.Identity{"scout": app})

	for i := 1; i <= 2; i++ {
		if err := mod.Prepare(context.Background()); err != nil {
			t.Fatalf("Prepare #%d: %v", i, err)
		}
	}

	tokens, err := mod.ListAccessTokens()
	if err != nil {
		t.Fatalf("ListAccessTokens: %v", err)
	}
	var rows int
	for _, token := range tokens {
		if token.Token == "tok" {
			rows++
		}
	}
	if rows != 1 {
		t.Fatalf("rows for tok = %d, want 1", rows)
	}
}

// TestPrepareRecordsNoTokenDeletion: replacing the tokens of the config at each start revokes none, so
// their identity still takes a registration token.
func TestPrepareRecordsNoTokenDeletion(t *testing.T) {
	app := astral.GenerateIdentity()
	mod := testPrepareModule(t, map[string]string{"tok": "scout"}, map[string]*astral.Identity{"scout": app})

	for i := 1; i <= 2; i++ {
		if err := mod.Prepare(context.Background()); err != nil {
			t.Fatalf("Prepare #%d: %v", i, err)
		}
	}

	if got := tokenDeletions(t, mod); len(got) != 0 {
		t.Fatalf("Prepare recorded %d deletions; want none", len(got))
	}
	if _, err := mod.issueToken(app); err != nil {
		t.Fatalf("issue a registration token: %v", err)
	}
}

func TestPrepareSkipsAnUnresolvableIdentity(t *testing.T) {
	mod := testPrepareModule(t, map[string]string{"bad": "nobody"}, nil)

	if err := mod.Prepare(context.Background()); err != nil {
		t.Fatalf("Prepare: %v, want nil", err)
	}

	if id, err := mod.AuthenticateToken("bad"); err == nil {
		t.Fatalf("AuthenticateToken(bad) = %v, want an error", id)
	}
}

// note: prepareRefuseWrites installs a trigger that aborts the given write (INSERT or
// DELETE) of the access-token row named token, so that one row fails and
// every other row succeeds.
// note: the pool holds one connection, because every connection to :memory:
// opens its own database.
func prepareRefuseWrites(t *testing.T, mod *Module, write, token string) {
	t.Helper()

	sqlDB, err := mod.db.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	row := "OLD"
	if write == "INSERT" {
		row = "NEW"
	}
	table := dbAccessToken{}.TableName()
	trigger := "CREATE TRIGGER refuse_" + strings.ToLower(write) + " BEFORE " + write + " ON " + table +
		" WHEN " + row + ".token = '" + token + "' BEGIN SELECT RAISE(ABORT, 'refused'); END"
	if err = mod.db.Exec(trigger).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}
}

// note: prepareLogLines routes mod.log to a synchronous sink and returns a function
// that drains the lines logged so far.
func prepareLogLines(mod *Module) func() []string {
	entries := make(entryChan, 64)
	mod.log = &log.Logger{}
	mod.log.AddLogger(entries)

	return func() (lines []string) {
		for n := len(entries); n > 0; n-- {
			var line string
			for _, obj := range (<-entries).Objects {
				line += astral.Stringify(obj)
			}
			lines = append(lines, line)
		}
		return lines
	}
}

// note: a token whose stale row cannot be deleted keeps that row and is never
// re-created, and Prepare still seeds the next configured token and returns nil.
func TestPrepareSkipsATokenItCannotDelete(t *testing.T) {
	app, stale := astral.GenerateIdentity(), astral.GenerateIdentity()
	mod := testPrepareModule(t,
		map[string]string{"stuck": "scout", "fresh": "ranger"},
		map[string]*astral.Identity{"scout": app, "ranger": app})
	lines := prepareLogLines(mod)
	if err := mod.db.Create(&dbAccessToken{Identity: stale, Token: "stuck", ExpiresAt: time.Now().UTC().Add(time.Hour)}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	prepareRefuseWrites(t, mod, "DELETE", "stuck")

	if err := mod.Prepare(context.Background()); err != nil {
		t.Fatalf("Prepare: %v, want nil", err)
	}

	if got, err := mod.AuthenticateToken("stuck"); err != nil || !got.IsEqual(stale) {
		t.Fatalf("AuthenticateToken(stuck) = %v (%v), want the stale row's %v", got, err, stale)
	}
	if got, err := mod.AuthenticateToken("fresh"); err != nil || !got.IsEqual(app) {
		t.Fatalf("AuthenticateToken(fresh) = %v (%v), want %v", got, err, app)
	}
	// why: the unique token index also refuses a create after a skipped delete,
	// so only the log shows that Prepare skipped the create for "stuck".
	var deleteLogged bool
	for _, line := range lines() {
		if strings.Contains(line, "cannot create token for 'scout'") {
			t.Fatalf("Prepare tried to create the token it could not delete: %q", line)
		}
		if strings.Contains(line, "cannot delete token for 'scout'") {
			deleteLogged = true
		}
	}
	if !deleteLogged {
		t.Fatal("Prepare logged no delete failure for the stuck token")
	}
}

// note: a token whose row cannot be created stays absent, and Prepare still
// seeds the next configured token and returns nil.
func TestPrepareSkipsATokenItCannotCreate(t *testing.T) {
	app := astral.GenerateIdentity()
	mod := testPrepareModule(t, map[string]string{"bad": "scout", "good": "scout"}, map[string]*astral.Identity{"scout": app})
	prepareRefuseWrites(t, mod, "INSERT", "bad")

	if err := mod.Prepare(context.Background()); err != nil {
		t.Fatalf("Prepare: %v, want nil", err)
	}

	if got, err := mod.AuthenticateToken("bad"); err == nil {
		t.Fatalf("AuthenticateToken(bad) = %v, want an error", got)
	}
	if got, err := mod.AuthenticateToken("good"); err != nil || !got.IsEqual(app) {
		t.Fatalf("AuthenticateToken(good) = %v (%v), want %v", got, err, app)
	}
}
