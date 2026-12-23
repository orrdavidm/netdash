package lancert_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/lancert"
)

func TestCloudflare(t *testing.T) {
	t.Parallel()
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
			return
		}
		calls = append(calls, r.Method+" "+r.URL.String())
		result := `[]`
		switch {
		case r.URL.Query().Get("name") == "example.com":
			result = `[{"id":"zone1"}]`
		case r.Method == http.MethodPost:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["type"] != "TXT" || body["content"] != `"value"` {
				t.Errorf("the new record is %v, %v", body, err)
			}
			result = `{"id":"rec1"}`
		}
		_, _ = w.Write([]byte(`{"success":true,"errors":[],"result":` + result + `}`))
	}))
	defer srv.Close()

	remove, err := lancert.Cloudflare{Token: "secret", API: srv.URL}.AddTXT(t.Context(), "_acme-challenge.a.example.com", "value")
	if err != nil {
		t.Fatal(err)
	}
	if err := remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"GET /zones?name=_acme-challenge.a.example.com", "GET /zones?name=a.example.com", "GET /zones?name=example.com",
		"POST /zones/zone1/dns_records", "DELETE /zones/zone1/dns_records/rec1",
	}
	if !slices.Equal(calls, want) {
		t.Errorf("calls = %q, want %q", calls, want)
	}

	if _, err := (lancert.Cloudflare{Token: "secret", API: srv.URL}).AddTXT(t.Context(), "a.other.org", "v"); err == nil || !strings.Contains(err.Error(), "can't see a zone") {
		t.Errorf("AddTXT() in no zone = %v, want an error about the zone", err)
	}
	if _, err := (lancert.Cloudflare{Token: "nope", API: srv.URL}).AddTXT(t.Context(), "a.example.com", "v"); err == nil || !strings.Contains(err.Error(), "Authentication error") {
		t.Errorf("AddTXT() with a bad token = %v, want Cloudflare's error", err)
	}
}

type fakeDNS struct{ added, removed int }

func (d *fakeDNS) AddTXT(context.Context, string, string) (func(context.Context) error, error) {
	d.added++
	return func(context.Context) error { d.removed++; return nil }, nil
}

// TestObtain gets a real certificate from an ACME server for tests, such as
// Pebble with PEBBLE_VA_ALWAYS_VALID=1, if BIELD_TEST_ACME names one.
func TestObtain(t *testing.T) {
	t.Parallel()
	dir := os.Getenv("BIELD_TEST_ACME")
	if dir == "" {
		t.Skip("BIELD_TEST_ACME names no ACME server")
	}
	dns := &fakeDNS{}
	opts := lancert.Options{
		Name: "netdash.home.example.com", Dir: t.TempDir(), DNS: dns, Directory: dir,
		Client: insecureClient(), Propagation: time.Millisecond,
	}
	m, err := lancert.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	// Twice, as a renewal does, with the account of the first time.
	for range 2 {
		if err := m.Obtain(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if dns.added == 0 || dns.added != dns.removed {
		t.Errorf("%d records added and %d removed, want as many", dns.added, dns.removed)
	}
	again, err := lancert.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if cert, err := again.GetCertificate(hello(opts.Name)); err != nil || cert.Leaf.VerifyHostname(opts.Name) != nil {
		t.Errorf("after a restart, GetCertificate() = %v, want the saved one", err)
	}
	if _, err := again.GetCertificate(hello("other.example.com")); err == nil {
		t.Error("GetCertificate() answered to another name")
	}
}
