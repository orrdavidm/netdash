package store_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
)

const goodPassword = "correct horse battery"

func passwordStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "bield.db"), store.Options{NoPrune: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for login, role := range map[string]store.Role{"alice@example.com": store.Admin, "bob@example.com": store.Viewer} {
		if _, err := st.SetRole(t.Context(), login, role); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func TestPasswords(t *testing.T) {
	t.Parallel()
	st, ctx := passwordStore(t), t.Context()
	if err := st.SetPassword(ctx, "bob@example.com", goodPassword); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name, login, password string
		want                  error
	}{
		{"right", "bob@example.com", goodPassword, nil},
		{"another case", "Bob@Example.com", goodPassword, nil},
		{"wrong", "bob@example.com", goodPassword + "!", store.ErrWrongPassword},
		{"empty", "bob@example.com", "", store.ErrWrongPassword},
		{"no password set", "alice@example.com", "", store.ErrWrongPassword},
		{"unknown login", "eve@example.com", goodPassword, store.ErrWrongPassword},
		{"too long", "bob@example.com", strings.Repeat("a", store.MaxPasswordBytes+1), store.ErrWrongPassword},
	} {
		login, err := st.CheckPassword(ctx, tt.login, tt.password)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: CheckPassword() error = %v, want %v", tt.name, err, tt.want)
		}
		if tt.want == nil && login != "bob@example.com" {
			t.Errorf("%s: CheckPassword() = %q, want the login as it was given its role", tt.name, login)
		}
	}

	if err := st.SetPassword(ctx, "eve@example.com", goodPassword); !errors.Is(err, store.ErrNoRole) {
		t.Errorf("SetPassword() for a login without a role = %v, want ErrNoRole", err)
	}
	if err := st.SetPassword(ctx, "bob@example.com", "short"); err == nil {
		t.Error("SetPassword() took a short password")
	}
}

// Every way of taking access away ends the sessions too.
func TestSessions_end(t *testing.T) {
	t.Parallel()
	const bob = "bob@example.com"
	for _, tt := range []struct {
		name string
		end  func(st *store.Store, id int64) error
	}{
		{"signed out", func(st *store.Store, id int64) error { return st.EndSession(t.Context(), id) }},
		{"new password", func(st *store.Store, _ int64) error { return st.SetPassword(t.Context(), bob, "another long password") }},
		{"password removed", func(st *store.Store, _ int64) error { _, err := st.RemovePassword(t.Context(), bob); return err }},
		{"role removed", func(st *store.Store, _ int64) error { _, err := st.RemoveUser(t.Context(), bob); return err }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st, now := passwordStore(t), time.Now()
			if err := st.SetPassword(t.Context(), bob, goodPassword); err != nil {
				t.Fatal(err)
			}
			secret, sess, err := st.NewSession(t.Context(), bob, now)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := st.SessionBySecret(t.Context(), secret, now); err != nil || got.Login != bob {
				t.Fatalf("SessionBySecret() = %+v, %v, want bob's", got, err)
			}
			if _, err := st.SessionBySecret(t.Context(), secret, now.Add(store.SessionLifetime)); !errors.Is(err, store.ErrNoSession) {
				t.Errorf("SessionBySecret() once it expired = %v, want ErrNoSession", err)
			}
			if err := tt.end(st, sess.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := st.SessionBySecret(t.Context(), secret, now); !errors.Is(err, store.ErrNoSession) {
				t.Errorf("SessionBySecret() = %v, want ErrNoSession", err)
			}
			if _, err := st.Session(t.Context(), sess.ID, now); !errors.Is(err, store.ErrNoSession) {
				t.Errorf("Session() = %v, want ErrNoSession", err)
			}
		})
	}

	// A role given back doesn't bring the old password back.
	st := passwordStore(t)
	if err := st.SetPassword(t.Context(), bob, goodPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RemoveUser(t.Context(), bob); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetRole(t.Context(), bob, store.Admin); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CheckPassword(t.Context(), bob, goodPassword); !errors.Is(err, store.ErrWrongPassword) {
		t.Errorf("CheckPassword() after the role came back = %v, want ErrWrongPassword", err)
	}
}
