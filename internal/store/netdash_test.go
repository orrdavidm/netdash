package store_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

// oldNetdash returns the migrations of the first netdash with passwords, which
// were number 22, before Bield had a migration with that number.
func oldNetdash(t *testing.T) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	entries, err := fs.ReadDir(store.Migrations(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries[:21] {
		data, err := fs.ReadFile(store.Migrations(), e.Name())
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = &fstest.MapFile{Data: data}
	}
	passwords, err := os.ReadFile("netdash/0001_passwords.sql")
	if err != nil {
		t.Fatal(err)
	}
	files["0022_passwords.sql"] = &fstest.MapFile{Data: passwords}
	return files
}

func TestOpen_renumbersPasswords(t *testing.T) {
	t.Parallel()
	const login, password = "alice@example.com", "correct horse battery"
	path := filepath.Join(t.TempDir(), "bield.db")
	old := store.OpenOldNetdash(t, path, oldNetdash(t))
	if _, err := old.AddFirstAdmins(t.Context(), []string{login}); err != nil {
		t.Fatal(err)
	}
	if err := old.SetPassword(t.Context(), login, password); err != nil {
		t.Fatal(err)
	}
	secret, _, err := old.NewSession(t.Context(), login, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	closeStore(t, old)

	// Twice, since the second time there must be nothing left to do.
	for range 2 {
		s := openStore(t, path, nil)
		if got, want := userVersion(t, s.DB()), latestVersion(t); got != want {
			t.Errorf("user_version = %d, want %d", got, want)
		}
		if _, err := s.DB().ExecContext(t.Context(), "SELECT digest FROM oidc_sessions"); err != nil {
			t.Errorf("Bield's own migration 22 didn't run: %v", err)
		}
		if got, err := s.CheckPassword(t.Context(), login, password); err != nil || got != login {
			t.Errorf("CheckPassword() = %q, %v, want the password from before", got, err)
		}
		if _, err := s.SessionBySecret(t.Context(), secret, time.Now()); err != nil {
			t.Errorf("SessionBySecret() error = %v, want the session from before", err)
		}
		closeStore(t, s)
	}

	// The backup is as the old netdash left it, so going back to it works.
	backup := rawDB(t, path+".bak")
	if got := userVersion(t, backup); got != 22 {
		t.Errorf("the backup's user_version = %d, want 22", got)
	}
	var tables int
	if err := backup.QueryRowContext(t.Context(),
		"SELECT count(*) FROM sqlite_schema WHERE name IN ('netdash_schema', 'oidc_sessions')").Scan(&tables); err != nil || tables != 0 {
		t.Errorf("the backup has %d of the new tables (%v), want none", tables, err)
	}
}

// A database of Bield's own at version 22 isn't netdash's, and keeps its number.
func TestOpen_fromBield(t *testing.T) {
	t.Parallel()
	for _, version := range []int{21, 22, 23, latestVersion(t)} {
		files := fstest.MapFS{}
		entries, err := fs.ReadDir(store.Migrations(), ".")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries[:version] {
			data, err := fs.ReadFile(store.Migrations(), e.Name())
			if err != nil {
				t.Fatal(err)
			}
			files[e.Name()] = &fstest.MapFile{Data: data}
		}
		path := filepath.Join(t.TempDir(), "bield.db")
		closeStore(t, store.OpenOldNetdash(t, path, files))
		s := openStore(t, path, nil)
		if got, want := userVersion(t, s.DB()), latestVersion(t); got != want {
			t.Errorf("from version %d: user_version = %d, want %d", version, got, want)
		}
		if _, err := s.DB().ExecContext(t.Context(), "SELECT login FROM passwords"); err != nil {
			t.Errorf("from version %d: netdash's tables are missing: %v", version, err)
		}
	}
}
