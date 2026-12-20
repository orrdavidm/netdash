// Package lan keeps the devices on the local network, which the Firewalla
// box that routes it knows of, whether or not they're on the tailnet. Bield
// reads them from Firewalla's MSP API, so nothing runs on the box itself, and
// only ever reads: the API's token could change the box's rules and devices,
// but Bield only sends GET requests with it.
package lan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Interval is how often a Collector asks Firewalla.
const Interval = time.Minute

// timeout is how long one request to Firewalla can take.
const timeout = 20 * time.Second

// maxBody is the most of a response Bield reads, which is far more than the
// devices of a home network take.
const maxBody = 16 << 20

// Device is one device on the local network.
type Device struct {
	// MAC is the device's hardware address, as Firewalla knows it, such as
	// aa:bb:cc:dd:ee:ff, in lower case. It's the device's ID.
	MAC string
	// IP is its address on the local network, if Firewalla knows one.
	IP netip.Addr
	// Name is the name Firewalla shows for it, which an admin may have set
	// in the Firewalla app.
	Name string
	// Vendor is the maker its MAC address belongs to, such as "Apple Inc.".
	Vendor string
	// Online reports whether Firewalla sees it on the network now.
	Online bool
	// LastSeen is when Firewalla last saw it, or zero if it doesn't say.
	LastSeen time.Time
	// Network and Group are the names of the Firewalla network and device
	// group it's in, if any.
	Network, Group string
	// Box is the ID of the Firewalla box that sees it.
	Box string
	// IPReserved reports whether the box keeps its IP address for it.
	IPReserved bool
}

// Reading is what a Collector knows of the local network.
type Reading struct {
	// Devices are the devices on the network, by MAC address. It's nil
	// before the first run that worked.
	Devices []Device
	// At is when a run last worked, or zero.
	At time.Time
	// Err is why the latest run failed, if it did. Devices are then from the
	// last run that worked.
	Err error
}

// A Source lists the devices on the local network.
type Source interface {
	Devices(ctx context.Context) ([]Device, error)
}

// MSP lists devices through Firewalla's MSP API. Its zero value isn't
// usable: use NewMSP.
type MSP struct {
	base   string
	token  string
	client *http.Client
}

// NewMSP returns an MSP for the API at domain, such as
// example.firewalla.net, with a personal access token. A nil client uses
// http.DefaultClient's transport with Bield's own timeout.
func NewMSP(domain, token string, client *http.Client) *MSP {
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	return &MSP{base: "https://" + domain, token: token, client: client}
}

// mspDevice is a device as the MSP API returns it from GET /v2/devices.
type mspDevice struct {
	ID         string          `json:"id"`
	GID        string          `json:"gid"`
	IP         string          `json:"ip"`
	IPReserved bool            `json:"ipReserved"`
	Name       string          `json:"name"`
	MACVendor  string          `json:"macVendor"`
	Online     bool            `json:"online"`
	LastSeen   json.RawMessage `json:"lastSeen"`
	Network    *mspNamed       `json:"network"`
	Group      *mspNamed       `json:"group"`
}

type mspNamed struct {
	Name string `json:"name"`
}

// Devices asks the MSP API for every device its boxes see.
func (m *MSP) Devices(ctx context.Context) ([]Device, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.base+"/v2/devices", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Token "+m.token)
	req.Header.Set("Accept", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		// The error names the URL, which has no secret in it.
		return nil, fmt.Errorf("ask Firewalla for its devices: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("read Firewalla's devices: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("firewalla refused the token (%s): make a new one in the MSP portal", resp.Status)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("firewalla answered %s", resp.Status)
	}
	return parseDevices(body)
}

// parseDevices reads the body of GET /v2/devices.
func parseDevices(body []byte) ([]Device, error) {
	var raw []mspDevice
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("read Firewalla's devices: %w", err)
	}
	out := make([]Device, 0, len(raw))
	for _, r := range raw {
		mac, ok := CleanMAC(r.ID)
		if !ok {
			// Firewalla lists some things that aren't hardware on the
			// network, such as VPN clients, under other IDs.
			continue
		}
		d := Device{
			MAC: mac, Name: strings.TrimSpace(r.Name), Vendor: strings.TrimSpace(r.MACVendor),
			Online: r.Online, LastSeen: parseTime(r.LastSeen), Box: r.GID, IPReserved: r.IPReserved,
		}
		if ip, err := netip.ParseAddr(r.IP); err == nil {
			d.IP = ip.Unmap()
		}
		if r.Network != nil {
			d.Network = r.Network.Name
		}
		if r.Group != nil {
			d.Group = r.Group.Name
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Device) int { return strings.Compare(a.MAC, b.MAC) })
	// Two boxes can see the same device: keep the first.
	out = slices.CompactFunc(out, func(a, b Device) bool { return a.MAC == b.MAC })
	return out, nil
}

// parseTime reads a time in seconds since 1970, which the MSP API writes
// both as a number and as a string, such as "1647832113.571". It returns
// zero for anything else.
func parseTime(raw json.RawMessage) time.Time {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if s == "" || s == "null" {
		return time.Time{}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 || math.IsInf(f, 0) || math.IsNaN(f) || f > 1e11 {
		return time.Time{}
	}
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9)).UTC()
}

// CleanMAC returns s as a MAC address in Bield's form, six lower-case pairs
// of hex digits with colons, such as aa:bb:cc:dd:ee:ff, and reports whether
// it is one.
func CleanMAC(s string) (string, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "mac:")
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 {
		return "", false
	}
	return hw.String(), true
}

// Options configures NewCollector.
type Options struct {
	// Source lists the devices. Required.
	Source Source
	Logger *slog.Logger
}

// A Collector asks its Source for the devices every Interval, and keeps the
// answer. It's safe for concurrent use.
type Collector struct {
	src     Source
	log     *slog.Logger
	changes chan struct{}
	refresh chan struct{}

	mu      sync.Mutex
	reading Reading
}

// NewCollector returns a Collector. Nothing is asked until Run.
func NewCollector(opts Options) *Collector {
	c := &Collector{
		src: opts.Source, log: opts.Logger,
		changes: make(chan struct{}, 1), refresh: make(chan struct{}, 1),
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	return c
}

// Run asks for the devices now and then every Interval, until ctx ends.
func (c *Collector) Run(ctx context.Context) {
	t := time.NewTicker(Interval)
	defer t.Stop()
	for {
		c.collect(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.refresh:
		}
	}
}

// Refresh makes Run ask soon, instead of when its interval ends.
func (c *Collector) Refresh() {
	select {
	case c.refresh <- struct{}{}:
	default:
	}
}

// Reading returns what the collector knows now.
func (c *Collector) Reading() Reading {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.reading
	r.Devices = slices.Clone(r.Devices)
	return r
}

// Changes receives a value after each run, whether or not it worked. Only
// one goroutine should receive from it.
func (c *Collector) Changes() <-chan struct{} { return c.changes }

func (c *Collector) collect(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	devices, err := c.src.Devices(ctx)
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	if err != nil {
		if c.reading.Err == nil {
			c.log.Warn("list the devices on the local network", "error", err)
		}
		c.reading.Err = err
	} else {
		c.reading = Reading{Devices: devices, At: time.Now()}
	}
	c.mu.Unlock()
	select {
	case c.changes <- struct{}{}:
	default:
	}
}
