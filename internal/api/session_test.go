package api_test

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/oidc"
	"github.com/manasseh-fikadu/bield/internal/store"
)

const (
	homeName = "netdash.home.example.com"
	password = "correct horse battery"
)

// tvIP is a device on the home network.
var tvIP = netip.MustParseAddr("192.168.1.50")

// homeRequest is a request for target from the home network, over HTTPS.
func homeRequest(t *testing.T, method, target, body string, cookies ...*http.Cookie) *http.Request {
	t.Helper()
	req := newRequestBody(t, method, target, tvIP, strings.NewReader(body))
	req.Host, req.TLS = homeName, &tls.ConnectionState{}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return req
}

// homeApp returns the app on the tailnet and on the home network, where alice
// and bob have a password.
func homeApp(t *testing.T) (st *store.Store, tailnet, home http.Handler) {
	t.Helper()
	opts := withTailnet(t, testTailnet(), api.Options{HomeName: homeName})
	for _, login := range []string{alice, bob} {
		if err := opts.Store.SetPassword(t.Context(), login, password); err != nil {
			t.Fatal(err)
		}
	}
	app := api.New(opts)
	return opts.Store, app, api.OnHomeNetwork(app)
}

func signIn(t *testing.T, home http.Handler, login string) *http.Cookie {
	t.Helper()
	rec := serve(home, homeRequest(t, http.MethodPost, "/api/session", `{"login":"`+login+`","password":"`+password+`"}`))
	if rec.Code != http.StatusNoContent || len(rec.Result().Cookies()) != 1 {
		t.Fatalf("sign in as %s = %d %q, want 204 and a cookie", login, rec.Code, rec.Body)
	}
	return rec.Result().Cookies()[0]
}

func TestSession(t *testing.T) {
	t.Parallel()
	_, _, home := homeApp(t)
	if got, want := getMe(t, home, homeRequest(t, http.MethodGet, "/api/me", "")), (api.Me{Reason: api.ReasonSignIn}); got != want {
		t.Errorf("before signing in, GET /api/me = %+v, want %+v", got, want)
	}

	cookie := signIn(t, home, alice)
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || cookie.Domain != "" {
		t.Errorf("the session's cookie is %v, want it Secure, HttpOnly, SameSite=Strict and for this host only", cookie)
	}
	want := api.Me{SignedIn: true, Login: alice, Name: alice, Role: api.RoleAdmin, Session: true}
	if got := getMe(t, home, homeRequest(t, http.MethodGet, "/api/me", "", cookie)); got != want {
		t.Errorf("GET /api/me = %+v, want %+v", got, want)
	}
	// An admin in person: tokens and roles are theirs to change.
	if rec := serve(home, homeRequest(t, http.MethodGet, "/api/tokens", "", cookie)); rec.Code != http.StatusOK {
		t.Errorf("GET /api/tokens = %d, want 200", rec.Code)
	}
	viewer := signIn(t, home, bob)
	if rec := serve(home, homeRequest(t, http.MethodGet, "/api/tokens", "", viewer)); rec.Code != http.StatusForbidden {
		t.Errorf("GET /api/tokens as a viewer = %d, want 403", rec.Code)
	}

	if rec := serve(home, homeRequest(t, http.MethodDelete, "/api/session", "", cookie)); rec.Code != http.StatusNoContent {
		t.Errorf("sign out = %d, want 204", rec.Code)
	}
	if got := getMe(t, home, homeRequest(t, http.MethodGet, "/api/me", "", cookie)); got.SignedIn {
		t.Errorf("after signing out, GET /api/me = %+v, want anonymous", got)
	}
}

