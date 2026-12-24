package api

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/manasseh-fikadu/bield/agent"
	"github.com/manasseh-fikadu/bield/internal/lan"
	"github.com/manasseh-fikadu/bield/internal/store"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// An agent on a machine without Tailscale reports over the home network (see
// OnHomeNetwork). Tailscale can't say which machine a request there came
// from, so:
//
//   - An admin makes each install command for one device that Firewalla
//     lists. Its code only works from the address Firewalla sees that device
//     at.
//   - From then on, the agent's secret says which device it is, wherever it
//     sends from, since addresses on a home network change.
//
// Enrollments, reports and history are kept under the device's ID, lan: and
// its MAC address, where a tailnet machine has its node ID. A code or secret
// for one side is worth nothing on the other.

// isLANID reports whether id is of a device on the local network.
func isLANID(id string) bool { return strings.HasPrefix(id, lanPrefix) }

// homeAgentRoutes are what an agent on the home network can use: enrolling,
// reporting its metrics, and uninstalling.
var homeAgentRoutes = map[string]bool{
	"POST /api/agent/enroll":       true,
	"POST /api/agent/heartbeat":    true,
	"DELETE /api/agent/enrollment": true,
}

// lanAgentCaller is checkMachine for a request from the home network: it
// returns the caller that r's bearer token names, or the status and message
// to deny r with.
func (h *handler) lanAgentCaller(r *http.Request, pattern string, need level) (caller, int, string) {
	if !homeAgentRoutes[pattern] {
		return caller{}, http.StatusForbidden, "agents on the home network only report metrics"
	}
	if need == enrollCode {
		id, status, msg := h.checkLANCode(r, bearer(r))
		return caller{node: id, level: anyone}, status, msg
	}
	id, err := h.opts.Store.EnrolledNode(r.Context(), bearer(r))
	switch {
	case errors.Is(err, store.ErrUnknownSecret):
		return caller{}, http.StatusUnauthorized, unknownSecret
	case err != nil:
		h.log.Error("look up an agent's secret", "error", err)
		return caller{}, http.StatusServiceUnavailable, "Bield couldn't check this agent's secret"
	case !isLANID(id):
		h.log.Warn("refused a tailnet agent's secret on the home network", "enrolled", id, "from", r.RemoteAddr)
		return caller{}, http.StatusForbidden, "this agent's secret belongs to a machine on the tailnet, so it only works there"
	}
	return caller{node: id, level: anyone}, 0, ""
}

// checkLANCode returns the ID of the device that code was made for, if r came
// from it, or the status and message to refuse r with.
func (h *handler) checkLANCode(r *http.Request, code string) (id string, status int, msg string) {
	id, err := h.opts.Store.LANCodeDevice(r.Context(), code, time.Now())
	if err != nil {
		status, msg = h.codeDenial(err)
		return "", status, msg
	}
	d, ok := h.lanDeviceByID(r, id)
	if !ok {
		return "", http.StatusNotFound, "Firewalla doesn't list the device this install command is for; try again in a minute"
	}
	from := remoteIP(r)
	if at, err := netip.ParseAddr(d.IP); err != nil || at.Unmap() != from {
		h.log.Warn("refused an install command from another address", "device", id, "address", d.IP, "from", from)
		return "", http.StatusForbidden, "this install command is for " + d.Name + ", and Firewalla doesn't see that device at this machine's address, " +
			from.String() + "; if this is the right machine and its address just changed, try again in a minute"
	}
	return id, 0, ""
}

func remoteIP(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return ip.Unmap()
}

// lanDeviceByID returns the device on the local network with an ID, as the
// latest snapshot has it.
func (h *handler) lanDeviceByID(r *http.Request, id string) (LANDevice, bool) {
	for _, d := range h.opts.Feed.latest(r.Context()).snap.LAN {
		if d.ID == id {
			return d, true
		}
	}
	return LANDevice{}, false
}

// measuresLAN reports whether d is the machine Bield runs on, and Bield
// measures it itself.
func (h *handler) measuresLAN(d LANDevice) bool {
	if d.DeviceID == "" {
		return false
	}
	_, historyID, ok := h.deviceByID(d.DeviceID)
	return ok && historyID == store.HubID && h.opts.Feed.measuresHub()
}

// noHomeNetwork says why a machine without Tailscale can't have an agent.
const noHomeNetwork = "Bield isn't served on the home network, which these agents report over: set BIELD_HOME_LISTEN and BIELD_HOME_NAME"

// newLANCode answers POST /api/lan/{mac}/agent/codes with the commands that
// install the agent on one device of the local network, over the home
// network.
func (h *handler) newLANCode(w http.ResponseWriter, r *http.Request) {
	if h.opts.HomeURL == "" {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: noHomeNetwork})
		return
	}
	d, ok := h.lanDevice(r)
	if !ok {
		h.lanNotFound(w, r)
		return
	}
	if h.measuresLAN(d) {
		h.writeJSON(w, r, http.StatusConflict, ErrorBody{Error: "Bield runs on this machine and measures it itself"})
		return
	}
	now := time.Now()
	code, expires, err := h.opts.Store.NewLANEnrollmentCode(r.Context(), d.ID, callerOf(r).login(), now)
	if err != nil {
		h.fail(w, r, "make an enrollment code", err)
		return
	}
	h.logAction(r, EventKindAgent, d.DeviceID, "Made an install command for the agent on "+d.Name)
	h.writeJSON(w, r, http.StatusCreated, AgentCode{
		InstallCommand:        "curl -fsSL " + shellWord(h.opts.HomeURL+"/api/agent/install/"+code) + " | bash",
		WindowsInstallCommand: agent.WindowsCommand(h.opts.HomeURL + "/api/agent/windows/install/" + code),
		CreatedAt:             now,
		ExpiresAt:             expires,
	})
}

