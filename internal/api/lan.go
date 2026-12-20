package api

import (
	"cmp"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/manasseh-fikadu/bield/internal/lan"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// lanPrefix starts the IDs of devices on the local network, which their
// settings and alerts are kept under, apart from the tailnet's.
const lanPrefix = "lan:"

// lanID returns the ID of the device on the local network with a MAC
// address.
func lanID(mac string) string { return lanPrefix + mac }

// lanCollector is the name of the collector that reads the local network.
const lanCollector = "Firewalla devices"

// newLAN returns the devices on the local network in r, matched to the
// tailnet's devices where it can, and the link to each matched tailnet
// device, by its ID. settings are the devices' settings, by ID.
func newLAN(r lan.Reading, peers []tailnet.Device, settings map[string]store.DeviceSettings) ([]LANDevice, map[string]LANLink) {
	out := make([]LANDevice, 0, len(r.Devices))
	matched := matchLAN(r.Devices, peers)
	links := map[string]LANLink{}
	for _, d := range r.Devices {
		id := lanID(d.MAC)
		ds := settings[id]
		ld := LANDevice{
			ID: id, MAC: d.MAC, FirewallaName: d.Name,
			Name:   cmp.Or(ds.DisplayName, d.Name, fallbackLANName(d)),
			Vendor: d.Vendor, Network: d.Network, Group: d.Group,
			Online: d.Online, Status: StatusOffline, LastSeen: timePtr(d.LastSeen),
			Settings: LANSettings{
				DisplayName: ds.DisplayName, Notes: ds.Notes,
				AlertOffline: ds.AlertOffline != nil && *ds.AlertOffline,
			},
		}
		if d.Online {
			ld.Status = StatusOnline
		}
		if d.IP.IsValid() {
			ld.IP = d.IP.String()
		}
		if tid, ok := matched[d.MAC]; ok {
			ld.DeviceID = tid
			links[tid] = LANLink{ID: id, MAC: d.MAC, IP: ld.IP}
		}
		out = append(out, ld)
	}
	slices.SortStableFunc(out, func(a, b LANDevice) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.MAC, b.MAC))
	})
	return out, links
}

// fallbackLANName names a device that Firewalla has no name for by its
// vendor and the end of its MAC address, such as "Espressif 3f:a2".
func fallbackLANName(d lan.Device) string {
	tail := d.MAC
	if len(tail) > 5 {
		tail = tail[len(tail)-5:]
	}
	if words := strings.Fields(d.Vendor); len(words) > 0 {
		return strings.TrimRight(words[0], ",.") + " " + tail
	}
	return "Device " + tail
}

// matchLAN matches devices on the local network to the tailnet's, and
// returns the ID of the tailnet device each MAC address is. A tailnet device
// matches the local one that has the address Bield reaches it at directly,
// which on the local network is its LAN address. Failing that, it matches the
// one with the same name, if only one of each has that name. Each device
// matches at most one other.
func matchLAN(local []lan.Device, peers []tailnet.Device) map[string]string {
	out := map[string]string{}
	taken := map[string]bool{}
	byIP := map[netip.Addr]string{}
	for _, d := range local {
		if d.IP.IsValid() {
			byIP[d.IP] = d.MAC
		}
	}
	for _, p := range peers {
		ip := curAddrIP(p.CurAddr)
		if !ip.IsValid() {
			continue
		}
		if mac, ok := byIP[ip]; ok && out[mac] == "" {
			out[mac], taken[p.ID] = p.ID, true
		}
	}

	localByName := map[string][]string{}
	for _, d := range local {
		if n := matchName(d.Name); n != "" && out[d.MAC] == "" {
			localByName[n] = append(localByName[n], d.MAC)
		}
	}
	peersByName := map[string][]string{}
	for _, p := range peers {
		if taken[p.ID] {
			continue
		}
		names := []string{matchName(p.HostName), matchName(firstLabel(p.DNSName))}
		slices.Sort(names)
		for _, n := range slices.Compact(names) {
			if n != "" {
				peersByName[n] = append(peersByName[n], p.ID)
			}
		}
	}
	for n, macs := range localByName {
		ids := peersByName[n]
		if len(macs) == 1 && len(ids) == 1 && !taken[ids[0]] {
			out[macs[0]], taken[ids[0]] = ids[0], true
		}
	}
	return out
}

// curAddrIP returns the IP address of a direct path, such as
// 192.168.1.20:41641, if it's a private one, which is a LAN address.
func curAddrIP(addr string) netip.Addr {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return netip.Addr{}
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.Unmap().IsPrivate() {
		return netip.Addr{}
	}
	return ip.Unmap()
}

