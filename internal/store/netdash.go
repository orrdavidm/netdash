package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
)

// netdash is a modified Bield, and gets Bield's changes by merging them. Its
// own tables are in netdash/, numbered apart from Bield's migrations, so a new
// one of Bield's never has a number that netdash took. netdash_schema has the
// number of the last one a database has had.

//go:embed netdash/*.sql
var netdashEmbedded embed.FS

// oldPasswords is the version of Bield's schema that the first netdash with
// passwords gave its databases. Bield's own migration with that number makes
// other tables.
const oldPasswords = 22

// queryer is a *sql.DB or a *sql.Tx.
type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func hasTable(ctx context.Context, q queryer, name string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?", name).Scan(&n)
	return n > 0, err
}

// bieldVersion returns the number of the last of Bield's migrations that the
// database has had, and whether netdash's passwords had taken the number after
// it, so PRAGMA user_version is one too high.
func bieldVersion(ctx context.Context, q queryer) (version int, renumber bool, err error) {
	if err := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, false, err
	}
	if version != oldPasswords {
		return version, false, nil
	}
	passwords, err := hasTable(ctx, q, "passwords")
	if err != nil || !passwords {
		return version, false, err
	}
	// Bield's migration 22 makes this one.
	oidc, err := hasTable(ctx, q, "oidc_sessions")
	if err != nil || oidc {
		return version, false, err
	}
	return version - 1, true, nil
}

const createNetdashSchema = `CREATE TABLE IF NOT EXISTS netdash_schema (version INTEGER NOT NULL) STRICT`

func setNetdashVersion(ctx context.Context, tx *sql.Tx, version int) error {
	for _, q := range []string{createNetdashSchema, "DELETE FROM netdash_schema"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO netdash_schema (version) VALUES (?)", version)
	return err
}

func netdashVersion(ctx context.Context, q queryer) (int, error) {
	exists, err := hasTable(ctx, q, "netdash_schema")
	if err != nil || !exists {
		return 0, err
	}
	var version int
	err = q.QueryRowContext(ctx, "SELECT version FROM netdash_schema").Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return version, err
}

// migrateNetdash applies the migrations of netdash's own that the database
// hasn't had yet, all in one transaction. They only add tables, so there's no
// backup.
func (s *Store) migrateNetdash(ctx context.Context) error {
	// They refer to Bield's tables, which a test's own migrations may not make.
	if ok, err := hasTable(ctx, s.db, "roles"); err != nil || !ok {
		return err
	}
	files, err := fs.Sub(netdashEmbedded, "netdash")
	if err != nil {
		return err
	}
	migrations, err := loadMigrations(files)
	if err != nil {
		return err
	}
	version, err := netdashVersion(ctx, s.db)
	if err != nil {
		return err
	}
	switch {
	case version > len(migrations):
		return fmt.Errorf("%w (netdash's schema version %d, but this one only knows up to %d)", ErrNewerSchema, version, len(migrations))
	case version == len(migrations):
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// After a successful Commit, Rollback does nothing.
	defer func() { _ = tx.Rollback() }()
	// Another process may have applied them since.
	if version, err = netdashVersion(ctx, tx); err != nil {
		return err
	}
	for _, m := range migrations {
		if m.version <= version {
			continue
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("netdash migration %s: %w", m.name, err)
		}
		if err := setNetdashVersion(ctx, tx, m.version); err != nil {
			return fmt.Errorf("netdash migration %s: %w", m.name, err)
		}
	}
	return tx.Commit()
}
