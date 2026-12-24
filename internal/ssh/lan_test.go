package ssh_test

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

const nasID = "lan:02:00:00:00:00:01"

var (
	nasIP   = netip.MustParseAddr("192.168.1.40")
	movedIP = netip.MustParseAddr("192.168.1.41")
	homeIP  = netip.MustParseAddr("192.168.1.2")
)

// lanEnv is a Manager with a NAS on the local network, and another machine
// that takes over addresses.
type lanEnv struct {
	m          *ssh.Manager
	st         *store.Store
	nas, other *sshtest.Server

	mu      sync.Mutex
	devices []tailnet.Device
	servers map[string]*sshtest.Server
}

func (e *lanEnv) set(change func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	change()
}

func newLANEnv(t *testing.T) *lanEnv {
	t.Helper()
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "bield.db"), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	synctest.Wait()
	e := &lanEnv{st: st, nas: sshtest.New(), other: sshtest.New()}
	t.Cleanup(e.nas.Close)
	t.Cleanup(e.other.Close)
	e.devices = []tailnet.Device{{ID: nasID, HostName: "nas", IPs: []netip.Addr{nasIP}, Online: true}}
	e.servers = map[string]*sshtest.Server{nasIP.String(): e.nas}
	e.m = ssh.NewManager(ssh.Options{
		KeyDir: t.TempDir(),
		Store:  st,
		Tailnet: func() tailnet.Snapshot {
			return tailnet.Snapshot{Status: &tailnet.Status{Self: tailnet.Device{ID: "bield", OS: "linux", IPs: []netip.Addr{bieldIP}, Online: true}}}
		},
		Dial: sshtest.Route(nil),
		DialLocal: func(ctx context.Context, network, addr string) (net.Conn, error) {
			e.mu.Lock()
			dial := sshtest.Route(e.servers)
			e.mu.Unlock()
			return dial(ctx, network, addr)
		},
		LAN: func() []tailnet.Device {
			e.mu.Lock()
			defer e.mu.Unlock()
			return append([]tailnet.Device(nil), e.devices...)
		},
		LocalAddr: func(netip.Addr) (netip.Addr, bool) { return homeIP, true },
	})
	if err := e.m.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	key, err := e.m.Key()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []*sshtest.Server{e.nas, e.other} {
		s.Authorize(key.PublicKey())
		ok(s)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.m.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return e
}

func (e *lanEnv) setUp(t *testing.T) {
	t.Helper()
	if _, err := e.m.SetUpLAN(t.Context(), nasID, "linux", "alice", 22, admin); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

// trust sets up the NAS and trusts its key, as an admin does.
func (e *lanEnv) trust(t *testing.T) string {
	t.Helper()
	e.setUp(t)
	key := gossh.FingerprintSHA256(e.nas.HostKey())
	if _, err := e.m.TrustHostKey(t.Context(), nasID, key); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	return key
}

func TestLAN_waitsForTrust(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newLANEnv(t)
		e.setUp(t)
		offered := gossh.FingerprintSHA256(e.nas.HostKey())
		// However often it's asked for, Bield doesn't log in, or pin the key.
		for range 2 {
			if _, err := e.m.Exec(t.Context(), nasID, "true"); !errors.Is(err, ssh.ErrHostKeyNew) {
				t.Fatalf("Exec = %v, want ErrHostKeyNew", err)
			}
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if a := e.m.Access()[nasID]; a.State != ssh.StateHostKeyNew || a.HostKey != "" || a.OfferedKey != offered {
			t.Errorf("access = %+v, want %s offered and nothing pinned", a, offered)
		}
		if got := e.nas.Logins(); len(got) != 0 {
			t.Errorf("logins = %q before the key was trusted, want none", got)
		}

		if _, err := e.m.TrustHostKey(t.Context(), nasID, "SHA256:another"); !errors.Is(err, ssh.ErrOfferedKeyChanged) {
			t.Errorf("TrustHostKey of another key = %v, want ErrOfferedKeyChanged", err)
		}
		if _, err := e.m.TrustHostKey(t.Context(), nasID, offered); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if a := e.m.Access()[nasID]; a.State != ssh.StateOK || a.HostKey != offered {
			t.Errorf("access = %+v, want it to work with %s pinned", a, offered)
		}

		// Forgetting the key needs an admin again.
		if _, err := e.m.ResetHostKey(t.Context(), nasID); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if a := e.m.Access()[nasID]; a.State != ssh.StateHostKeyNew || a.HostKey != "" {
			t.Errorf("after a reset, access = %+v, want it to wait for an admin", a)
		}
	})
}

