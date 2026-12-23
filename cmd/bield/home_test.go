package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/config"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

const testHomeName = "netdash.home.example.com"

// saveCert puts a certificate for testHomeName where Bield keeps it, so it
// doesn't ask for one, and returns a pool that trusts it.
func saveCert(t *testing.T, dataDir string) *x509.CertPool {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{testHomeName},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	dir := filepath.Join(dataDir, "home-cert")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b := append(bytes.Clone(certPEM), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})...)
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	return pool
}

func TestServe_home(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t, config.Embedded)
	cfg.HomeListen, cfg.HomeName, cfg.CloudflareToken = "127.0.0.1:0", testHomeName, "unused"
	pool := saveCert(t, cfg.DataDir)
	log := startServe(t, cfg, fakeTailnet(tailnet.StateRunning))
	log.waitFor(t, "bield is running")
	addr := regexp.MustCompile(`serving the home network too.* address=(\S+)`).FindStringSubmatch(log.String())
	if addr == nil {
		t.Fatalf("the log doesn't say where the home network is served:\n%s", log)
	}
	client := func(name string) *http.Client {
		return &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: name, MinVersion: tls.VersionTLS12},
		}}
	}
	_, port, err := net.SplitHostPort(addr[1])
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://127.0.0.1:"+port+"/api/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = testHomeName
	res, err := client(testHomeName).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var body bytes.Buffer
	if _, err := body.ReadFrom(res.Body); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || !strings.Contains(body.String(), `"reason":"sign-in"`) {
		t.Errorf("GET /api/me at home = %d %q, want 200 and to sign in", res.StatusCode, &body)
	}
}

func TestAdmin_password(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "data")
	run := func(stdin string, args ...string) (string, error) {
		var stdout, stderr bytes.Buffer
		err := admin(t.Context(), append([]string{args[0], "--data-dir", dir}, args[1:]...), strings.NewReader(stdin), &stdout, &stderr)
		return stdout.String(), err
	}
	const alice = "alice@example.com"
	if _, err := run("a long enough password\n", "set-password", alice); err == nil || !strings.Contains(err.Error(), "no role") {
		t.Errorf("set-password without a role = %v, want an error about the role", err)
	}
	if _, err := run("", "add", alice); err != nil {
		t.Fatal(err)
	}
	if _, err := run("short\n", "set-password", alice); err == nil {
		t.Error("set-password took a short password")
	}
	if out, err := run("a long enough password\n", "set-password", alice); err != nil || !strings.HasPrefix(out, "Set the password of "+alice) {
		t.Errorf("set-password = %q, %v", out, err)
	}
	if out, err := run("", "remove-password", alice); err != nil || !strings.Contains(out, "has no password now") {
		t.Errorf("remove-password = %q, %v", out, err)
	}
	if out, err := run("", "remove-password", alice); err != nil || !strings.Contains(out, "had no password") {
		t.Errorf("remove-password again = %q, %v", out, err)
	}
}
