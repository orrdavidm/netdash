// Package lancert keeps the HTTPS certificate of the name Bield has on the
// home network. It gets one from Let's Encrypt, which checks that the name is
// yours with a DNS record that lancert puts in its Cloudflare zone for a
// moment. Nothing on the internet has to reach Bield for that.
package lancert

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/acme"
)

const (
	// propagation is how long a new DNS record gets to reach all of
	// Cloudflare's name servers before Let's Encrypt looks for it.
	propagation = 20 * time.Second
	// orderTimeout is how long getting a certificate may take.
	orderTimeout = 5 * time.Minute
	// checkEvery is how often the certificate's age is looked at.
	checkEvery = 6 * time.Hour
	// The wait after a failure doubles from retryMin to retryMax, well
	// within Let's Encrypt's limit of 5 failures an hour.
	retryMin = 15 * time.Minute
	retryMax = 6 * time.Hour
)

// The files in Options.Dir.
const (
	accountFile = "account.pem"
	certFile    = "cert.pem" // the certificate chain, then its private key
)

// A DNS puts TXT records in a zone.
type DNS interface {
	// AddTXT adds a TXT record, and returns a function that removes it.
	AddTXT(ctx context.Context, name, value string) (remove func(context.Context) error, err error)
}

// Options configures New.
type Options struct {
	// Name is the name the certificate is for.
	Name string
	// Dir is the directory that keeps the certificate and its keys.
	Dir string
	// DNS changes the records of Name's zone.
	DNS DNS
	// Directory is the ACME server's. Empty is Let's Encrypt's.
	Directory string
	// Client calls the ACME server. Nil is http.DefaultClient.
	Client *http.Client
	// Propagation replaces the wait for a new DNS record, for tests.
	Propagation time.Duration
	// Logger receives what happens to the certificate. Nil discards it.
	Logger *slog.Logger
}

// A Manager gets a certificate, renews it and serves TLS with it.
type Manager struct {
	opts Options
	log  *slog.Logger
	cert atomic.Pointer[tls.Certificate]
}

// New returns a Manager with the certificate in opts.Dir, if there's one.
// Run gets one and keeps it fresh.
func New(opts Options) (*Manager, error) {
	if opts.Directory == "" {
		opts.Directory = acme.LetsEncryptURL
	}
	if opts.Propagation == 0 {
		opts.Propagation = propagation
	}
	m := &Manager{opts: opts, log: opts.Logger}
	if m.log == nil {
		m.log = slog.New(slog.DiscardHandler)
	}
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("make the certificate's directory: %w", err)
	}
	b, err := os.ReadFile(filepath.Join(opts.Dir, certFile))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return m, nil
	case err != nil:
		return nil, fmt.Errorf("read the certificate: %w", err)
	}
	cert, err := parse(b, opts.Name)
	if err != nil {
		// Such as after the name changed. Run gets a new one.
		m.log.Warn("the saved certificate can't be used, so getting a new one", "name", opts.Name, "error", err)
		return m, nil
	}
	m.cert.Store(cert)
	return m, nil
}

// parse reads a certificate and its key, and checks that it's for name.
func parse(b []byte, name string) (*tls.Certificate, error) {
	cert, err := tls.X509KeyPair(b, b)
	if err != nil {
		return nil, err
	}
	if cert.Leaf == nil {
		if cert.Leaf, err = x509.ParseCertificate(cert.Certificate[0]); err != nil {
			return nil, err
		}
	}
	return &cert, cert.Leaf.VerifyHostname(name)
}

// GetCertificate is for a tls.Config. It answers only to the manager's name.
func (m *Manager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	cert := m.cert.Load()
	if cert == nil {
		return nil, errors.New("no certificate for " + m.opts.Name + " yet")
	}
	if err := hello.SupportsCertificate(cert); err != nil {
		return nil, err
	}
	return cert, nil
}

// Listener serves TLS on ln with the certificate.
func (m *Manager) Listener(ln net.Listener) net.Listener {
	return tls.NewListener(ln, &tls.Config{
		GetCertificate: m.GetCertificate,
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1"},
	})
}

// due reports whether it's time to get a certificate at now: when there's
// none, or less than a third of its life is left.
func (m *Manager) due(now time.Time) bool {
	cert := m.cert.Load()
	if cert == nil {
		return true
	}
	life := cert.Leaf.NotAfter.Sub(cert.Leaf.NotBefore)
	return now.After(cert.Leaf.NotAfter.Add(-life / 3))
}