func TestLAN_addresses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newLANEnv(t)
		key := e.trust(t)

		// The NAS gets another address, and its key says it's the same one.
		e.set(func() {
			e.devices[0].IPs = []netip.Addr{movedIP}
			e.servers = map[string]*sshtest.Server{movedIP.String(): e.nas, nasIP.String(): e.other}
		})
		e.nas.Drop()
		synctest.Wait()
		if _, err := e.m.Exec(t.Context(), nasID, "true"); err != nil {
			t.Errorf("Exec at the new address = %v", err)
		}

		// Another machine has the address now, and Bield doesn't log in.
		e.set(func() { e.devices[0].IPs = []netip.Addr{nasIP} })
		e.nas.Drop()
		synctest.Wait()
		if _, err := e.m.Exec(t.Context(), nasID, "true"); !errors.Is(err, ssh.ErrHostKeyChange) {
			t.Errorf("Exec on another machine = %v, want ErrHostKeyChange", err)
		}
		if a := e.m.Access()[nasID]; a.State != ssh.StateHostKeyChanged || a.HostKey != key {
			t.Errorf("access = %+v, want %s still pinned", a, key)
		}
		if got := e.other.Logins(); len(got) != 0 {
			t.Errorf("logins on the other machine = %q, want none", got)
		}
	})
}

func TestLAN_setup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newLANEnv(t)
		s, err := e.m.SetupLAN(nasID, "linux")
		if err != nil || !strings.HasPrefix(s.AuthorizedKey, `from="192.168.1.2",`) {
			t.Errorf("SetupLAN = %q, %v, want a key that only works from Bield's home address", s.AuthorizedKey, err)
		}
		if s, err := e.m.SetupLAN(nasID, "windows"); err != nil || !s.Windows {
			t.Errorf("SetupLAN on Windows = %+v, %v", s, err)
		}
		for _, os := range []string{"", "iOS", "tvOS"} {
			if _, err := e.m.SetupLAN(nasID, os); !errors.Is(err, ssh.ErrBadOS) {
				t.Errorf("SetupLAN(%q) = %v, want ErrBadOS", os, err)
			}
			if _, err := e.m.SetUpLAN(t.Context(), nasID, os, "alice", 22, admin); !errors.Is(err, ssh.ErrBadOS) {
				t.Errorf("SetUpLAN(%q) = %v, want ErrBadOS", os, err)
			}
		}
		if _, err := e.m.SetUpLAN(t.Context(), "lan:02:00:00:00:00:09", "linux", "alice", 22, admin); !errors.Is(err, ssh.ErrNoLANDevice) {
			t.Errorf("SetUpLAN of a device Firewalla doesn't list = %v, want ErrNoLANDevice", err)
		}
		if _, err := e.m.Exec(t.Context(), nasID, "true"); !errors.Is(err, ssh.ErrNotSetUp) {
			t.Errorf("Exec before it's set up = %v, want ErrNotSetUp", err)
		}
		e.set(func() { e.devices[0].Online = false })
		if _, err := e.m.SetupLAN(nasID, "linux"); !errors.Is(err, ssh.ErrOffline) {
			t.Errorf("SetupLAN offline = %v, want ErrOffline", err)
		}
	})
}

func TestLAN_gone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newLANEnv(t)
		e.trust(t)
		if os, err := e.st.LANMachineOS(t.Context()); err != nil || os[nasID] != "linux" {
			t.Errorf("saved systems = %v, %v", os, err)
		}
		// It joins the tailnet, or Firewalla forgets it.
		e.set(func() { e.devices = nil })
		if _, err := e.m.Exec(t.Context(), nasID, "true"); !errors.Is(err, ssh.ErrNoLANDevice) {
			t.Errorf("Exec = %v, want ErrNoLANDevice", err)
		}
		if err := e.m.Remove(t.Context(), nasID); err != nil {
			t.Errorf("Remove = %v, want the access gone", err)
		}
		if os, err := e.st.LANMachineOS(t.Context()); err != nil || len(os) != 0 || len(e.m.Access()) != 0 {
			t.Errorf("left after Remove: %v, %v, %v", os, e.m.Access(), err)
		}
	})
}