// The two ways in don't mix: a cookie means nothing on the tailnet, and a
// tailnet address means nothing on the home network.
func TestSession_doorsApart(t *testing.T) {
	t.Parallel()
	_, tailnet, home := homeApp(t)
	cookie := signIn(t, home, alice)

	req := homeRequest(t, http.MethodGet, "/api/me", "", cookie)
	req.RemoteAddr = netip.AddrPortFrom(strangerIP, 40000).String()
	req.Host = bieldHost
	if got := getMe(t, tailnet, req); got.SignedIn {
		t.Errorf("alice's cookie from a stranger on the tailnet = %+v, want anonymous", got)
	}
	req = homeRequest(t, http.MethodGet, "/api/me", "", cookie)
	req.RemoteAddr = netip.AddrPortFrom(phoneIP, 40000).String()
	req.Host = bieldHost
	if got := getMe(t, tailnet, req); got.Login != bob || got.Session {
		t.Errorf("alice's cookie from bob's phone on the tailnet = %+v, want bob", got)
	}
	req = homeRequest(t, http.MethodGet, "/api/me", "")
	req.RemoteAddr = netip.AddrPortFrom(laptopIP, 40000).String()
	if got := getMe(t, home, req); got.SignedIn {
		t.Errorf("alice's tailnet address on the home network = %+v, want anonymous", got)
	}
}

func TestSession_refused(t *testing.T) {
	t.Parallel()
	_, tailnet, home := homeApp(t)
	cookie := signIn(t, home, alice)
	good := `{"login":"` + alice + `","password":"` + password + `"}`
	for _, tt := range []struct {
		name string
		h    http.Handler
		req  func() *http.Request
		want int
	}{
		{"another host at home", home, func() *http.Request {
			r := homeRequest(t, http.MethodGet, "/api/me", "", cookie)
			r.Host = "evil.example.com"
			return r
		}, http.StatusMisdirectedRequest},
		{"the tailnet's name at home", home, func() *http.Request {
			r := homeRequest(t, http.MethodGet, "/api/me", "", cookie)
			r.Host = bieldHost
			return r
		}, http.StatusMisdirectedRequest},
		{"the address at home", home, func() *http.Request {
			r := homeRequest(t, http.MethodGet, "/api/me", "", cookie)
			r.Host = "192.168.1.10"
			return r
		}, http.StatusMisdirectedRequest},
		{"signing in without the header", home, func() *http.Request {
			r := homeRequest(t, http.MethodPost, "/api/session", good)
			r.Header.Del(api.CSRFHeader)
			return r
		}, http.StatusForbidden},
		{"a change without the header", home, func() *http.Request {
			r := homeRequest(t, http.MethodPatch, "/api/settings", "{}", cookie)
			r.Header.Del(api.CSRFHeader)
			return r
		}, http.StatusForbidden},
		{"another site's WebSocket", home, func() *http.Request {
			r := homeRequest(t, http.MethodGet, "/api/devices/laptop/terminal", "", cookie)
			r.Header.Set("Connection", "Upgrade")
			r.Header.Set("Upgrade", "websocket")
			r.Header.Set("Origin", "https://evil.example.com")
			return r
		}, http.StatusForbidden},
		{"the dashboard without signing in", home, func() *http.Request {
			return homeRequest(t, http.MethodGet, "/api/snapshot", "")
		}, http.StatusForbidden},
		{"a made-up cookie", home, func() *http.Request {
			r := homeRequest(t, http.MethodGet, "/api/snapshot", "")
			r.Header.Set("Cookie", cookie.Name+"=guess")
			return r
		}, http.StatusForbidden},
		{"signing in on the tailnet", tailnet, func() *http.Request {
			return newRequestBody(t, http.MethodPost, "/api/session", laptopIP, strings.NewReader(good))
		}, http.StatusNotFound},
	} {
		if rec := serve(tt.h, tt.req()); rec.Code != tt.want {
			t.Errorf("%s = %d %q, want %d", tt.name, rec.Code, rec.Body, tt.want)
		}
	}
	// The home name is only for the home network.
	r := newRequest(t, http.MethodGet, "/api/me", laptopIP)
	r.Host = homeName
	if rec := serve(tailnet, r); rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("GET /api/me at the home name on the tailnet = %d, want 421", rec.Code)
	}
}

