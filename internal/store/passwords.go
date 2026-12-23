package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// SessionLifetime is how long a browser stays signed in with a password.
const SessionLifetime = 7 * 24 * time.Hour

// How long a password may be: at least enough characters that guessing one
// over the network is hopeless, and at most enough bytes for any passphrase.
const (
	MinPasswordRunes = 12
	MaxPasswordBytes = 1024
)

var (
	// ErrWrongPassword means the login has no password, or another one. It
	// doesn't say which.
	ErrWrongPassword = errors.New("wrong login or password")
	// ErrNoRole means a login can't have a password, since it has no role.
	ErrNoRole = errors.New("this login has no role in Bield, so give it one first")
	// ErrNoSession means a session doesn't exist, expired or was ended.
	ErrNoSession = errors.New("no such session")
)

// The cost of a password's hash, as RFC 9106 recommends for a server that
// can't spare 2 GiB: 64 MiB, 3 passes and 4 lanes.
const (
	argonTime    = 3
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 4
	argonKeyLen  = 32
	argonSaltLen = 16
)

// argonSlots bounds how many passwords are hashed at once, and so the memory
// that a burst of sign-ins can take.
var argonSlots = make(chan struct{}, 2)

// A Session is a browser that signed in with a password.
type Session struct {
	ID        int64
	Login     string
	ExpiresAt time.Time
}

// SetPassword sets the password that login signs in with on the home network,
// and ends the sessions it had. It returns ErrNoRole if login has no role.
func (s *Store) SetPassword(ctx context.Context, login, password string) error {
	login, err := CleanLogin(login)
	if err != nil {
		return err
	}
	switch {
	case utf8.RuneCountInString(password) < MinPasswordRunes:
		return fmt.Errorf("the password must have at least %d characters", MinPasswordRunes)
	case len(password) > MaxPasswordBytes:
		return fmt.Errorf("the password can't be longer than %d bytes", MaxPasswordBytes)
	}
	hashed, err := hashPassword(ctx, password)
	if err != nil {
		return err
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		role, err := roleIn(ctx, tx, login)
		if err != nil {
			return err
		}
		if role == "" {
			return ErrNoRole
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO passwords (login, hash, set_at) VALUES (?, ?, ?)
			ON CONFLICT (login) DO UPDATE SET hash = excluded.hash, set_at = excluded.set_at`,
			login, hashed, time.Now().UnixMilli()); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE login = ?", login)
		return err
	})
	if err != nil {
		return fmt.Errorf("set the password of %s: %w", login, err)
	}
	return nil
}

// RemovePassword takes login's password away and ends its sessions, and
// reports whether it had one.
func (s *Store) RemovePassword(ctx context.Context, login string) (bool, error) {
	login, err := CleanLogin(login)
	if err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, "DELETE FROM passwords WHERE login = ?", login)
	if err != nil {
		return false, fmt.Errorf("remove the password of %s: %w", login, err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CheckPassword returns login as Bield has it if password is its password,
// and ErrWrongPassword otherwise. It takes as long for a login that doesn't
// exist as for a wrong password, so it can't be used to find logins.
func (s *Store) CheckPassword(ctx context.Context, login, password string) (string, error) {
	var name, stored string
	err := s.db.QueryRowContext(ctx, "SELECT login, hash FROM passwords WHERE login = ?", strings.TrimSpace(login)).Scan(&name, &stored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		stored = ""
	case err != nil:
		return "", fmt.Errorf("look up a password: %w", err)
	}
	if len(password) > MaxPasswordBytes {
		return "", ErrWrongPassword
	}
	ok, err := passwordMatches(ctx, stored, password)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrWrongPassword
	}
	return name, nil
}

// NewSession signs login in until SessionLifetime after now. It returns the
// secret for the browser's cookie, which the store doesn't keep.
func (s *Store) NewSession(ctx context.Context, login string, now time.Time) (string, Session, error) {
	secret := rand.Text() + rand.Text()
	sess := Session{Login: login, ExpiresAt: time.UnixMilli(now.Add(SessionLifetime).UnixMilli())}
	err := s.db.QueryRowContext(ctx,
		"INSERT INTO sessions (token_hash, login, created_at, expires_at) VALUES (?, ?, ?, ?) RETURNING id",
		hash(secret), login, now.UnixMilli(), sess.ExpiresAt.UnixMilli()).Scan(&sess.ID)
	if err != nil {
		return "", Session{}, fmt.Errorf("start a session: %w", err)
	}
	return secret, sess, nil
}

// SessionBySecret returns the session whose cookie holds secret, if it's
// good at now, or ErrNoSession.
func (s *Store) SessionBySecret(ctx context.Context, secret string, now time.Time) (Session, error) {
	return s.sessionWhere(ctx, "token_hash = ?", hash(secret), now)
}

// Session returns the session with id, if it's good at now, or ErrNoSession.
func (s *Store) Session(ctx context.Context, id int64, now time.Time) (Session, error) {
	return s.sessionWhere(ctx, "id = ?", id, now)
}

func (s *Store) sessionWhere(ctx context.Context, where string, arg any, now time.Time) (Session, error) {
	var (
		sess    Session
		expires int64
	)
	err := s.db.QueryRowContext(ctx, "SELECT id, login, expires_at FROM sessions WHERE "+where+" AND expires_at > ?",
		arg, now.UnixMilli()).Scan(&sess.ID, &sess.Login, &expires)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Session{}, ErrNoSession
	case err != nil:
		return Session{}, fmt.Errorf("look up a session: %w", err)
	}
	sess.ExpiresAt = time.UnixMilli(expires)
	return sess, nil
}

// EndSession signs the browser with the session id out.
func (s *Store) EndSession(ctx context.Context, id int64) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", id); err != nil {
		return fmt.Errorf("end a session: %w", err)
	}
	return nil
}

func argonKey(ctx context.Context, password string, salt []byte, passes, memory uint32, threads uint8) ([]byte, error) {
	select {
	case argonSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-argonSlots }()
	return argon2.IDKey([]byte(password), salt, passes, memory, threads, argonKeyLen), nil
}

// hashPassword returns password's hash in the usual format for argon2id, with
// the salt and the cost in it.
func hashPassword(ctx context.Context, password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	_, _ = rand.Read(salt) // It never fails.
	key, err := argonKey(ctx, password, salt, argonTime, argonMemory, argonThreads)
	if err != nil {
		return "", err
	}
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64(salt), b64(key)), nil
}

// passwordMatches reports whether password is the one hashed into stored. If
// stored is "", it does the same work and says no.
func passwordMatches(ctx context.Context, stored, password string) (bool, error) {
	if stored == "" {
		_, err := argonKey(ctx, password, make([]byte, argonSaltLen), argonTime, argonMemory, argonThreads)
		return false, err
	}
	var (
		version        int
		memory, passes uint32
		threads        uint8
	)
	parts := strings.Split(stored, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("a stored password has an unknown format")
	}
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("a stored password has an unknown version")
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &passes, &threads); err != nil {
		return false, fmt.Errorf("read a stored password: %w", err)
	}
	salt, saltErr := base64.RawStdEncoding.DecodeString(parts[4])
	want, wantErr := base64.RawStdEncoding.DecodeString(parts[5])
	if err := errors.Join(saltErr, wantErr); err != nil {
		return false, fmt.Errorf("read a stored password: %w", err)
	}
	got, err := argonKey(ctx, password, salt, passes, memory, threads)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
