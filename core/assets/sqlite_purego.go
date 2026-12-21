//go:build !sqlite_native

package assets

import (
	"strings"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/migrator"
	"gorm.io/gorm/schema"
	_ "modernc.org/sqlite"
)

func init() {
	dbOpen = openPureGo

	// note: the pure-Go driver is modernc and takes pragmas as repeated
	// _pragma=name(value) parameters.
	dbSettings = "_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)"
}

// pureGoDialector is the gorm sqlite dialector over modernc.org/sqlite, with
// the schema of the earlier pure-Go dialector, github.com/glebarez/sqlite.
type pureGoDialector struct {
	*sqlite.Dialector
}

// openPureGo returns a pureGoDialector for dsn.
//
// why: modernc registers its database/sql driver as "sqlite"; without the name
// the dialector picks mattn's "sqlite3", which is a stub without cgo.
func openPureGo(dsn string) gorm.Dialector {
	dsn = pureGoDSN(dsn)

	return pureGoDialector{sqlite.New(sqlite.Config{DriverName: "sqlite", DSN: dsn}).(*sqlite.Dialector)}
}

// pureGoDSN returns dsn with the connection defaults of the earlier pure-Go
// driver: times written in the "sqlite" format, and a 5 s busy timeout unless
// dsn sets one.
//
// why: modernc writes a time as time.Time.String unless _time_format is set,
// and "sqlite" is the format that node databases already hold.
// why: modernc sets no busy timeout, so a connection without one fails at once
// with SQLITE_BUSY while another connection writes.
func pureGoDSN(dsn string) string {
	params := []string{"_time_format=sqlite"}
	if !strings.Contains(dsn, "busy_timeout") {
		params = append(params, "_pragma=busy_timeout(5000)")
	}

	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}

	return dsn + sep + strings.Join(params, "&")
}

// DataTypeOf keeps an auto-increment integer primary key a plain integer.
//
// why: an INTEGER PRIMARY KEY without AUTOINCREMENT reuses the largest
// deleted rowid, and existing tables and mod/vfs rely on that.
func (d pureGoDialector) DataTypeOf(field *schema.Field) string {
	isInt := field.DataType == schema.Int || field.DataType == schema.Uint
	if isInt && field.AutoIncrement && field.PrimaryKey {
		return "integer"
	}

	return d.Dialector.DataTypeOf(field)
}

// Migrator returns the sqlite migrator over d, so a migration uses d.DataTypeOf.
func (d pureGoDialector) Migrator(db *gorm.DB) gorm.Migrator {
	return sqlite.Migrator{Migrator: migrator.Migrator{Config: migrator.Config{
		DB:                          db,
		Dialector:                   d,
		CreateIndexAfterCreateTable: true,
	}}}
}