// A role that changes applies to a session that's open already, and letting
// anyone on the tailnet view Bield lets no one at home in.
func TestSession_role(t *testing.T) {
	t.Parallel()
	st, _, home := homeApp(t)
	cookie := signIn(t, home, bob)
	if _, err := st.SetRole(t.Context(), bob, store.Admin); err != nil {
		t.Fatal(err)
	}
	if got := getMe(t, home, homeRequest(t, http.MethodGet, "/api/me", "", cookie)); got.Role != api.RoleAdmin {
		t.Errorf("once bob is an admin, GET /api/me = %+v", got)
	}
	if _, err := st.SetWhoCanView(t.Context(), store.Tailnet); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RemoveUser(t.Context(), bob); err != nil {
		t.Fatal(err)
	}
	if got := getMe(t, home, homeRequest(t, http.MethodGet, "/api/me", "", cookie)); got.SignedIn || got.Role != "" {
		t.Errorf("once bob has no role, GET /api/me = %+v, want anonymous", got)
	}
}

func TestSession_guessing(t *testing.T) {
	t.Parallel()
	_, _, home := homeApp(t)
	var last *httptest.ResponseRecorder
	for range 6 {
		last = serve(home, homeRequest(t, http.MethodPost, "/api/session", `{"login":"`+alice+`","password":"wrong"}`))
		if last.Code == http.StatusTooManyRequests {
			break
		}
		if last.Code != http.StatusUnauthorized || len(last.Result().Cookies()) != 0 {
			t.Fatalf("a wrong password = %d with cookies %v, want 401 and none", last.Code, last.Result().Cookies())
		}
	}
	if last.Code != http.StatusTooManyRequests || last.Header().Get("Retry-After") == "" {
		t.Errorf("the 6th guess = %d, want 429 with Retry-After", last.Code)
	}
}

// With OIDC on for the tailnet, the home network still takes only passwords.
func TestSession_besideOIDC(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"oidc", "both"} {
		p := &testOIDC{id: oidc.Identity{Login: "oidc:user", Role: "admin", Expires: time.Now().Add(time.Hour)}}
		opts := withTailnet(t, testTailnet(), api.Options{
			HomeName: homeName, AuthMode: mode, OIDC: p, OIDCPublicURL: "https://ui.example.org",
		})
		if err := opts.Store.SetPassword(t.Context(), bob, password); err != nil {
			t.Fatal(err)
		}
		app := api.New(opts)
		home := api.OnHomeNetwork(app)

		provider := &http.Cookie{Name: oidc.SessionCookie, Value: "session", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
		if got, want := getMe(t, home, homeRequest(t, http.MethodGet, "/api/me", "", provider)), (api.Me{Reason: api.ReasonSignIn}); got != want {
			t.Errorf("%s: GET /api/me at home with OIDC's cookie = %+v, want %+v", mode, got, want)
		}
		if rec := serve(home, homeRequest(t, http.MethodGet, "/api/snapshot", "", provider)); rec.Code != http.StatusForbidden {
			t.Errorf("%s: GET /api/snapshot at home with OIDC's cookie = %d, want 403", mode, rec.Code)
		}
		if rec := serve(home, homeRequest(t, http.MethodGet, "/auth/oidc/login", "")); rec.Code != http.StatusMisdirectedRequest {
			t.Errorf("%s: GET /auth/oidc/login at home = %d, want 421", mode, rec.Code)
		}

		cookie := signIn(t, home, bob)
		want := api.Me{SignedIn: true, Login: bob, Name: bob, Role: api.RoleViewer, Session: true}
		if got := getMe(t, home, homeRequest(t, http.MethodGet, "/api/me", "", cookie)); got != want {
			t.Errorf("%s: GET /api/me signed in at home = %+v, want %+v", mode, got, want)
		}
		if rec := serve(home, homeRequest(t, http.MethodGet, "/api/snapshot", "", cookie)); rec.Code != http.StatusOK {
			t.Errorf("%s: GET /api/snapshot signed in at home = %d, want 200", mode, rec.Code)
		}

		// And the home network's cookie is worth nothing on the tailnet.
		r := newRequest(t, http.MethodGet, "/api/snapshot", laptopIP)
		r.Host = "ui.example.org"
		r.Header.Set(api.CSRFHeader, "browser")
		r.AddCookie(cookie)
		if rec := serve(app, r); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: GET /api/snapshot on the tailnet with the home cookie = %d, want 401", mode, rec.Code)
		}
	}
}
