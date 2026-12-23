package cli

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/lan"
)

func lanCommands() []*Command {
	return []*Command{
		{
			Name: "lan", Run: runLAN,
			Summary: "list the devices on the local network that Firewalla sees",
			What:    "Bield reads them from Firewalla's MSP API when BIELD_FIREWALLA_DOMAIN is set. TAILNET names the tailnet device each one is, if Bield matched it.",
			Flags: []Flag{
				{Name: "offline", Kind: Bool, Usage: "only devices that are offline"},
				{Name: "group", Arg: "group", Usage: "only devices in one Firewalla group"},
			},
		},
		{Name: "lan show", Args: "<host>", Min: 1, Max: 1, Run: runLANShow, Summary: "show a device on the local network"},
		{
			Name: "lan wake", Args: "<host>", Min: 1, Max: 1, Admin: true, Run: runLANWake,
			Summary: "send a Wake-on-LAN packet to a device on the local network",
			What:    "The device's network card has to be set up for Wake-on-LAN. Sending the packet doesn't mean it woke: bield lan shows when Firewalla sees it again.",
		},
	}
}

// lanDevice returns the device on the local network that query names: its
// MAC address, its name, or the tailnet device it is.
func (c *Call) lanDevice(query string) (api.LANDevice, error) {
	snap, err := c.Snapshot()
	if err != nil {
		return api.LANDevice{}, err
	}
	if !snap.Hub.LAN {
		return api.LANDevice{}, notFound("Bield doesn't read the local network: set BIELD_FIREWALLA_DOMAIN on the hub")
	}
	if mac, ok := lan.CleanMAC(query); ok {
		for _, d := range snap.LAN {
			if d.MAC == mac {
				return d, nil
			}
		}
		return api.LANDevice{}, notFound("Firewalla sees no device with MAC address %s", mac)
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var exact, prefix []api.LANDevice
	for _, d := range snap.LAN {
		names := []string{strings.ToLower(d.Name), strings.ToLower(d.FirewallaName), d.IP}
		if d.DeviceID != "" {
			names = append(names, d.DeviceID)
			if t, err := findDevice(snap.Devices, d.DeviceID); err == nil {
				names = append(names, strings.ToLower(t.Name), strings.ToLower(t.HostName))
			}
		}
		if slices.Contains(names, q) {
			exact = append(exact, d)
		}
		if q != "" && slices.ContainsFunc(names, func(n string) bool { return n != "" && strings.HasPrefix(n, q) }) {
			prefix = append(prefix, d)
		}
	}
	for _, found := range [][]api.LANDevice{exact, prefix} {
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil
		}
		var list []string
		for _, d := range found {
			list = append(list, fmt.Sprintf("%s (%s)", d.Name, d.MAC))
		}
		return api.LANDevice{}, usagef(nil, "%q matches several devices: %s; use the MAC address", query, strings.Join(list, ", "))
	}
	return api.LANDevice{}, notFound("no device on the local network is called %q; bield lan lists them", query)
}

func lanStatusPaint(v *View, d api.LANDevice) string {
	if d.Online {
		return v.Paint(good, "online")
	}
	return v.Paint(dim, "offline")
}

func runLAN(c *Call) error {
	snap, err := c.Snapshot()
	if err != nil {
		return err
	}
	list := []api.LANDevice{}
	for _, d := range snap.LAN {
		switch {
		case c.Bool("offline") && d.Online:
			continue
		case c.Str("group") != "" && !strings.EqualFold(d.Group, c.Str("group")):
			continue
		}
		list = append(list, d)
	}
	names := map[string]string{}
	for _, d := range snap.Devices {
		names[d.ID] = d.Name
	}
	return c.Print(list, func(v *View) {
		switch {
		case !snap.Hub.LAN:
			v.Line("Bield doesn't read the local network. Set BIELD_FIREWALLA_DOMAIN and a token on the hub.")
			return
		case len(list) == 0:
			v.Line("No devices match.")
			return
		}
		t := v.Table("NAME", "STATUS", "IP", "MAC", "VENDOR", "GROUP", "LAST SEEN", "TAILNET")
		for _, d := range list {
			seen := "-"
			if d.Online {
				seen = "now"
			} else if d.LastSeen != nil {
				seen = v.since(*d.LastSeen)
			}
			t.Row(d.Name, lanStatusPaint(v, d), cmp.Or(d.IP, "-"), d.MAC, oneLine(cmp.Or(d.Vendor, "-"), 24),
				cmp.Or(d.Group, "-"), seen, cmp.Or(names[d.DeviceID], "-"))
		}
		t.Write()
	})
}

func runLANShow(c *Call) error {
	d, err := c.lanDevice(c.Args[0])
	if err != nil {
		return err
	}
	return c.Print(d, func(v *View) {
		v.Printf("%s\n", v.Paint(bold, d.Name))
		v.Field("Status", lanStatusPaint(v, d))
		v.Field("MAC", d.MAC)
		v.Field("IP", cmp.Or(d.IP, "-"))
		v.Field("Vendor", cmp.Or(d.Vendor, "-"))
		v.Field("Firewalla name", cmp.Or(d.FirewallaName, "-"))
		v.Field("Network", cmp.Or(d.Network, "-"))
		v.Field("Group", cmp.Or(d.Group, "-"))
		if d.LastSeen != nil {
			v.Field("Last seen", v.since(*d.LastSeen))
		}
		v.Field("Tailnet device", cmp.Or(d.DeviceID, "-"))
		if d.StatusReason != "" {
			v.Field("Attention", d.StatusReason)
		}
		if a := d.Agent; a != nil {
			agent := strings.TrimSpace("over the home network " + a.Version)
			if a.Stale {
				agent += ", stopped reporting"
			}
			v.Field("Agent", agent)
		}
		if m := d.Metrics; m != nil {
			v.Field("CPU", percent(m.CPU))
			if m.Memory != nil {
				v.Field("Memory", fmt.Sprintf("%s of %s (%s)", bytesLabel(m.Memory.Used), bytesLabel(m.Memory.Total), share(m.Memory.Used, m.Memory.Total)))
			}
			if m.Disk != nil {
				v.Field("Disk", fmt.Sprintf("%s of %s (%s)", bytesLabel(m.Disk.Used), bytesLabel(m.Disk.Total), share(m.Disk.Used, m.Disk.Total)))
			}
		}
		v.Field("Alert when offline", strconv.FormatBool(d.Settings.AlertOffline))
		if d.Settings.Notes != "" {
			v.Field("Notes", d.Settings.Notes)
		}
	})
}

func runLANWake(c *Call) error {
	d, err := c.lanDevice(c.Args[0])
	if err != nil {
		return err
	}
	cl, err := c.Client()
	if err != nil {
		return err
	}
	if err := cl.WakeLAN(c.Ctx, d.MAC); err != nil {
		return err
	}
	return c.Print(map[string]string{"woke": d.MAC}, func(v *View) {
		v.Printf("Sent a Wake-on-LAN packet to %s (%s)\n", d.Name, d.MAC)
	})
}
