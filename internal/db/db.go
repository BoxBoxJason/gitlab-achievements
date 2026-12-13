// Package db defines the persistence schema and manages the database
// connection and migrations. PostgreSQL, SQLite and SQL Server are
// supported, selected from the DSN's scheme.
package db

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlserver"
	"gorm.io/gorm"
)

// Open connects to the database identified by dsn and checks it is
// reachable. The DBMS is selected from the DSN's scheme:
//
//   - "postgres://" or "postgresql://" for PostgreSQL.
//   - "sqlite://" or "sqlite3://" for SQLite; the remainder is the file path,
//     with sqliteDefaults added unless the DSN sets them.
//   - "sqlserver://" for SQL Server.
func Open(dsn string) (*gorm.DB, error) {
	dialector, err := dialectorFor(dsn)
	if err != nil {
		return nil, err
	}

	conn, err := gorm.Open(dialector, &gorm.Config{Logger: newGormLogger()})
	if err != nil {
		return nil, fmt.Errorf("failed to open database connection: %w", err)
	}

	return conn, nil
}

// sqliteDialect is the name gorm's SQLite dialector reports.
const sqliteDialect = "sqlite"

// dialectorFor picks the gorm dialector matching the DSN's scheme. Errors
// never quote the DSN, which may carry a password.
func dialectorFor(dsn string) (gorm.Dialector, error) {
	scheme, rest, ok := strings.Cut(dsn, "://")
	if !ok || !isScheme(scheme) {
		return nil, errors.New("invalid database DSN: missing scheme (expected postgres://, sqlite://, or sqlserver://)")
	}

	switch strings.ToLower(scheme) {
	case "postgres", "postgresql":
		return postgres.Open(dsn), nil
	case "sqlite", "sqlite3":
		return sqlite.Open(sqliteDSN(rest)), nil
	case "sqlserver":
		return sqlserver.Open(dsn), nil
	default:
		return nil, fmt.Errorf("unsupported database DSN scheme %q: expected postgres://, sqlite://, or sqlserver://", scheme)
	}
}

// isScheme reports whether s is a well-formed URL scheme (RFC 3986 section
// 3.1): a letter followed by letters, digits, "+", "-" or ".".
func isScheme(s string) bool {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

	return s != "" &&
		strings.IndexByte(letters, s[0]) >= 0 &&
		strings.Trim(s, letters+"0123456789+-.") == ""
}

// sqliteDefaults are the settings every SQLite database is opened with
// unless its DSN already names them: a longer busy_timeout, immediate
// transactions (_txlock=immediate) and WAL journaling.
//
// The driver stops parsing the query at _time_format, so a DSN setting
// _time_format loses _txlock.
//
// pragmaParam is the DSN parameter the SQLite driver runs as a PRAGMA.
const pragmaParam = "_pragma"

//nolint:gochecknoglobals // a package-level lookup table, read-only after init
var sqliteDefaults = []struct {
	param string
	name  string
	value string
}{
	{param: pragmaParam, name: "busy_timeout", value: "busy_timeout(10000)"},
	{param: pragmaParam, name: "journal_mode", value: "journal_mode(WAL)"},
	{param: "_txlock", name: "_txlock", value: "immediate"},
}

// sqliteDSN adds sqliteDefaults to a SQLite DSN, keeping any the DSN sets.
// The query is edited as text so pragma values are not escaped.
func sqliteDSN(dsn string) string {
	path, rawQuery, _ := strings.Cut(dsn, "?")

	present, err := url.ParseQuery(rawQuery)
	if err != nil {
		// A query the driver cannot parse either is the operator's to fix;
		// passing it through unchanged lets the driver say so.
		return dsn
	}

	parts := []string{}
	if rawQuery != "" {
		parts = append(parts, rawQuery)
	}

	for _, setting := range sqliteDefaults {
		if sqliteSettingPresent(present, setting.param, setting.name) {
			continue
		}

		parts = append(parts, setting.param+"="+setting.value)
	}

	return path + "?" + strings.Join(parts, "&")
}

// sqliteSettingPresent reports whether the DSN's query already sets name:
// as a parameter of its own, or as one of the _pragma statements.
func sqliteSettingPresent(query url.Values, param, name string) bool {
	if param != pragmaParam {
		return query.Has(param)
	}

	for _, pragma := range query[pragmaParam] {
		pragmaName, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(pragma)), "(")
		pragmaName, _, _ = strings.Cut(pragmaName, "=")
		pragmaName = strings.TrimSpace(pragmaName)

		// A schema-qualified pragma, e.g. main.journal_mode=DELETE, sets
		// the same thing as the bare name.
		if dot := strings.LastIndexByte(pragmaName, '.'); dot >= 0 {
			pragmaName = pragmaName[dot+1:]
		}

		if pragmaName == name {
			return true
		}
	}

	return false
}

// Migrate brings the database schema up to date with the models defined in
// this package. It is safe to call on every startup.
func Migrate(conn *gorm.DB) error {
	err := conn.AutoMigrate(
		&User{},
		&AchievementDefinition{},
		&ProgressCounter{},
		&ActivityDay{},
		&ActivityProject{},
		&Award{},
		&ProcessedEvent{},
		&RegisteredHook{},
		&SyncState{},
		&Session{},
		&Lease{},
	)
	if err != nil {
		return fmt.Errorf("failed to migrate database schema: %w", err)
	}

	err = deleteOrphanAwards(conn)
	if err != nil {
		return err
	}

	err = normalizeAwardTimes(conn)
	if err != nil {
		return err
	}

	return nil
}

// deleteOrphanAwards deletes awards whose achievement definition no longer
// exists, which SQLite keeps as it does not enforce foreign keys here.
func deleteOrphanAwards(conn *gorm.DB) error {
	definitions := conn.Model(&AchievementDefinition{}).Select("id")

	err := conn.Where("achievement_definition_id NOT IN (?)", definitions).Delete(&Award{}).Error
	if err != nil {
		return fmt.Errorf("failed to delete awards of removed achievements: %w", err)
	}

	return nil
}

// utcSuffix is how the SQLite driver ends a UTC time it writes.
const utcSuffix = "+00:00"

// normalizeAwardTimes rewrites SQLite award times stored with a non-UTC
// offset in UTC. SQLite compares times as text, so mixed offsets sort
// incorrectly. Other DBMSs need no normalization.
func normalizeAwardTimes(conn *gorm.DB) error {
	if conn.Name() != sqliteDialect {
		return nil
	}

	var awards []Award

	err := conn.Select("id", "awarded_at").Where("awarded_at NOT LIKE ?", "%"+utcSuffix).Find(&awards).Error
	if err != nil {
		return fmt.Errorf("failed to load award times to normalize: %w", err)
	}

	if len(awards) == 0 {
		return nil
	}

	err = conn.Transaction(func(txn *gorm.DB) error {
		for i := range awards {
			award := &awards[i]

			// UpdateColumn keeps updated_at unchanged.
			updateErr := txn.Model(&Award{}).Where("id = ?", award.ID).UpdateColumn("awarded_at", award.AwardedAt.UTC()).Error
			if updateErr != nil {
				return fmt.Errorf("failed to normalize award %d's time: %w", award.ID, updateErr)
			}
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to normalize award times: %w", err)
	}

	return nil
}

// Participating narrows a query on users to those taking part in
// achievements (empty excluded_reason). It can be used as a scope.
func Participating(query *gorm.DB) *gorm.DB {
	return query.Where("users.excluded_reason = ?", "")
}
