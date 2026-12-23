package api_test

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/manasseh-fikadu/bield/internal/agents"
	"github.com/manasseh-fikadu/bield/internal/alerts"
	"github.com/manasseh-fikadu/bield/internal/api"
	"github.com/manasseh-fikadu/bield/internal/lan"
	"github.com/manasseh-fikadu/bield/internal/settings"
	"github.com/manasseh-fikadu/bield/internal/store"
)

const homeURL = "https://" + homeName

// lanServer is a machine on the home network without Tailscale.
var lanServer = lan.Device{MAC: "aa:bb:cc:00:00:03", IP: netip.MustParseAddr("192.168.1.40"), Name: "nas", Online: true}

const lanServerID = "lan:aa:bb:cc:00:00:03"

// lanAgents returns a hub that's on the home network too, which has the TV,
// alice's laptop and lanServer, and its handler on each side.
func lanAgents(t *testing.T) (opts api.Options, tailnet, home http.Handler) {
	t.Helper()
	opts = withStore(t, testTailnet(), testStore(t), api.Options{HomeName: homeName, HomeURL: homeURL})
	opts.Feed = api.NewFeed(api.FeedOptions{
		Tailnet: opts.Snapshot, Agents: opts.Agents, Checks: opts.Checks, Alerts: opts.Alerts, Store: opts.Store, Settings: opts.Settings,
		LAN: func() lan.Reading {
			return lan.Reading{Devices: []lan.Device{lanTV, lanLaptop, lanServer}, At: time.Now()}
		},
		LANAgents: true,
	})
	app := api.New(opts)
	return opts, app, api.OnHomeNetwork(app)
}

// atHome sends a request from ip on the home network, with a bearer token.
func atHome(t *testing.T, home http.Handler, method, target string, ip netip.Addr, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := homeRequest(t, method, target, body)
	req.RemoteAddr = netip.AddrPortFrom(ip, 40000).String()
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return serve(home, req)
}

// lanCode returns the code of a new install command for the device with a MAC
// address.
func lanCode(t *testing.T, tailnet http.Handler, mac string) string {
	t.Helper()
	rec := send(t, tailnet, http.MethodPost, "/api/lan/"+mac+"/agent/codes", laptopIP, "")
	var c api.AgentCode
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("POST codes = %d %s", rec.Code, rec.Body)
	}
	const start = "curl -fsSL " + homeURL + "/api/agent/install/"
	code, ok := strings.CutPrefix(c.InstallCommand, start)
	if !ok || !strings.HasSuffix(code, " | bash") {
		t.Fatalf("install command = %q, want it to start with %q", c.InstallCommand, start)
	}
	return strings.TrimSuffix(code, " | bash")
}

func lanSecret(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var s api.AgentSecret
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || rec.Code != http.StatusOK || s.Secret == "" {
		t.Fatalf("enroll = %d %s", rec.Code, rec.Body)
	}
	return s.Secret
}