// matchName returns the part of a device's name that matching goes by: in
// lower case, without a local domain such as .local or .lan, and with
// spaces, underscores and dashes left out, so "Davids-MacBook-Pro.local"
// and "davids macbook pro" match.
func matchName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, suffix := range []string{".local", ".lan", ".home", ".localdomain", ".home.arpa"} {
		name = strings.TrimSuffix(name, suffix)
	}
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '_' || r == '\'' || r == '’' {
			return -1
		}
		return r
	}, name)
}

// lanOffline reports how long Firewalla hasn't seen d, and whether that
// needs an alert: admins watch it, and it's been gone for offlineAfter. A
// device that's on the tailnet too has the tailnet's alert instead.
func lanOffline(d LANDevice, offlineAfter time.Duration, now time.Time) (time.Duration, bool) {
	if d.Online || !d.Settings.AlertOffline || d.DeviceID != "" || d.LastSeen == nil {
		return 0, false
	}
	gone := now.Sub(*d.LastSeen)
	return gone, gone >= offlineAfter
}

// lanDevice returns the device on the local network with the MAC address
// in r's path, as the latest snapshot has it.
func (h *handler) lanDevice(r *http.Request) (LANDevice, bool) {
	mac, ok := lan.CleanMAC(r.PathValue("mac"))
	if !ok {
		return LANDevice{}, false
	}
	p := h.opts.Feed.latest(r.Context())
	if p == nil {
		return LANDevice{}, false
	}
	for _, d := range p.snap.LAN {
		if d.MAC == mac {
			return d, true
		}
	}
	return LANDevice{}, false
}

func (h *handler) lanNotFound(w http.ResponseWriter, r *http.Request) {
	h.writeJSON(w, r, http.StatusNotFound, ErrorBody{Error: "Firewalla sees no device with this MAC address on the local network"})
}

// setLANSettings answers PUT /api/lan/{mac}/settings, which replaces the
// settings of a device on the local network, with the settings as they are
// now.
func (h *handler) setLANSettings(w http.ResponseWriter, r *http.Request) {
	d, ok := h.lanDevice(r)
	if !ok {
		h.lanNotFound(w, r)
		return
	}
	var body SetLANSettings
	if !h.readJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.DisplayName)
	switch {
	case utf8.RuneCountInString(name) > maxDisplayName:
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "the display name is too long"})
		return
	case strings.ContainsFunc(name, unicode.IsControl):
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "the display name can only be one line"})
		return
	case utf8.RuneCountInString(body.Notes) > maxNotes:
		h.writeJSON(w, r, http.StatusBadRequest, ErrorBody{Error: "the notes are too long"})
		return
	}
	ds := store.DeviceSettings{DisplayName: name, Notes: strings.TrimRightFunc(body.Notes, unicode.IsSpace)}
	// Off is the default, so only on is stored.
	if body.AlertOffline {
		on := true
		ds.AlertOffline = &on
	}
	if err := h.opts.Store.SetDeviceSettings(r.Context(), d.ID, ds); err != nil {
		h.fail(w, r, "save device settings", err)
		return
	}
	h.log.Info("changed a LAN device's settings", "device", d.ID, "by", callerOf(r).login())
	h.logAction(r, EventKindLAN, "", "Changed the settings of "+cmp.Or(name, d.FirewallaName, d.MAC)+" on the local network")
	h.opts.Feed.Poke()
	h.writeJSON(w, r, http.StatusOK, LANSettings{DisplayName: ds.DisplayName, AlertOffline: body.AlertOffline, Notes: ds.Notes})
}

// wakeLAN answers POST /api/lan/{mac}/wake, which sends a Wake-on-LAN packet
// to a device on the local network. Sending it doesn't mean the device woke
// up, which the app finds out when Firewalla next sees it.
func (h *handler) wakeLAN(w http.ResponseWriter, r *http.Request) {
	if h.opts.Wake == nil {
		h.writeJSON(w, r, http.StatusNotImplemented, ErrorBody{Error: "Bield doesn't read the local network, so it can't wake its devices: set BIELD_FIREWALLA_DOMAIN"})
		return
	}
	d, ok := h.lanDevice(r)
	if !ok {
		h.lanNotFound(w, r)
		return
	}
	if err := h.opts.Wake(r.Context(), d.MAC); err != nil {
		h.log.Warn("send a Wake-on-LAN packet", "device", d.ID, "error", err)
		// Only admins get here, and the error says what's wrong with the
		// network, such as a broadcast address that isn't reachable.
		h.writeJSON(w, r, http.StatusBadGateway, ErrorBody{Error: err.Error()})
		return
	}
	h.log.Info("sent a Wake-on-LAN packet", "device", d.ID, "by", callerOf(r).login())
	h.logAction(r, EventKindLAN, d.DeviceID, "Sent a Wake-on-LAN packet to "+d.Name)
	w.WriteHeader(http.StatusNoContent)
}