// Run gets a certificate if there's none, and renews it before it expires,
// until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	retry := retryMin
	for {
		wait := checkEvery
		if m.due(time.Now()) {
			m.log.Info("getting an HTTPS certificate from Let's Encrypt", "name", m.opts.Name)
			err := m.Obtain(ctx)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				m.log.Error("get an HTTPS certificate", "name", m.opts.Name, "retry_in", retry, "error", err)
				wait, retry = retry, min(2*retry, retryMax)
			default:
				m.log.Info("got an HTTPS certificate", "name", m.opts.Name, "expires", m.cert.Load().Leaf.NotAfter)
				retry = retryMin
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Obtain gets a new certificate now, saves it and serves it.
func (m *Manager) Obtain(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, orderTimeout)
	defer cancel()
	account, err := m.accountKey()
	if err != nil {
		return err
	}
	client := &acme.Client{Key: account, DirectoryURL: m.opts.Directory, HTTPClient: m.opts.Client, UserAgent: "bield"}
	if _, err := client.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return fmt.Errorf("register with the certificate authority: %w", err)
	}
	order, err := client.AuthorizeOrder(ctx, acme.DomainIDs(m.opts.Name))
	if err != nil {
		return fmt.Errorf("order a certificate: %w", err)
	}
	for _, u := range order.AuthzURLs {
		if err := m.authorize(ctx, client, u); err != nil {
			return err
		}
	}
	if order, err = client.WaitOrder(ctx, order.URI); err != nil {
		return fmt.Errorf("wait for the order: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{m.opts.Name}}, key)
	if err != nil {
		return err
	}
	chain, _, err := client.CreateCertFromOrder(ctx, order, csr, true)
	if err != nil {
		return fmt.Errorf("get the certificate: %w", err)
	}
	var b []byte
	for _, der := range chain {
		b = append(b, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	keyPEM, err := encodeKey(key)
	if err != nil {
		return err
	}
	b = append(b, keyPEM...)
	cert, err := parse(b, m.opts.Name)
	if err != nil {
		return fmt.Errorf("use the certificate: %w", err)
	}
	m.cert.Store(cert)
	return writeFile(filepath.Join(m.opts.Dir, certFile), b)
}

// authorize proves that the name is ours, with a TXT record.
func (m *Manager) authorize(ctx context.Context, client *acme.Client, authzURL string) (err error) {
	authz, err := client.GetAuthorization(ctx, authzURL)
	if err != nil {
		return fmt.Errorf("get the authorization: %w", err)
	}
	if authz.Status == acme.StatusValid {
		return nil
	}
	var chal *acme.Challenge
	for _, c := range authz.Challenges {
		if c.Type == "dns-01" {
			chal = c
		}
	}
	if chal == nil {
		return errors.New("the certificate authority offers no DNS challenge")
	}
	value, err := client.DNS01ChallengeRecord(chal.Token)
	if err != nil {
		return err
	}
	remove, err := m.opts.DNS.AddTXT(ctx, "_acme-challenge."+m.opts.Name, value)
	if err != nil {
		return fmt.Errorf("add the DNS record: %w", err)
	}
	defer func() {
		// Even if ctx ended, so no record is left behind.
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if err := remove(clean); err != nil {
			m.log.Warn("remove the certificate's DNS record", "name", "_acme-challenge."+m.opts.Name, "error", err)
		}
	}()
	select {
	case <-time.After(m.opts.Propagation):
	case <-ctx.Done():
		return ctx.Err()
	}
	if _, err := client.Accept(ctx, chal); err != nil {
		return fmt.Errorf("answer the DNS challenge: %w", err)
	}
	if _, err := client.WaitAuthorization(ctx, authz.URI); err != nil {
		return fmt.Errorf("prove that %s is ours: %w", m.opts.Name, err)
	}
	return nil
}

// accountKey returns the key of the account with the certificate authority,
// and makes one the first time.
func (m *Manager) accountKey() (crypto.Signer, error) {
	path := filepath.Join(m.opts.Dir, accountFile)
	b, err := os.ReadFile(filepath.Clean(path))
	if err == nil {
		block, _ := pem.Decode(b)
		if block == nil {
			return nil, fmt.Errorf("%s holds no key", path)
		}
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		signer, ok := key.(crypto.Signer)
		if !ok {
			return nil, fmt.Errorf("%s holds a key that can't sign", path)
		}
		return signer, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	if b, err = encodeKey(key); err != nil {
		return nil, err
	}
	return key, writeFile(path, b)
}

func encodeKey(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// writeFile replaces the file at path in one step, readable only by this user.
func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