func findLAN(t *testing.T, s api.Snapshot, id string) api.LANDevice {
	t.Helper()
	for _, d := range s.LAN {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("no device %s in %+v", id, s.LAN)
	return api.LANDevice{}
}

func TestLANAgent(t *testing.T) {
	t.Parallel()
	opts, tailnet, home := lanAgents(t)
	code := lanCode(t, tailnet, lanServer.MAC)

	rec := atHome(t, home, http.MethodGet, "/api/agent/install/"+code, lanServer.IP, "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "SERVER_URL='"+homeURL+"'\n") {
		t.Errorf("the install script = %d, want one that reports to %s", rec.Code, homeURL)
	}
	secret := lanSecret(t, atHome(t, home, http.MethodPost, "/api/agent/enroll", lanServer.IP, code, ""))
	if rec := atHome(t, home, http.MethodPost, "/api/agent/heartbeat", lanServer.IP, secret, laptopBeat); rec.Code != http.StatusOK {
		t.Fatalf("heartbeat = %d %s", rec.Code, rec.Body)
	}
	// Its address can change, since the secret says which machine it is.
	if rec := atHome(t, home, http.MethodPost, "/api/agent/heartbeat", netip.MustParseAddr("192.168.1.99"), secret, laptopBeat); rec.Code != http.StatusOK {
		t.Errorf("heartbeat from a new address = %d %s", rec.Code, rec.Body)
	}

	s := opts.Feed.Publish(t.Context())
	d := findLAN(t, s, lanServerID)
	if !s.Hub.LANAgents || d.Agent == nil || !d.Agent.LAN || d.Agent.EnrolledBy != alice || d.Metrics == nil || d.Info == nil || d.Metrics.Disk == nil {
		t.Errorf("lan device = %+v, want its agent and metrics", d)
	}
	if tv := findLAN(t, s, "lan:"+lanTV.MAC); tv.Agent != nil || tv.Metrics != nil {
		t.Errorf("the TV has %+v", tv)
	}
	for _, path := range []string{"/history", "/usage", "/usage/history"} {
		if rec := send(t, tailnet, http.MethodGet, "/api/devices/"+lanServerID+path, phoneIP, ""); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d %s", path, rec.Code, rec.Body)
		}
	}
	var h api.DeviceHistory
	if err := json.Unmarshal(send(t, tailnet, http.MethodGet, "/api/devices/"+lanServerID+"/history?range=1h", phoneIP, "").Body.Bytes(), &h); err != nil || len(h.CPU) == 0 {
		t.Errorf("history = %+v, %v, want the CPU from the heartbeat", h, err)
	}

	if rec := send(t, tailnet, http.MethodDelete, "/api/lan/"+lanServer.MAC+"/agent", phoneIP, ""); rec.Code != http.StatusForbidden {
		t.Errorf("a viewer's revoke = %d, want 403", rec.Code)
	}
	if rec := send(t, tailnet, http.MethodDelete, "/api/lan/"+lanServer.MAC+"/agent", laptopIP, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := atHome(t, home, http.MethodPost, "/api/agent/heartbeat", lanServer.IP, secret, laptopBeat); rec.Code != http.StatusUnauthorized {
		t.Errorf("heartbeat after the revoke = %d, want 401", rec.Code)
	}
	if rec := atHome(t, home, http.MethodPost, "/api/agent/enroll", lanServer.IP, code, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("enroll with a revoked agent's code = %d, want 401", rec.Code)
	}
	if d := findLAN(t, opts.Feed.Publish(t.Context()), lanServerID); d.Agent != nil || d.Metrics != nil {
		t.Errorf("after the revoke, the device has %+v", d)
	}
	if rec := send(t, tailnet, http.MethodDelete, "/api/lan/"+lanServer.MAC+"/agent", laptopIP, ""); rec.Code != http.StatusNotFound {
		t.Errorf("a second revoke = %d, want 404", rec.Code)
	}
}

func TestLANAgent_refused(t *testing.T) {
	t.Parallel()
	opts, tailnet, home := lanAgents(t)
	st := opts.Store
	code := lanCode(t, tailnet, lanServer.MAC)
	expired, _, err := st.NewLANEnrollmentCode(t.Context(), lanServerID, alice, time.Now().Add(-2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	gone, _, err := st.NewLANEnrollmentCode(t.Context(), "lan:aa:bb:cc:00:00:09", alice, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tailnetCode, tailnetSecret := newCode(t, st, time.Now()), enrolled(t, st, "server")

	for _, tt := range []struct {
		name, code string
		from       netip.Addr
		want       int
	}{
		{"another device", code, tvIP, http.StatusForbidden},
		{"an expired code", expired, lanServer.IP, http.StatusUnauthorized},
		{"a made-up code", "NOPE", lanServer.IP, http.StatusUnauthorized},
		{"no code", "", lanServer.IP, http.StatusUnauthorized},
		{"a code for the tailnet", tailnetCode, lanServer.IP, http.StatusUnauthorized},
		{"a device Firewalla doesn't list", gone, lanServer.IP, http.StatusNotFound},
	} {
		if rec := atHome(t, home, http.MethodPost, "/api/agent/enroll", tt.from, tt.code, ""); rec.Code != tt.want {
			t.Errorf("%s: enroll = %d %s, want %d", tt.name, rec.Code, rec.Body, tt.want)
		}
		if tt.code == "" {
			continue
		}
		if rec := atHome(t, home, http.MethodGet, "/api/agent/install/"+tt.code, tt.from, "", ""); !strings.Contains(rec.Body.String(), "t install the agent: ") {
			t.Errorf("%s: the install script isn't a refusal", tt.name)
		}
	}
	if e, err := st.Enrollments(t.Context()); err != nil || len(e) != 1 {
		t.Errorf("enrollments = %v, %v, want only the server's", e, err)
	}

	// A code or a secret for one side doesn't work on the other.
	if rec := sendAs(t, tailnet, http.MethodPost, "/api/agent/enroll", laptopIP, code, ""); rec.Code != http.StatusForbidden {
		t.Errorf("the code on the tailnet = %d, want 403", rec.Code)
	}
	if rec := atHome(t, home, http.MethodPost, "/api/agent/heartbeat", lanServer.IP, tailnetSecret, laptopBeat); rec.Code != http.StatusForbidden {
		t.Errorf("a tailnet agent's secret at home = %d, want 403", rec.Code)
	}
	secret := lanSecret(t, atHome(t, home, http.MethodPost, "/api/agent/enroll", lanServer.IP, code, ""))
	if rec := sendBeat(t, tailnet, laptopIP, secret, laptopBeat); rec.Code != http.StatusForbidden {
		t.Errorf("a home agent's secret on the tailnet = %d, want 403", rec.Code)
	}

	// The secret opens nothing but the agent's own routes.
	for _, path := range []string{"/api/agent/sessions", "/api/agent/threads", "/api/agent/inference"} {
		if rec := atHome(t, home, http.MethodPost, path, lanServer.IP, secret, "{}"); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s at home = %d, want 403", path, rec.Code)
		}
	}
	for _, path := range []string{"/api/snapshot", "/api/devices/" + lanServerID + "/history", "/api/tokens"} {
		if rec := atHome(t, home, http.MethodGet, path, lanServer.IP, secret, ""); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s with an agent's secret = %d, want 403", path, rec.Code)
		}
	}
	if rec := send(t, tailnet, http.MethodPost, "/api/lan/"+lanServer.MAC+"/agent/codes", phoneIP, ""); rec.Code != http.StatusForbidden {
		t.Errorf("a viewer's install command = %d, want 403", rec.Code)
	}

	// Uninstalling gives the secret back.
	if rec := atHome(t, home, http.MethodDelete, "/api/agent/enrollment", lanServer.IP, secret, ""); rec.Code != http.StatusNoContent {
		t.Errorf("uninstall = %d %s", rec.Code, rec.Body)
	}
	if _, err := st.EnrolledNode(t.Context(), secret); err == nil {
		t.Error("the secret still works after uninstalling")
	}
}

func TestLANAgent_noHomeNetwork(t *testing.T) {
	t.Parallel()
	h := api.New(withLAN(t, testTailnet(), testStore(t), nil, lanServer))
	if rec := send(t, h, http.MethodPost, "/api/lan/"+lanServer.MAC+"/agent/codes", laptopIP, ""); rec.Code != http.StatusConflict {
		t.Errorf("an install command without the home network = %d, want 409", rec.Code)
	}
}

// A tailnet machine whose agent reports over the home network shows it on
// its own page, and in the alerts of the tailnet's machines.
func TestLANAgent_onTheTailnetToo(t *testing.T) {
	t.Parallel()
	opts, tailnet, home := lanAgents(t)
	st := opts.Store
	old := enrolled(t, st, "laptop")
	if rec := sendBeat(t, tailnet, laptopIP, old, laptopBeat); rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body)
	}
	if d := findDevice(t, opts.Feed.Publish(t.Context()), "laptop"); d.Agent == nil || d.Agent.LAN {
		t.Fatalf("agent = %+v, want the tailnet's", d.Agent)
	}
	time.Sleep(2 * time.Millisecond) // Enrollments are kept to the millisecond.

	secret := lanSecret(t, atHome(t, home, http.MethodPost, "/api/agent/enroll", lanLaptop.IP, lanCode(t, tailnet, lanLaptop.MAC), ""))
	beat := strings.Replace(laptopBeat, `"diskUsed":100`, `"diskUsed":970`, 1)
	if rec := atHome(t, home, http.MethodPost, "/api/agent/heartbeat", lanLaptop.IP, secret, beat); rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body)
	}
	s := opts.Feed.Publish(t.Context())
	d := findDevice(t, s, "laptop")
	if d.Agent == nil || !d.Agent.LAN || d.Metrics == nil || d.Metrics.Disk.Used < 900 {
		t.Errorf("laptop = %+v, want what its agent on the home network reported", d)
	}
	var disk []api.Alert
	for _, a := range s.Alerts {
		if strings.HasPrefix(a.Title, "Disk ") {
			disk = append(disk, a)
		}
	}
	if len(disk) != 1 || disk[0].DeviceID != "laptop" || disk[0].Source != api.AlertSourceMetrics {
		t.Errorf("disk alerts = %+v, want one, of the laptop", disk)
	}
	// Revoking the machine's agent revokes both.
	if rec := send(t, tailnet, http.MethodDelete, "/api/devices/laptop/agent", laptopIP, ""); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Code, rec.Body)
	}
	if e, err := st.Enrollments(t.Context()); err != nil || len(e) != 0 {
		t.Errorf("enrollments = %v, %v, want none", e, err)
	}
}

