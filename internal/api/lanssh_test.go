package api_test

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/docker"
	"github.com/manasseh-fikadu/bield/internal/hostmetrics"
	"github.com/manasseh-fikadu/bield/internal/lan"
	"github.com/manasseh-fikadu/bield/internal/ssh"
	"github.com/manasseh-fikadu/bield/internal/ssh/sshtest"
	"github.com/manasseh-fikadu/bield/internal/tailnet"
)

// lanSSH is lanAgents with a fake sshd on lanServer.
func lanSSH(t *testing.T) (opts api.Options, h http.Handler, sshd *sshtest.Server) {
	t.Helper()
	sshd = sshtest.New()
	t.Cleanup(sshd.Close)
	tn, st := testTailnet(), testStore(t)
	reading := func() lan.Reading {
		return lan.Reading{Devices: []lan.Device{lanTV, lanLaptop, lanServer}, At: time.Now()}
	}
	opts = withStore(t, tn, st, api.Options{HomeName: homeName, HomeURL: homeURL})
	opts.SSH = ssh.NewManager(ssh.Options{
		KeyDir: t.TempDir(), Store: st, Tailnet: opts.Snapshot, Dial: tn.Dial,
		DialLocal: sshtest.Route(map[string]*sshtest.Server{lanServer.IP.String(): sshd}),
		LAN: func() []tailnet.Device {
			return api.LANMachines(reading(), opts.Snapshot(), opts.Agents.Reports())
		},
		LocalAddr: func(netip.Addr) (netip.Addr, bool) { return netip.MustParseAddr("192.168.1.2"), true },
	})
	opts.Docker = docker.NewFleet(nil, opts.SSH.DialDocker)
	t.Cleanup(opts.Docker.Close)
	opts.Feed = api.NewFeed(api.FeedOptions{
		Tailnet: opts.Snapshot, Agents: opts.Agents, Checks: opts.Checks, Alerts: opts.Alerts, Store: st, Settings: opts.Settings,
		LAN: reading, LANAgents: true, SSH: opts.SSH.Access, LANMachines: opts.SSH.LAN,
	})
	key, err := opts.SSH.Key()
	if err != nil {
		t.Fatal(err)
	}
	sshd.Authorize(key.PublicKey())
	sshd.Handle(func(*sshtest.Exec) int { return 0 })
	return opts, api.New(opts), sshd
}

const lanSSHPath = "/api/devices/" + lanServerID + "/ssh"

func decodeSSH(t *testing.T, body []byte) api.DeviceSSH {
	t.Helper()
	var out api.DeviceSSH
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLANSSH(t *testing.T) {
	t.Parallel()
	opts, h, sshd := lanSSH(t)

	rec := send(t, h, http.MethodGet, lanSSHPath+"?os=linux", laptopIP, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `from=\"192.168.1.2\"`) {
		t.Fatalf("GET ssh = %d %s, want a key that works from the hub's home address", rec.Code, rec.Body)
	}
	rec = send(t, h, http.MethodPut, lanSSHPath, laptopIP, `{"user":"alice","os":"linux"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT ssh = %d %s", rec.Code, rec.Body)
	}

	// Nothing opens before an admin trusts the host key.
	rec = send(t, h, http.MethodPost, lanSSHPath+"/check", laptopIP, "")
	got := decodeSSH(t, rec.Body.Bytes())
	if got.State != api.SSHStateHostKeyNew || got.OfferedKey == "" || got.HostKey != "" {
		t.Fatalf("check = %d %+v, want a host key to trust", rec.Code, got)
	}
	for _, path := range []string{"/files/list?path=/", "/disk/usage?path=/", "/docker/containers", "/editor"} {
		if rec := send(t, h, http.MethodGet, "/api/devices/"+lanServerID+path, laptopIP, ""); rec.Code < 400 {
			t.Errorf("GET %s = %d %s, want it refused before the key is trusted", path, rec.Code, rec.Body)
		}
	}
	if n := sshd.Logins(); len(n) != 0 {
		t.Fatalf("logins = %q before the key was trusted, want none", n)
	}

	rec = send(t, h, http.MethodPut, lanSSHPath+"/host-key", laptopIP, `{"fingerprint":"`+got.OfferedKey+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("trust = %d %s", rec.Code, rec.Body)
	}
	rec = send(t, h, http.MethodPost, lanSSHPath+"/check", laptopIP, "")
	if s := decodeSSH(t, rec.Body.Bytes()); s.State != api.SSHStateOK {
		t.Fatalf("check = %d %s, want it to work", rec.Code, rec.Body)
	}
	if n := sshd.Logins(); len(n) == 0 {
		t.Error("nothing logged in to the machine")
	}

	opts.Feed.Publish(t.Context())
	snap := func(from netip.Addr) (s api.Snapshot) {
		if err := json.Unmarshal(send(t, h, http.MethodGet, "/api/snapshot", from, "").Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	admin := findLAN(t, snap(laptopIP), lanServerID)
	if admin.SSH == nil || admin.SSH.State != api.SSHStateOK || admin.OS != "linux" {
		t.Errorf("an admin gets %+v", admin)
	}
	if viewer := findLAN(t, snap(phoneIP), lanServerID); viewer.SSH != nil {
		t.Errorf("a viewer gets the SSH access: %+v", viewer.SSH)
	}
}

func TestLANSSH_refused(t *testing.T) {
	t.Parallel()
	_, h, _ := lanSSH(t)
	body := `{"user":"alice","os":"linux"}`
	for _, tt := range []struct {
		name, id, body string
		from           netip.Addr
		want           int
	}{
		{"a viewer", lanServerID, body, phoneIP, http.StatusForbidden},
		{"no system", lanServerID, `{"user":"alice"}`, laptopIP, http.StatusBadRequest},
		{"a system Bield can't log in to", lanServerID, `{"user":"alice","os":"tvOS"}`, laptopIP, http.StatusBadRequest},
		{"a device Firewalla doesn't list", "lan:aa:bb:cc:00:00:99", body, laptopIP, http.StatusNotFound},
		{"an address", "lan:192.168.1.40", body, laptopIP, http.StatusNotFound},
		{"one that's on the tailnet too", "lan:" + lanLaptop.MAC, body, laptopIP, http.StatusNotFound},
	} {
		rec := send(t, h, http.MethodPut, "/api/devices/"+url.PathEscape(tt.id)+"/ssh", tt.from, tt.body)
		if rec.Code != tt.want {
			t.Errorf("%s: PUT ssh = %d %s, want %d", tt.name, rec.Code, rec.Body, tt.want)
		}
	}
}

func TestLANMachines(t *testing.T) {
	t.Parallel()
	status, err := testTailnet().Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r := lan.Reading{Devices: []lan.Device{lanTV, lanLaptop, lanServer}}
	if got := api.LANMachines(r, tailnet.Snapshot{}, nil); got != nil {
		t.Errorf("before the tailnet is known, LANMachines = %+v, want none", got)
	}
	for version, want := range map[string]string{
		"": "", "Debian GNU/Linux 13 (trixie)": "linux", "macOS 26.1": "macOS", "Windows 11 Pro": "windows", "Microsoft Windows 11": "windows",
	} {
		reports := map[string]agents.Report{lanServerID: {Info: hostmetrics.Info{OSVersion: version}}}
		got := api.LANMachines(r, tailnet.Snapshot{Status: status}, reports)
		if len(got) != 2 || got[1].ID != lanServerID || got[1].OS != want {
			t.Errorf("with %q, LANMachines = %+v, want the TV and the server on %q", version, got, want)
		}
	}
}
