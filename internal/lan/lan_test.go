package lan_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/lan"
)

const devicesBody = `[
  {"id": "AA:BB:CC:DD:EE:01", "gid": "box-1", "ip": "192.168.1.20", "ipReserved": true,
   "name": " Living room TV ", "macVendor": "LG Electronics", "online": true,
   "lastSeen": "1647832113.571", "network": {"id": "n1", "name": "Home"}, "group": {"id": "g1", "name": "Media"}},
  {"id": "aa:bb:cc:dd:ee:02", "gid": "box-1", "ip": "192.168.1.21", "name": "printer",
   "online": false, "lastSeen": 1647832000, "network": null, "group": null},
  {"id": "not-a-mac", "gid": "box-1", "ip": "10.0.0.9", "name": "VPN client", "online": true},
  {"id": "AA:BB:CC:DD:EE:01", "gid": "box-2", "ip": "192.168.2.20", "name": "seen twice", "online": true},
  {"id": "mac:aa:bb:cc:dd:ee:03", "gid": "box-1", "ip": "", "name": "no address", "online": false, "lastSeen": null}
]`

func TestMSPDevices(t *testing.T) {
	var gotAuth, gotPath string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		_, _ = w.Write([]byte(devicesBody))
	}))
	defer srv.Close()
	msp := lan.NewMSP(strings.TrimPrefix(srv.URL, "https://"), "secret", srv.Client())

	got, err := msp.Devices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Token secret" || gotPath != "/v2/devices" {
		t.Errorf("request = %q %q, want the token on /v2/devices", gotAuth, gotPath)
	}
	want := []lan.Device{
		{
			MAC: "aa:bb:cc:dd:ee:01", IP: netip.MustParseAddr("192.168.1.20"), Name: "Living room TV",
			Vendor: "LG Electronics", Online: true, LastSeen: time.Unix(1647832113, 571e6).UTC(),
			Network: "Home", Group: "Media", Box: "box-1", IPReserved: true,
		},
		{
			MAC: "aa:bb:cc:dd:ee:02", IP: netip.MustParseAddr("192.168.1.21"), Name: "printer",
			LastSeen: time.Unix(1647832000, 0).UTC(), Box: "box-1",
		},
		{MAC: "aa:bb:cc:dd:ee:03", Name: "no address", Box: "box-1"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d devices, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		g, w := got[i], want[i]
		// Fractions of a second come through a float.
		if d := g.LastSeen.Sub(w.LastSeen); d > time.Millisecond || d < -time.Millisecond {
			t.Errorf("device %d LastSeen = %v, want %v", i, g.LastSeen, w.LastSeen)
		}
		g.LastSeen, w.LastSeen = time.Time{}, time.Time{}
		if g != w {
			t.Errorf("device %d = %+v, want %+v", i, g, w)
		}
	}
}

func TestMSPErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"bad token", http.StatusUnauthorized, `{}`, "refused the token"},
		{"server error", http.StatusBadGateway, ``, "502"},
		{"not JSON", http.StatusOK, `<html>`, "read Firewalla's devices"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, err := lan.NewMSP(strings.TrimPrefix(srv.URL, "https://"), "secret", srv.Client()).Devices(t.Context())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one that says %q", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Errorf("err = %v, which gives the token away", err)
			}
		})
	}
}

func TestCleanMAC(t *testing.T) {
	for in, want := range map[string]string{
		"AA:BB:CC:DD:EE:FF":     "aa:bb:cc:dd:ee:ff",
		"aa-bb-cc-dd-ee-ff":     "aa:bb:cc:dd:ee:ff",
		"mac:AA:BB:CC:DD:EE:FF": "aa:bb:cc:dd:ee:ff",
		"aa:bb:cc:dd:ee":        "",
		"00:00:00:00:fe:80:00:00:00:00:00:00:02:00:5e:10:00:00:00:01": "",
		"": "",
	} {
		got, ok := lan.CleanMAC(in)
		if got != want || ok != (want != "") {
			t.Errorf("CleanMAC(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
}

func TestMagicPacket(t *testing.T) {
	p, err := lan.MagicPacket("01:02:03:04:05:06")
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 102 || !bytes.Equal(p[:6], bytes.Repeat([]byte{0xff}, 6)) {
		t.Fatalf("packet = %x", p)
	}
	for i := range 16 {
		if !bytes.Equal(p[6+6*i:12+6*i], []byte{1, 2, 3, 4, 5, 6}) {
			t.Fatalf("copy %d of the address = %x", i, p[6+6*i:12+6*i])
		}
	}
	if _, err := lan.MagicPacket("nope"); err == nil {
		t.Error("MagicPacket(nope) worked")
	}
}

func TestWake(t *testing.T) {
	var lc net.ListenConfig
	conn, err := lc.ListenPacket(t.Context(), "udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	w := lan.Waker{Addr: conn.LocalAddr().String()}
	if err := w.Wake(t.Context(), "01:02:03:04:05:06"); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 200)
	n, _, err := conn.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := lan.MagicPacket("01:02:03:04:05:06")
	if !bytes.Equal(buf[:n], want) {
		t.Errorf("got %x, want the magic packet", buf[:n])
	}
}

// fakeSource answers with its devices or its error.
type fakeSource struct {
	mu      sync.Mutex
	devices []lan.Device
	err     error
	calls   int
}

func (f *fakeSource) Devices(context.Context) ([]lan.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.devices, f.err
}

func (f *fakeSource) set(devices []lan.Device, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.devices, f.err = devices, err
}

func TestCollector(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &fakeSource{devices: []lan.Device{{MAC: "aa:bb:cc:dd:ee:01", Online: true}}}
		c := lan.NewCollector(lan.Options{Source: src})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go c.Run(ctx)
		<-c.Changes()
		r := c.Reading()
		if r.Err != nil || len(r.Devices) != 1 || r.At.IsZero() {
			t.Fatalf("first reading = %+v", r)
		}

		// A failure keeps the devices from the last run that worked.
		src.set(nil, errors.New("down"))
		time.Sleep(lan.Interval)
		<-c.Changes()
		r = c.Reading()
		if r.Err == nil || len(r.Devices) != 1 {
			t.Fatalf("reading after a failure = %+v", r)
		}

		src.set([]lan.Device{}, nil)
		c.Refresh()
		<-c.Changes()
		if r = c.Reading(); r.Err != nil || len(r.Devices) != 0 {
			t.Fatalf("reading after a refresh = %+v", r)
		}
		cancel()
		synctest.Wait()
	})
}
