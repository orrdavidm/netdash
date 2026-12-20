package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/lan"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet/tailnettest"
)

// lanTV is a device on the test's local network that isn't on the tailnet,
// and lanLaptop is alice's laptop, which is.
var (
	lanTV = lan.Device{
		MAC: "aa:bb:cc:00:00:01", IP: netip.MustParseAddr("192.168.1.60"), Name: "TV", Vendor: "LG Electronics",
		LastSeen: time.Now().Add(-2 * time.Hour),
	}
	lanLaptop = lan.Device{MAC: "aa:bb:cc:00:00:02", IP: netip.MustParseAddr("192.168.1.30"), Name: "laptop", Online: true}
)

// waker records the MAC addresses it's asked to wake.
type waker struct {
	mu   sync.Mutex
	macs []string
	err  error
}

func (w *waker) wake(_ context.Context, mac string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.macs = append(w.macs, mac)
	return w.err
}

func (w *waker) woken() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.macs...)
}

// withLAN returns the options of a test hub that reads a local network with
// devices, and wakes them with w.
func withLAN(t *testing.T, tn *tailnettest.Tailnet, st *store.Store, w *waker, devices ...lan.Device) api.Options {
	t.Helper()
	opts := withStore(t, tn, st, api.Options{})
	opts.Feed = api.NewFeed(api.FeedOptions{
		Tailnet: opts.Snapshot, Agents: opts.Agents, Checks: opts.Checks, Alerts: opts.Alerts, Store: st, Settings: opts.Settings,
		LAN: func() lan.Reading { return lan.Reading{Devices: devices, At: time.Now()} },
	})
	if w != nil {
		opts.Wake = w.wake
	}
	return opts
}