func TestLANAgent_alerts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, testLANAgentAlerts)
}

func testLANAgentAlerts(t *testing.T) {
	opts, _, _ := lanAgents(t)
	code, _, err := opts.Store.NewLANEnrollmentCode(t.Context(), lanServerID, alice, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := opts.Store.Enroll(t.Context(), code, lanServerID, time.Now()); err != nil {
		t.Fatal(err)
	}
	record := func(used string, at time.Time) {
		t.Helper()
		var hb agents.Heartbeat
		if err := json.Unmarshal([]byte(strings.Replace(laptopBeat, `"diskUsed":100`, `"diskUsed":`+used, 1)), &hb); err != nil {
			t.Fatal(err)
		}
		if _, err := opts.Agents.Record(t.Context(), lanServerID, hb, at); err != nil {
			t.Fatal(err)
		}
	}
	titles := func() string {
		var out []string
		for _, a := range opts.Feed.Publish(t.Context()).Alerts {
			if a.Source == api.AlertSourceLAN {
				out = append(out, a.Title)
			}
		}
		return strings.Join(out, ", ")
	}
	record("950", time.Now())
	if got, want := titles(), "Disk 95% full on nas"; got != want {
		t.Errorf("alerts = %q, want %q", got, want)
	}
	if d := findLAN(t, opts.Feed.Publish(t.Context()), lanServerID); d.Status != api.StatusAttention || d.StatusReason != "Disk 95% full" {
		t.Errorf("status = %s %q", d.Status, d.StatusReason)
	}
	// An agent that stopped says nothing about the disk now, so its alert stays.
	// Longer than it takes to resolve an alert whose data is fresh.
	time.Sleep(time.Hour)
	titles()
	time.Sleep(time.Hour)
	if got := titles(); !strings.Contains(got, "Agent on nas stopped reporting") || !strings.Contains(got, "Disk 95% full on nas") {
		t.Errorf("alerts after it stopped = %q, want both", got)
	}
	record("100", time.Now())
	titles()
	time.Sleep(alerts.ResolveAfter)
	record("100", time.Now())
	if got := titles(); got != "" {
		t.Errorf("alerts after it's back and has space = %q, want none", got)
	}
	if err := opts.Store.SetDeviceSettings(t.Context(), lanServerID, store.DeviceSettings{DisplayName: "Storage"}); err != nil {
		t.Fatal(err)
	}
	record("950", time.Now())
	if got, want := titles(), "Disk 95% full on Storage"; got != want {
		t.Errorf("alerts = %q, want %q", got, want)
	}
}

// TestLANAgent_script runs the real install and uninstall commands on this
// machine, against a hub that serves the home network over HTTPS and takes
// 127.0.0.1 for a device that Firewalla lists.
func TestLANAgent_script(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the scripts install a systemd service on Linux, and a LaunchAgent on macOS")
	}
	for _, tool := range []string{"bash", "curl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s to run the scripts with", tool)
		}
	}
	t.Parallel()
	here := lan.Device{MAC: "aa:bb:cc:00:00:04", IP: netip.MustParseAddr("127.0.0.1"), Name: "nuc", Online: true}
	srv := httptest.NewUnstartedServer(nil)
	opts := withStore(t, testTailnet(), testStore(t), api.Options{HomeName: "127.0.0.1", HomeURL: "https://" + srv.Listener.Addr().String()})
	opts.Feed = api.NewFeed(api.FeedOptions{
		Tailnet: opts.Snapshot, Agents: opts.Agents, Checks: opts.Checks, Alerts: opts.Alerts, Store: opts.Store, Settings: opts.Settings,
		LAN:       func() lan.Reading { return lan.Reading{Devices: []lan.Device{here}, At: time.Now()} },
		LANAgents: true,
	})
	app := api.New(opts)
	srv.Config.Handler = api.OnHomeNetwork(app)
	srv.StartTLS()
	t.Cleanup(srv.Close)

	home, bin := t.TempDir(), t.TempDir()
	for _, name := range []string{"systemctl", "loginctl"} {
		writeStub(t, bin, name, "exit 0\n")
	}
	writeStub(t, bin, "id", idStub("1000", "alice"))
	ca := filepath.Join(bin, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(command string) (string, error) {
		t.Helper()
		//nolint:gosec // G204: the commands are the ones Bield gives admins.
		cmd := exec.CommandContext(t.Context(), "bash", "-c", command)
		cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+bin+":"+os.Getenv("PATH"), "CURL_CA_BUNDLE="+ca)
		cmd.WaitDelay = 10 * time.Second
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	rec := send(t, app, http.MethodPost, "/api/lan/"+here.MAC+"/agent/codes", laptopIP, "")
	var code api.AgentCode
	if err := json.Unmarshal(rec.Body.Bytes(), &code); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("POST codes = %d %s", rec.Code, rec.Body)
	}
	if out, err := run(code.InstallCommand); err != nil || !strings.Contains(out, "Done.") {
		t.Fatalf("the install command failed: %v\n%s", err, out)
	}
	if r, ok := opts.Agents.Reports()["lan:"+here.MAC]; !ok || r.Info.Hostname == "" || r.Sample.Mem.Total == 0 {
		t.Errorf("reports = %+v, want this machine's", opts.Agents.Reports())
	}
	if out, err := run("curl -fsSL " + opts.HomeURL + "/api/agent/uninstall.sh | bash"); err != nil || !strings.Contains(out, "Bield forgot this machine's agent.") {
		t.Errorf("the uninstall command failed: %v\n%s", err, out)
	}
	if e, err := opts.Store.Enrollments(t.Context()); err != nil || len(e) != 0 {
		t.Errorf("enrollments after uninstalling = %v, %v, want none", e, err)
	}
}