// enrollLAN is enroll for the device on the local network with an ID, whose
// code the router has checked.
func (h *handler) enrollLAN(w http.ResponseWriter, r *http.Request, id string) {
	d, ok := h.lanDeviceByID(r, id)
	if !ok {
		h.lanNotFound(w, r)
		return
	}
	secret, e, err := h.opts.Store.Enroll(r.Context(), bearer(r), id, time.Now())
	if err != nil {
		status, msg := h.codeDenial(err)
		h.writeJSON(w, r, status, ErrorBody{Error: msg})
		return
	}
	h.opts.Feed.Poke()
	h.log.Info("enrolled an agent on the home network", "device", id, "code_by", e.By)
	h.logEvent(r, store.Event{
		Level: string(EventLevelSuccess), Kind: string(EventKindAgent), DeviceID: d.DeviceID, Actor: e.By,
		Message: "The agent on " + d.Name + " enrolled over the home network",
	})
	h.writeJSON(w, r, http.StatusOK, AgentSecret{Secret: secret})
}

// revokeLANAgent answers DELETE /api/lan/{mac}/agent, as revokeAgent does for
// the tailnet's machines. The device needn't be on Firewalla's list anymore.
func (h *handler) revokeLANAgent(w http.ResponseWriter, r *http.Request) {
	mac, ok := lan.CleanMAC(r.PathValue("mac"))
	if !ok {
		h.lanNotFound(w, r)
		return
	}
	id := lanID(mac)
	h.agentsMu.Lock()
	defer h.agentsMu.Unlock()
	revoked, err := h.opts.Store.Revoke(r.Context(), id)
	if err != nil {
		h.fail(w, r, "revoke an agent", err)
		return
	}
	forgot, err := h.forgetReports(r.Context(), id)
	if err != nil {
		h.fail(w, r, "forget an agent", err)
		return
	}
	if !revoked && !forgot {
		h.writeJSON(w, r, http.StatusNotFound, ErrorBody{Error: "this device has no agent"})
		return
	}
	h.opts.Feed.Poke()
	h.log.Info("revoked a device's agent", "device", id, "by", callerOf(r).login())
	h.logAction(r, EventKindAgent, "", "Revoked the agent on "+h.deviceName(r, id))
	w.WriteHeader(http.StatusNoContent)
}

// measured returns the IDs that the pings and the metrics of the device in
// r's path are kept under. The device can be on the local network, which has
// no pings, or on the tailnet with an agent that reports over the home
// network.
func (h *handler) measured(r *http.Request) (pings, metrics string, ok bool) {
	if id := r.PathValue("id"); isLANID(id) {
		_, ok := h.lanDeviceByID(r, id)
		return id, id, ok
	}
	d, historyID, ok := h.device(r)
	if !ok {
		return "", "", false
	}
	if id := h.lanAgentOf(r, d.ID); id != "" {
		historyID = id
	}
	return d.ID, historyID, true
}

// lanAgentOf returns the ID on the local network of the tailnet device with
// an ID, if its agent reports over the home network, or "".
func (h *handler) lanAgentOf(r *http.Request, deviceID string) string {
	for _, d := range h.opts.Feed.latest(r.Context()).snap.Devices {
		if d.ID == deviceID && d.LAN != nil && d.Agent != nil && d.Agent.LAN {
			return d.LAN.ID
		}
	}
	return ""
}

// measureLAN adds what agents reported to the devices on the local network,
// and returns the ones they measure.
func measureLAN(devices []LANDevice, src sources, now time.Time) []machine {
	var machines []machine
	for i := range devices {
		d := &devices[i]
		in := deviceInput{
			device:     tailnet.Device{ID: d.ID, Online: d.Online},
			thresholds: src.thresholdsFor(d.ID), rules: src.global.Rules,
		}
		if !in.lanAgent(src, d.ID) {
			continue
		}
		dev, m := newDevice(tailnet.Snapshot{}, in, now)
		d.Agent, d.Metrics, d.Info = dev.Agent, dev.Metrics, dev.Info
		d.Agent.LAN = true
		if dev.Status == StatusAttention && d.DeviceID == "" {
			d.Status, d.StatusReason = dev.Status, dev.StatusReason
		}
		if m.deviceID != "" {
			machines = append(machines, m)
		}
	}
	return machines
}

// lanAgent makes in's agent the one of the device on the local network with
// an ID, and reports whether it did. A machine can have enrolled on both the
// tailnet and the home network, and its latest enrollment is the one its
// agent uses.
func (in *deviceInput) lanAgent(src sources, id string) bool {
	e, ok := src.enrolled[id]
	if !ok || in.host != nil || (in.enrollment != nil && in.enrollment.At.After(e.At)) {
		return false
	}
	in.enrollment, in.agent = &e, nil
	if r, ok := src.agents[id]; ok {
		in.agent = &r
	}
	return true
}

// lanMachine returns the device on the local network with an ID, with what
// the alerts of its metrics need. One that's on the tailnet too has the
// tailnet's alerts instead.
func lanMachine(snap Snapshot, id string) (Device, bool) {
	for _, d := range snap.LAN {
		if d.ID == id && d.DeviceID == "" {
			return Device{ID: d.ID, Name: d.Name, Metrics: d.Metrics, Agent: d.Agent}, true
		}
	}
	return Device{}, false
}

// lanAlertDevice returns the ID of the device on the local network that the
// alert with key is about, if it's about the device's agent or metrics.
func lanAlertDevice(key string) (kind, id string, ok bool) {
	kind, id, _ = strings.Cut(key, ":")
	switch kind {
	case "agent", "disk", "memory", "cpu":
		return kind, id, isLANID(id)
	}
	return "", "", false
}