func lanSnapshot(t *testing.T, h http.Handler, from netip.Addr) api.Snapshot {
	t.Helper()
	rec := send(t, h, http.MethodGet, "/api/snapshot", from, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/snapshot = %d %s", rec.Code, rec.Body)
	}
	var s api.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSnapshot_LAN(t *testing.T) {
	t.Parallel()
	h := api.New(withLAN(t, testTailnet(), testStore(t), nil, lanTV, lanLaptop))
	s := lanSnapshot(t, h, phoneIP) // a viewer sees the local network too
	if !s.Hub.LAN || len(s.LAN) != 2 {
		t.Fatalf("hub.lan = %v, lan = %+v", s.Hub.LAN, s.LAN)
	}
	if s.LAN[0].Name != "laptop" || s.LAN[0].DeviceID != "laptop" || s.LAN[1].Name != "TV" || s.LAN[1].DeviceID != "" {
		t.Errorf("lan = %+v, want the laptop matched and then the TV", s.LAN)
	}
	d := findDevice(t, s, "laptop")
	if d.LAN == nil || d.LAN.MAC != lanLaptop.MAC || d.LAN.IP != "192.168.1.30" {
		t.Errorf("laptop's LAN link = %+v", d.LAN)
	}
	found := false
	for _, c := range s.Collectors {
		found = found || c.Name == "Firewalla devices"
	}
	if !found {
		t.Errorf("collectors = %+v, want Firewalla devices", s.Collectors)
	}
}

func TestSnapshot_noLAN(t *testing.T) {
	t.Parallel()
	h := api.New(withStore(t, testTailnet(), testStore(t), api.Options{}))
	s := lanSnapshot(t, h, laptopIP)
	if s.Hub.LAN || s.LAN == nil || len(s.LAN) != 0 {
		t.Errorf("hub.lan = %v, lan = %v, want false and []", s.Hub.LAN, s.LAN)
	}
}

func TestSetLANSettings(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	h := api.New(withLAN(t, testTailnet(), st, nil, lanTV))

	rec := send(t, h, http.MethodPut, "/api/lan/AA:BB:CC:00:00:01/settings", laptopIP, `{"displayName":" Living room TV ","alertOffline":true,"notes":"wall mount\n"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	all, err := st.DeviceSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ds := all["lan:aa:bb:cc:00:00:01"]
	if ds.DisplayName != "Living room TV" || ds.AlertOffline == nil || !*ds.AlertOffline || ds.Notes != "wall mount" {
		t.Errorf("stored %+v", ds)
	}

	for _, tt := range []struct {
		name, path, body string
		from             netip.Addr
		want             int
	}{
		{"viewer", "/api/lan/aa:bb:cc:00:00:01/settings", `{}`, phoneIP, http.StatusForbidden},
		{"unknown device", "/api/lan/aa:bb:cc:00:00:09/settings", `{}`, laptopIP, http.StatusNotFound},
		{"not a MAC address", "/api/lan/toaster/settings", `{}`, laptopIP, http.StatusNotFound},
		{"name with a line break", "/api/lan/aa:bb:cc:00:00:01/settings", `{"displayName":"a\nb"}`, laptopIP, http.StatusBadRequest},
	} {
		if rec := send(t, h, http.MethodPut, tt.path, tt.from, tt.body); rec.Code != tt.want {
			t.Errorf("%s: PUT = %d %s, want %d", tt.name, rec.Code, rec.Body, tt.want)
		}
	}
}

func TestWakeLAN(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	w := &waker{}
	h := api.New(withLAN(t, testTailnet(), st, w, lanTV, lanLaptop))

	if rec := send(t, h, http.MethodPost, "/api/lan/aa:bb:cc:00:00:02/wake", laptopIP, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d %s, want 204", rec.Code, rec.Body)
	}
	if got := w.woken(); len(got) != 1 || got[0] != lanLaptop.MAC {
		t.Errorf("woke %v, want the laptop", got)
	}
	events, err := st.Events(t.Context(), store.EventQuery{Kind: string(api.EventKindLAN), Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Actor != alice || events[0].DeviceID != "laptop" {
		t.Errorf("events = %+v, want alice's wake of the laptop", events)
	}

	if rec := send(t, h, http.MethodPost, "/api/lan/aa:bb:cc:00:00:01/wake", phoneIP, ""); rec.Code != http.StatusForbidden {
		t.Errorf("a viewer's POST = %d, want 403", rec.Code)
	}
	if rec := send(t, h, http.MethodPost, "/api/lan/aa:bb:cc:00:00:09/wake", laptopIP, ""); rec.Code != http.StatusNotFound {
		t.Errorf("POST for an unknown device = %d, want 404", rec.Code)
	}
	w.err = errors.New("network is unreachable")
	if rec := send(t, h, http.MethodPost, "/api/lan/aa:bb:cc:00:00:01/wake", laptopIP, ""); rec.Code != http.StatusBadGateway {
		t.Errorf("POST that fails = %d, want 502", rec.Code)
	}
}

func TestWakeLAN_noLAN(t *testing.T) {
	t.Parallel()
	h := api.New(withStore(t, testTailnet(), testStore(t), api.Options{}))
	if rec := send(t, h, http.MethodPost, "/api/lan/aa:bb:cc:00:00:01/wake", laptopIP, ""); rec.Code != http.StatusNotImplemented {
		t.Errorf("POST = %d %s, want 501", rec.Code, rec.Body)
	}
}

// A device on the local network that an admin watches raises an alert once
// Firewalla hasn't seen it for a while.
func TestLANOfflineAlert(t *testing.T) {
	t.Parallel()
	st := testStore(t)
	on := true
	if err := st.SetDeviceSettings(t.Context(), "lan:"+lanTV.MAC, store.DeviceSettings{AlertOffline: &on}); err != nil {
		t.Fatal(err)
	}
	opts := withLAN(t, testTailnet(), st, nil, lanTV)
	h := api.New(opts)
	s := lanSnapshot(t, h, laptopIP)
	for _, a := range s.Alerts {
		if a.Source == api.AlertSourceLAN && a.Title == "TV is offline" {
			return
		}
	}
	t.Errorf("alerts = %+v, want one that the TV is offline", s.Alerts)
}
