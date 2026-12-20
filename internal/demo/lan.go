package demo

import (
	"context"
	"fmt"
	"net/netip"
	"time"

	"github.com/manasseh-fikadu/bield/internal/lan"
)

// lanDevice is a device on the demo's local network that isn't on the
// tailnet.
type lanDevice struct {
	name, vendor, group string
	ip                  byte
	// offlineFor is how long it has been gone, or 0 if it's online.
	offlineFor time.Duration
}

// lanDevices are the demo's home network, besides the machines on the
// tailnet that are on it too.
var lanDevices = []lanDevice{
	{name: "Living room TV", vendor: "LG Electronics", group: "Media", ip: 60},
	{name: "Sonos Kitchen", vendor: "Sonos, Inc.", group: "Media", ip: 61},
	{name: "Printer", vendor: "Brother Industries", ip: 70},
	{name: "Thermostat", vendor: "Google, Inc.", group: "IoT", ip: 80},
	{name: "Doorbell", vendor: "Ring LLC", group: "IoT", ip: 81, offlineFor: 3 * time.Hour},
	{name: "", vendor: "Espressif Inc.", group: "IoT", ip: 82},
	{name: "Robot vacuum", vendor: "Roborock", group: "IoT", ip: 83, offlineFor: 26 * time.Hour},
	{name: "Switch", vendor: "Nintendo Co., Ltd", group: "Kids", ip: 90, offlineFor: 40 * time.Minute},
}

// LAN returns the demo's local network, as Firewalla would list it: the
// tailnet's machines that are at home, and the devices that aren't on the
// tailnet.
func (d *Demo) LAN() lan.Source { return demoLAN{d} }

type demoLAN struct{ d *Demo }

func (l demoLAN) Devices(context.Context) ([]lan.Device, error) {
	d := l.d
	now := time.Now()
	var out []lan.Device
	for _, m := range d.machines {
		ip := m.endpoint.Addr()
		if !ip.IsPrivate() {
			continue
		}
		dev := lan.Device{
			MAC: fmt.Sprintf("02:00:5e:10:00:%02x", m.index), IP: ip, Name: m.host,
			Online: m.offlineFor == 0, LastSeen: now, Network: "Home", Box: "demo",
		}
		if !dev.Online {
			dev.LastSeen = d.start.Add(-m.offlineFor)
		}
		out = append(out, dev)
	}
	for i, x := range lanDevices {
		dev := lan.Device{
			MAC: fmt.Sprintf("02:00:5e:20:00:%02x", i), IP: netip.AddrFrom4([4]byte{192, 168, 1, x.ip}),
			Name: x.name, Vendor: x.vendor, Group: x.group, Network: "Home", Box: "demo",
			Online: x.offlineFor == 0, LastSeen: now,
		}
		if !dev.Online {
			dev.LastSeen = d.start.Add(-x.offlineFor)
		}
		out = append(out, dev)
	}
	return out, nil
}
