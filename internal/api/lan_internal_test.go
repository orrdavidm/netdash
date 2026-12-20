package api

import (
	"net/netip"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/lan"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

func TestMatchLAN(t *testing.T) {
	t.Parallel()
	ip := netip.MustParseAddr
	local := []lan.Device{
		{MAC: "aa:00:00:00:00:01", IP: ip("192.168.1.20"), Name: "something-else"},
		{MAC: "aa:00:00:00:00:02", IP: ip("192.168.1.21"), Name: "Davids-MacBook-Pro.local"},
		{MAC: "aa:00:00:00:00:03", IP: ip("192.168.1.22"), Name: "printer"},
		// Two named "pi" match nothing by name.
		{MAC: "aa:00:00:00:00:04", IP: ip("192.168.1.23"), Name: "pi"},
		{MAC: "aa:00:00:00:00:05", IP: ip("192.168.1.24"), Name: "pi"},
		// Its name matches a device that matched by address already.
		{MAC: "aa:00:00:00:00:06", IP: ip("192.168.1.25"), Name: "nas"},
	}
	peers := []tailnet.Device{
		// By the LAN address Bield reaches it at, whatever the names say.
		{ID: "nas", HostName: "nas", CurAddr: "192.168.1.20:41641"},
		// By name, without the .local and the dashes.
		{ID: "mac", HostName: "Davids MacBook Pro", DNSName: "davids-macbook-pro.example.ts.net"},
		// A public address isn't on the local network.
		{ID: "vps", HostName: "printer2", CurAddr: "203.0.113.5:41641"},
		{ID: "pi", HostName: "pi"},
		{ID: "phone", HostName: "phone"},
	}
	got := matchLAN(local, peers)
	want := map[string]string{"aa:00:00:00:00:01": "nas", "aa:00:00:00:00:02": "mac"}
	if len(got) != len(want) {
		t.Fatalf("matchLAN = %v, want %v", got, want)
	}
	for mac, id := range want {
		if got[mac] != id {
			t.Errorf("%s matched %q, want %q", mac, got[mac], id)
		}
	}
}

func TestNewLAN(t *testing.T) {
	t.Parallel()
	seen := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	r := lan.Reading{Devices: []lan.Device{
		{MAC: "aa:00:00:00:00:01", IP: netip.MustParseAddr("192.168.1.20"), Name: "zeta", Online: true},
		{MAC: "aa:00:00:00:00:02", Vendor: "Espressif Inc.", LastSeen: seen},
		{MAC: "aa:00:00:00:00:03", Name: "alpha", Online: true},
		{MAC: "aa:00:00:00:00:04"},
	}}
	on := true
	settings := map[string]store.DeviceSettings{
		"lan:aa:00:00:00:00:03": {DisplayName: "Kitchen speaker", AlertOffline: &on, Notes: "on the shelf"},
	}
	peers := []tailnet.Device{{ID: "nas", CurAddr: "192.168.1.20:41641"}}
	got, links := newLAN(r, peers, settings)
	names := []string{}
	for _, d := range got {
		names = append(names, d.Name)
	}
	// Online first, then by name.
	want := []string{"Kitchen speaker", "zeta", "Device 00:04", "Espressif 00:02"}
	if len(names) != len(want) {
		t.Fatalf("names = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("names = %v, want %v", names, want)
		}
	}
	k := got[0]
	if k.ID != "lan:aa:00:00:00:00:03" || !k.Settings.AlertOffline || k.Settings.Notes != "on the shelf" || k.FirewallaName != "alpha" || k.Status != StatusOnline {
		t.Errorf("kitchen speaker = %+v", k)
	}
	if z := got[1]; z.DeviceID != "nas" || z.IP != "192.168.1.20" {
		t.Errorf("zeta = %+v, want it matched to nas", z)
	}
	if l, ok := links["nas"]; !ok || l.MAC != "aa:00:00:00:00:01" || l.ID != "lan:aa:00:00:00:00:01" {
		t.Errorf("links = %+v", links)
	}
	if e := got[3]; e.Status != StatusOffline || e.LastSeen == nil || !e.LastSeen.Equal(seen) {
		t.Errorf("espressif = %+v", e)
	}
}

func TestLANOffline(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	watched := LANSettings{AlertOffline: true}
	for _, tt := range []struct {
		name string
		d    LANDevice
		want bool
	}{
		{"gone long enough", LANDevice{Settings: watched, LastSeen: ago(time.Hour)}, true},
		{"just left", LANDevice{Settings: watched, LastSeen: ago(time.Minute)}, false},
		{"online", LANDevice{Online: true, Settings: watched, LastSeen: ago(time.Hour)}, false},
		{"not watched", LANDevice{LastSeen: ago(time.Hour)}, false},
		{"on the tailnet too", LANDevice{DeviceID: "nas", Settings: watched, LastSeen: ago(time.Hour)}, false},
		{"never seen", LANDevice{Settings: watched}, false},
	} {
		if _, got := lanOffline(tt.d, 10*time.Minute, now); got != tt.want {
			t.Errorf("%s: lanOffline = %v, want %v", tt.name, got, tt.want)
		}
	}
}
