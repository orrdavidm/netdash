package ssh

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// Bield can also log in to machines on the local network that aren't on the
// tailnet. Nothing vouches for the address of one, as Tailscale does for a
// tailnet machine's, so its host key does: Bield never pins it by itself, and
// logs in only once an admin has compared its fingerprint and trusted it.

// lanPrefix starts the IDs of devices on the local network.
const lanPrefix = "lan:"

// IsLAN reports whether a device's ID, or its access ID, is of one on the
// local network.
func IsLAN(id string) bool { return strings.HasPrefix(id, lanPrefix) }

var (
	// ErrHostKeyNew means Bield has no host key pinned for a machine on the
	// local network, and an admin has to trust the one it offers.
	ErrHostKeyNew = errors.New("no one has trusted the machine's host key yet")
	// ErrBadOS means Bield can't log in to what an admin says a machine runs.
	ErrBadOS = errors.New("the machine must run linux, macOS, freebsd or windows")
	// ErrNoLANDevice means there's no such machine on the local network, or
	// it's on the tailnet, where Bield logs in to it instead.
	ErrNoLANDevice = errors.New("no device with this ID is on the local network without being on the tailnet too")
)

// StateHostKeyNew means a machine on the local network offered a host key,
// and Bield won't log in until an admin trusts it.
const StateHostKeyNew State = "host-key-new"

// LAN returns the machines on the local network that Bield could log in to,
// as if they were the tailnet's. OS is "" if neither an admin nor an agent
// said what one runs.
func (m *Manager) LAN() []tailnet.Device {
	if m.opts.LAN == nil {
		return nil
	}
	devices := slices.Clone(m.opts.LAN())
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range devices {
		if os := m.lanOS[devices[i].ID]; os != "" {
			devices[i].OS = os
		}
	}
	return devices
}

// LANDevice returns the machine in LAN with an ID.
func (m *Manager) LANDevice(id string) (tailnet.Device, bool) {
	for _, d := range m.LAN() {
		if d.ID == id {
			return d, true
		}
	}
	return tailnet.Device{}, false
}

// SetupLAN is Setup for a machine on the local network that runs os.
func (m *Manager) SetupLAN(deviceID, os string) (Setup, error) {
	if !validLANOS(os) {
		return Setup{}, ErrBadOS
	}
	d, ok := m.LANDevice(deviceID)
	if !ok {
		return Setup{}, ErrNoLANDevice
	}
	d.OS = os
	t, err := m.lanTarget(d)
	return m.setup(t, err)
}

// SetUpLAN is SetUp for a machine on the local network that runs os.
func (m *Manager) SetUpLAN(ctx context.Context, deviceID, os, username string, port int, by string) (Access, error) {
	if !validLANOS(os) {
		return Access{}, ErrBadOS
	}
	d, ok := m.LANDevice(deviceID)
	if !ok {
		return Access{}, ErrNoLANDevice
	}
	d.OS = os
	t, err := m.lanTarget(d)
	return m.setUp(ctx, t, err, username, port, by, func() error {
		if err := m.opts.Store.SetLANMachineOS(ctx, deviceID, os); err != nil {
			return err
		}
		m.lanOS[deviceID] = os
		return nil
	})
}

func validLANOS(os string) bool { return Supported(tailnet.Device{OS: os}, false) }

// lanTarget is target for a machine on the local network.
func (m *Manager) lanTarget(d tailnet.Device) (target, error) {
	if !Supported(d, false) {
		return target{}, ErrNotSetUp
	}
	t := target{id: d.ID, deviceID: d.ID, name: deviceName(d), windows: Windows(d, false), lan: true}
	ip, ok := tailnetIP(d)
	if !d.Online || !ok {
		return t, fmt.Errorf("%w: Firewalla doesn't see %s on the local network", ErrOffline, t.name)
	}
	t.addrs = []address{{ip, m.opts.DialLocal}}
	return t, nil
}

// lanFrom returns the addresses on the local network that Bield logs in to t
// from, for the key to only work from there.
func (m *Manager) lanFrom(t target) []netip.Addr {
	var from []netip.Addr
	for _, a := range t.addrs {
		if ip, ok := m.opts.LocalAddr(a.ip); ok {
			from = append(from, ip)
		}
	}
	return from
}

// localAddr returns the address that this machine reaches ip from. It sends
// nothing: connecting a UDP socket only picks a route.
func localAddr(ip netip.Addr) (netip.Addr, bool) {
	conn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 9)))
	if err != nil {
		return netip.Addr{}, false
	}
	defer func() { _ = conn.Close() }()
	a, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		return netip.Addr{}, false
	}
	return a.AddrPort().Addr().Unmap(), true
}

// newHostKeyLocked records the host key that a machine on the local network
// offered while none is pinned, for an admin to look at, and returns why
// Bield doesn't log in.
func (m *Manager) newHostKeyLocked(t target, key string, offered gossh.PublicKey) error {
	got := gossh.FingerprintSHA256(offered)
	err := fmt.Errorf("%w: %s offered %s; compare it with the machine's own, and trust it if it's the same", ErrHostKeyNew, t.name, got)
	v := m.checks[t.id]
	m.checks[t.id] = Access{
		State: StateHostKeyNew, Error: err.Error(), CheckedAt: time.Now(), OfferedKey: got, offered: key,
		Tmux: v.Tmux, Docker: v.Docker, DockerSocket: v.DockerSocket,
	}
	m.changed()
	return err
}

// forgetLANLocked forgets what an admin said a machine runs, once Bield no
// longer logs in to it.
func (m *Manager) forgetLANLocked(ctx context.Context, id string) error {
	if !IsLAN(id) {
		return nil
	}
	if err := m.opts.Store.SetLANMachineOS(ctx, id, ""); err != nil {
		return err
	}
	delete(m.lanOS, id)
	return nil
}