// An admin on the home network who installs the agent on a tailnet machine
// gets a command with the tailnet address, since its code works nowhere else.
func TestTailnetCommand_fromHome(t *testing.T) {
	t.Parallel()
	for _, public := range []string{"", homeURL} {
		opts := withStore(t, testTailnet(), testStore(t), api.Options{AppURL: "https://" + bieldHost, HomeName: homeName, HomeURL: homeURL})
		if public != "" {
			if _, _, err := opts.Settings.Update(t.Context(), func(s *settings.Settings) error {
				s.General.PublicURL = public
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		app := api.New(opts)
		home := api.OnHomeNetwork(app)
		if err := opts.Store.SetPassword(t.Context(), alice, password); err != nil {
			t.Fatal(err)
		}
		rec := serve(home, homeRequest(t, http.MethodPost, "/api/agent/codes", "", signIn(t, home, alice)))
		var c api.AgentCode
		if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil || rec.Code != http.StatusCreated {
			t.Fatalf("POST codes at home = %d %s", rec.Code, rec.Body)
		}
		code, ok := strings.CutPrefix(c.InstallCommand, "curl -fsSL https://"+bieldHost+"/api/agent/install/")
		if !ok || !strings.Contains(c.WindowsInstallCommand, "https://"+bieldHost+"/") {
			t.Fatalf("public URL %q: commands = %q, %q, want the tailnet address", public, c.InstallCommand, c.WindowsInstallCommand)
		}
		// The same code at home says what to do instead.
		code = strings.TrimSuffix(code, " | bash")
		if rec := atHome(t, home, http.MethodGet, "/api/agent/install/"+code, lanServer.IP, "", ""); !strings.Contains(rec.Body.String(), "only works over Tailscale") {
			t.Errorf("the script at home = %s", rec.Body)
		}
	}
}
