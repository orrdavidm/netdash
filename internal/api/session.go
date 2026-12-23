package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// sessionCookie holds the secret of a browser that signed in with a password.
// Browsers only take a __Host- cookie over HTTPS, from this very host.
const sessionCookie = "__Host-bield-session"

// homeKey marks a request that came in on the home network listener.
type homeKey struct{}

// OnHomeNetwork returns app, a handler from New, as the home network gets it.
// Neither Tailscale nor OIDC names anyone there, so a caller is who they
// signed in as with a password, an agent with a secret (see lanAgentCaller),
// or else anonymous. The mark is on the request's context, which
// nothing a client sends can change. The listener must serve HTTPS.
func OnHomeNetwork(app http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), homeKey{}, true)))
	})
}

// onHomeNetwork reports whether r came in on the home network listener.
func onHomeNetwork(r *http.Request) bool {
	home, _ := r.Context().Value(homeKey{}).(bool)
	return home
}

// homeHost reports whether hostport is the name that an admin gave Bield on
// the home network, on any port.
func (h *handler) homeHost(hostport string) bool {
	if h.opts.HomeName == "" {
		return false
	}
	u := url.URL{Host: hostport}
	return canonicalHost("", u.Hostname()) == canonicalHost("", h.opts.HomeName)
}

// identifySession says who sent a request that came from the home network: the
// login its session cookie was made for.
func (h *handler) identifySession(r *http.Request) caller {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return caller{level: anyone, reason: ReasonSignIn}
	}
	sess, err := h.opts.Store.SessionBySecret(r.Context(), cookie.Value, time.Now())
	switch {
	case errors.Is(err, store.ErrNoSession):
		return caller{level: anyone, reason: ReasonSignIn}
	case err != nil:
		if r.Context().Err() == nil {
			h.log.Error("look up a session", "error", err)
		}
		return caller{level: anyone, reason: ReasonRoleLookupFailed}
	}
	c := caller{who: &tailnet.Identity{LoginName: sess.Login, DisplayName: sess.Login}, homeSession: sess.ID}
	if c.level, err = h.sessionLevel(r.Context(), sess); err != nil {
		c.level, c.reason = anyone, ReasonRoleLookupFailed
	}
	return c
}

// sessionLevel returns the level of a caller who signed in with a password:
// the role their login was given. That anyone on the tailnet can view Bield
// doesn't matter here, since they aren't on it.
func (h *handler) sessionLevel(ctx context.Context, sess store.Session) (level, error) {
	role, err := h.opts.Store.OwnRole(ctx, sess.Login)
	switch {
	case err != nil:
		if ctx.Err() == nil {
			h.log.Error("look up a caller's role", "login", sess.Login, "error", err)
		}
		return anyone, err
	case role == store.Admin:
		return admins, nil
	case role == store.Viewer:
		return viewers, nil
	}
	return anyone, nil
}

// signIn answers POST /api/session: it checks a login and password, and gives
// the browser a session.
func (h *handler) signIn(w http.ResponseWriter, r *http.Request) {
	// For this address, and then for the whole network, so a guesser can't
	// just change its address.
	if h.tooMany(w, r, h.limits.signIn) {
		return
	}
	if ok, _ := h.limits.signInAll.allow("", time.Now()); !ok {
		w.Header().Set("Retry-After", "5")
		h.deny(w, r, http.StatusTooManyRequests, "too many people are signing in; wait a moment")
		return
	}
	var body SignIn
	if !h.readJSONUpTo(w, r, &body, 8<<10) {
		return
	}
	login, err := h.opts.Store.CheckPassword(r.Context(), body.Login, body.Password)
	switch {
	case errors.Is(err, store.ErrWrongPassword):
		h.log.Warn("refused a sign-in from the home network", "from", limitKey(callerOf(r), r.RemoteAddr))
		h.deny(w, r, http.StatusUnauthorized, "That login and password don't match.")
		return
	case err != nil:
		h.fail(w, r, "check a password", err)
		return
	}
	secret, sess, err := h.opts.Store.NewSession(r.Context(), login, time.Now())
	if err != nil {
		h.fail(w, r, "start a session", err)
		return
	}
	// The session this browser had, if any, is no use to it now.
	if old := callerOf(r).homeSession; old != 0 {
		if err := h.opts.Store.EndSession(r.Context(), old); err != nil {
			h.log.Warn("end the session a new one replaces", "error", err)
		}
	}
	setSessionCookie(w, secret, sess.ExpiresAt)
	h.logEvent(r, store.Event{
		Kind: string(EventKindAccess), Actor: login,
		Message: "Signed in from the home network, at " + limitKey(callerOf(r), r.RemoteAddr),
	})
	w.WriteHeader(http.StatusNoContent)
}

// signOut answers DELETE /api/session: it ends the browser's session.
func (h *handler) signOut(w http.ResponseWriter, r *http.Request) {
	if id := callerOf(r).homeSession; id != 0 {
		if err := h.opts.Store.EndSession(r.Context(), id); err != nil {
			h.fail(w, r, "end a session", err)
			return
		}
	}
	setSessionCookie(w, "", time.Unix(1, 0))
	w.WriteHeader(http.StatusNoContent)
}

func setSessionCookie(w http.ResponseWriter, secret string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: secret, Path: "/", Expires: expires,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}
