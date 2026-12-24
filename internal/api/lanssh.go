package api

import (
	"cmp"
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/desktop"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/lan"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// LANMachines returns the devices on the local network that aren't on the
// tailnet too, as if they were the tailnet's, which is what everything that
// works over SSH takes (see ssh.Options.LAN). A device's OS is what its agent
// says, if it has one.
func LANMachines(r lan.Reading, snap tailnet.Snapshot, reports map[string]agents.Report) []tailnet.Device {
	if snap.Status == nil {
		// Bield can't say yet which ones are on the tailnet.
		return nil
	}
	matched := matchLAN(r.Devices, append([]tailnet.Device{snap.Status.Self}, snap.Status.Peers...))
	out := make([]tailnet.Device, 0, len(r.Devices))
	for _, d := range r.Devices {
		if matched[d.MAC] != "" {
			continue
		}
		id := lanID(d.MAC)
		m := tailnet.Device{ID: id, HostName: cmp.Or(d.Name, fallbackLANName(d)), OS: agentOS(reports[id].Info), Online: d.Online}
		if d.IP.IsValid() {
			m.IPs = []netip.Addr{d.IP}
		}
		out = append(out, m)
	}
	return out
}

// agentOS returns what a machine runs as Tailscale names it, from what its
// agent says of it, or "" if there's no telling. The form for setting up SSH
// access starts with it, and an admin has the last word.
func agentOS(info hostmetrics.Info) string {
	switch v := strings.ToLower(info.OSVersion); {
	case v == "":
		return ""
	case strings.Contains(v, "windows"):
		return "windows"
	case strings.HasPrefix(v, "macos"):
		return "macOS"
	case strings.HasPrefix(v, "freebsd"):
		return "freebsd"
	}
	return "linux"
}

// sshMachine is device for what works over SSH, which Bield can also use on a
// machine on the local network: it returns that one as if it were on the
// tailnet.
func (h *handler) sshMachine(r *http.Request) (tailnet.Device, string, bool) {
	return h.sshMachineByID(r.PathValue("id"))
}

func (h *handler) sshMachineByID(id string) (tailnet.Device, string, bool) {
	if !isLANID(id) {
		return h.deviceByID(id)
	}
	if h.opts.SSH == nil || h.opts.Snapshot().Status == nil {
		return tailnet.Device{}, "", false
	}
	d, ok := h.opts.SSH.LANDevice(id)
	return d, id, ok
}

// guacdFor returns how to open d's desktop through guacd, or nil without
// one. Tailscale vouches for the address of a tailnet machine and encrypts
// what goes there. Nothing does on the local network, so Bield reaches
// Remote Desktop through its SSH login, whose host key an admin trusted.
func (h *handler) guacdFor(d tailnet.Device) *desktop.Guacd {
	g := h.opts.Guacd
	if g == nil || !isLANID(d.ID) {
		return g
	}
	over := *g
	over.Dial = func(ctx context.Context, _, addr string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		return h.opts.SSH.DialTCP(ctx, d.ID, net.JoinHostPort("127.0.0.1", port))
	}
	return &over
}

// lanDesktopReason says why the Windows desktop of a machine on the local
// network can't open yet, or returns "" if its SSH access works, or it's on
// the tailnet.
func (h *handler) lanDesktopReason(d tailnet.Device) string {
	if !isLANID(d.ID) {
		return ""
	}
	switch a := h.sshOf(d.ID); a.State {
	case SSHStateNotSetUp:
		return "Set up SSH access to this machine first: on the local network, Bield reaches Remote Desktop through it"
	case SSHStateFailing, SSHStateHostKeyChanged, SSHStateHostKeyNew:
		return "On the local network, Bield reaches Remote Desktop over SSH, and it can't log in: " + a.Error
	case SSHStateOK, SSHStateUnchecked:
	}
	return ""
}

// addLANSSH adds how Bield logs in to the devices on the local network, for
// the ones that aren't on the tailnet too.
func addLANSSH(devices []LANDevice, src sources) {
	machines := make(map[string]tailnet.Device, len(src.lanMachines))
	for _, m := range src.lanMachines {
		machines[m.ID] = m
	}
	for i := range devices {
		d := &devices[i]
		m, ok := machines[d.ID]
		if !ok || d.DeviceID != "" {
			continue
		}
		d.OS = m.OS
		d.SSH = newDeviceSSH(m, false, tailnet.Device{}, src.ssh)
		d.Docker = src.ssh[ssh.AccessID(m, false)].DockerSocket != ""
	}
}
