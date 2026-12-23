package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"testing"
	"time"
)

// Hooks for the store_test package.

const (
	PruneInterval = pruneInterval
	CheckHistory  = checkHistory
)

// OpenWith is Open with its migrations read from files instead of the embedded ones.
func OpenWith(ctx context.Context, path string, opts Options, files fs.FS) (*Store, error) {
	return open(ctx, path, opts, files, true)
}

// OpenOldNetdash opens the database at path with only the migrations in files,
// as a Bield, or a netdash from before it numbered its own apart, would.
func OpenOldNetdash(t *testing.T, path string, files fs.FS) *Store {
	t.Helper()
	s, err := open(t.Context(), path, Options{NoPrune: true}, files, false)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Migrations returns the embedded migration files.
func Migrations() fs.FS { return migrationFiles() }

// DB returns the store's connection pool.
func (s *Store) DB() *sql.DB { return s.db }

// ApplyFrom applies the migrations in files after version from, as Open does
// once it has read the database's version.
func (s *Store) ApplyFrom(ctx context.Context, files fs.FS, from int) error {
	migrations, err := loadMigrations(files)
	if err != nil {
		return err
	}
	_, err = s.upgrade(ctx, migrations[from:])
	return err
}

// RetentionQueries returns the queries that delete expired history, by the
// table and its place in the list.
func RetentionQueries() map[string]string {
	queries := make(map[string]string, len(retention))
	for i, r := range retention {
		queries[fmt.Sprintf("%s %d", r.table, i)] = r.query
	}
	return queries
}

// Prune deletes what has expired at now, as the store does once an hour.
func (s *Store) Prune(ctx context.Context, now time.Time) { s.prune(ctx, now) }
