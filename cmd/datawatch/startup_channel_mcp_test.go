//go:build !windows

package main

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// startupDaemon is a real daemon in its own HOME, data, temp and tmux folders,
// with a stand-in `claude` and channel bridge first on PATH. The stand-in
// records every call; `claude mcp list` answers only once release() was called.
type startupDaemon struct {
	t         *testing.T
	calls     string
	pids      string
	released  string
	log       string
	baseURL   string
	healthURL string
	webhook   int
	data      string
	home      string
	process   *os.Process
	exited    chan struct{}
	stop      func()
}

const startupHostname = "dw-startup-test"

// startupMaxStarts bounds how many times a start picks its ports again after
// another program took one of them between the choice and the daemon's bind.
const startupMaxStarts = 5

// recorded are the MCP registrations an earlier run on the same data folder
// recorded as its own.
//
// The ports are chosen by listening on port 0 and closing the listener, so
// another program can take one before the daemon binds it. Then the daemon
// logs "address already in use" for that port and the start is repeated with
// fresh ports, up to startupMaxStarts times. Any other failure fails the test
// at once.
func startStartupDaemon(t *testing.T, mcpList string, recorded ...string) *startupDaemon {
	t.Helper()
	return startStartupDaemonAs(t, startupVariant{}, mcpList, recorded...)
}

// upLine replaces the web server's listening line as the sign of a started
// daemon, for a start that has no web server.
type startupVariant struct {
	flags       []string
	webhookPort bool
	upLine      string
	tempFolders []string
	extraYAML   string
	seed        func(dataDir string)
	claude      func(calls, home string) string
	seedHome    func(home string)
	// shortMux puts the tmux folder directly under the temp dir: a long test
	// name makes the tmux socket path longer than the system allows.
	shortMux bool
}

func startStartupDaemonAs(t *testing.T, v startupVariant, mcpList string, recorded ...string) *startupDaemon {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "datawatch")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build daemon: %v\n%s", err, out)
	}
	for start := 1; ; start++ {
		d, taken := startStartupDaemonOnce(t, bin, v, mcpList, recorded)
		if taken == "" {
			return d
		}
		d.stop()
		if start == startupMaxStarts {
			t.Fatalf("%d starts in a row found a chosen port taken by another program (last: %s)", start, taken)
		}
	}
}

// startStartupDaemonOnce makes one start in a folder of its own. It returns
// the started daemon, or the chosen address the daemon could not bind.
func startStartupDaemonOnce(t *testing.T, bin string, v startupVariant, mcpList string, recorded []string) (*startupDaemon, string) {
	t.Helper()
	root := t.TempDir()
	dirs := map[string]string{}
	for _, name := range []string{"home", "data", "tmp", "mux", "bin"} {
		dirs[name] = filepath.Join(root, name)
		if err := os.MkdirAll(dirs[name], 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range v.tempFolders {
		if err := os.MkdirAll(filepath.Join(dirs["tmp"], name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if v.shortMux {
		short, err := os.MkdirTemp("", "m")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(short) })
		dirs["mux"] = short
	}
	d := &startupDaemon{
		t:        t,
		calls:    filepath.Join(root, "claude-calls"),
		pids:     filepath.Join(root, "claude-list-pids"),
		released: filepath.Join(root, "release-mcp-list"),
		log:      filepath.Join(root, "daemon.log"),
		data:     dirs["data"],
		home:     dirs["home"],
	}
	if v.seedHome != nil {
		v.seedHome(dirs["home"])
	}
	if len(recorded) > 0 {
		body := `{"names":["` + strings.Join(recorded, `","`) + `"]}`
		if err := os.WriteFile(filepath.Join(dirs["data"], "channel-mcp-registrations.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if v.seed != nil {
		v.seed(dirs["data"])
	}
	listFile := filepath.Join(root, "mcp-list")
	if err := os.WriteFile(listFile, []byte(mcpList), 0o600); err != nil {
		t.Fatal(err)
	}
	// The wait is bounded so a stand-in left behind ends on its own.
	claude := fmt.Sprintf(`#!/bin/sh
echo "$*" >> '%s'
if [ "$1 $2" = "mcp list" ]; then
  echo $$ >> '%s'
  i=0
  while [ ! -e '%s' ] && [ "$i" -lt 1800 ]; do sleep 0.1; i=$((i+1)); done
  cat '%s'
fi
exit 0
`, d.calls, d.pids, d.released, listFile)
	if v.claude != nil {
		claude = v.claude(d.calls, dirs["home"])
	}
	for name, body := range map[string]string{"claude": claude, "datawatch-channel": "#!/bin/sh\nexit 0\n"} {
		if err := os.WriteFile(filepath.Join(dirs["bin"], name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	freePort := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		return l.Addr().(*net.TCPAddr).Port
	}
	httpPort, tlsPort := freePort(), freePort()
	d.baseURL = fmt.Sprintf("https://127.0.0.1:%d", tlsPort)
	d.healthURL = d.baseURL + "/api/health"
	cfg := filepath.Join(root, "config.yaml")
	if err := os.WriteFile(cfg, []byte(fmt.Sprintf(`data_dir: %s
hostname: %s
server:
  enabled: true
  host: 127.0.0.1
  port: %d
  tls_enabled: true
  tls_port: %d
  tls_auto_generate: true
  token: ""
update:
  enabled: false
`, dirs["data"], startupHostname, httpPort, tlsPort)+d.webhookYAML(v, freePort)+v.extraYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	logFile, err := os.Create(d.log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logFile.Close() })
	daemon := exec.Command(bin, append([]string{"--config", cfg, "start", "--foreground"}, v.flags...)...)
	daemon.Dir = root
	// INVOCATION_ID makes the daemon take itself for supervised: a restart then
	// only exits. Without it a restart starts a detached daemon, which would
	// outlive the test.
	daemon.Env = []string{
		"INVOCATION_ID=dw-startup-test",
		"HOME=" + dirs["home"], "TMPDIR=" + dirs["tmp"], "TMUX_TMPDIR=" + dirs["mux"],
		// The stand-ins and the system's own folders only: with this account's
		// PATH the daemon would run whatever tools are installed on the host.
		"PATH=" + strings.Join([]string{dirs["bin"], "/usr/bin", "/bin"}, string(os.PathListSeparator)),
	}
	daemon.Stdout, daemon.Stderr = logFile, logFile
	// Its own process group, so that nothing it started outlives the test.
	daemon.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := daemon.Start(); err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	exited := make(chan struct{})
	d.process, d.exited = daemon.Process, exited
	go func() {
		_ = daemon.Wait()
		close(exited)
	}()
	var once sync.Once
	d.stop = func() {
		once.Do(func() {
			for _, pid := range d.listPIDs() {
				if syscall.Kill(pid, 0) == nil {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
			d.release()
			_ = daemon.Process.Signal(syscall.SIGTERM)
			select {
			case <-exited:
			case <-time.After(15 * time.Second):
				_ = daemon.Process.Kill()
				<-exited
			}
			_ = syscall.Kill(-daemon.Process.Pid, syscall.SIGKILL)
			for i := 0; i < 500 && syscall.Kill(-daemon.Process.Pid, 0) == nil; i++ {
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
	t.Cleanup(d.stop)

	// The start is up once the health answers. Until then the daemon's log
	// decides: a bind of a chosen port that failed is a retry, anything else
	// that stops the start fails the test now.
	deadline := time.Now().Add(60 * time.Second)
	up := d.healthy
	if v.upLine != "" {
		up = func() bool { return strings.Contains(d.logText(), v.upLine) }
	}
	for !up() {
		if taken := takenPort(d.logText(), httpPort, tlsPort, d.webhook); taken != "" {
			return d, taken
		}
		select {
		case <-exited:
			t.Fatalf("the daemon exited before it was up\ndaemon log tail:\n%s", d.logTail())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("a health answer did not happen\ndaemon log tail:\n%s", d.logTail())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return d, ""
}

func (d *startupDaemon) webhookYAML(v startupVariant, freePort func() int) string {
	if !v.webhookPort {
		return ""
	}
	d.webhook = freePort()
	return fmt.Sprintf("webhook:\n  enabled: true\n  addr: 127.0.0.1:%d\n", d.webhook)
}

func (d *startupDaemon) chat(text string) error {
	resp, err := d.client().Post(fmt.Sprintf("http://127.0.0.1:%d/task", d.webhook), "application/json",
		strings.NewReader(fmt.Sprintf(`{"task":%q}`, text)))
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("webhook: %s", resp.Status)
	}
	return nil
}

// takenPort names the first chosen port that the daemon log reports as
// already in use by another program.
func takenPort(log string, ports ...int) string {
	for _, p := range ports {
		if strings.Contains(log, fmt.Sprintf("tcp 127.0.0.1:%d: bind: address already in use", p)) {
			return fmt.Sprintf("127.0.0.1:%d", p)
		}
	}
	return ""
}

func (d *startupDaemon) release() { _ = os.WriteFile(d.released, nil, 0o600) }

func (d *startupDaemon) callLog() string {
	b, _ := os.ReadFile(d.calls)
	return string(b)
}

func (d *startupDaemon) logText() string {
	b, _ := os.ReadFile(d.log)
	return string(b)
}

func (d *startupDaemon) logTail() string {
	log := d.logText()
	if len(log) > 3000 {
		log = log[len(log)-3000:]
	}
	return log
}

// waitFor is a hang detector: the condition, not the bound, decides the test.
func (d *startupDaemon) waitFor(what string, cond func() bool) {
	d.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			d.t.Fatalf("%s did not happen\nclaude calls:\n%sdaemon log tail:\n%s", what, d.callLog(), d.logTail())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// listPIDs are the stand-in processes that ran `claude mcp list`.
func (d *startupDaemon) listPIDs() []int {
	raw, _ := os.ReadFile(d.pids)
	var pids []int
	for _, f := range strings.Fields(string(raw)) {
		if pid, err := strconv.Atoi(f); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

func (d *startupDaemon) client() *http.Client {
	return &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, // #nosec G402 -- the test daemon's own self-signed certificate
	}}
}

func (d *startupDaemon) healthy() bool {
	resp, err := d.client().Get(d.healthURL)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// `claude mcp list` contacts every MCP server the user has configured, so one
// unreachable server holds it for that client's whole connect timeout. The
// daemon's cleanup of old registrations must not hold the daemon's own start.
func TestDaemonStart_DoesNotWaitForClaudeMCPList(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	d := startStartupDaemon(t, "")
	d.waitFor("a health answer while `claude mcp list` is still unanswered", d.healthy)
	d.waitFor("the cleanup's `claude mcp list` call", func() bool {
		return strings.Contains(d.callLog(), "mcp list")
	})
}

// Rule changed on purpose (docs/operations.md "MCP Channel Cleanup"): an entry of this hostname that no session
// runs is stale whichever data folder made it; other hostnames and the operator's own servers stay.
func TestDaemonStart_RemovesStaleEntriesOfItsHostnameOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	others := []string{
		"datawatch-otherhost-ab12",
		"datawatch-" + startupHostname + "-second-cd34",
		"datawatch",
		"homeassistant",
	}
	gone := []string{
		"datawatch-" + startupHostname + "-ab99", // same hostname, another data folder
		"datawatch-" + startupHostname + "-ef56", // recorded by this data folder
	}
	list := ""
	for _, name := range append(append([]string{}, others...), gone...) {
		list += name + ": x - ok\n"
	}
	d := startStartupDaemonAs(t, startupVariant{seedHome: func(home string) {
		writeUserConfig(t, home, append(append([]string{}, others...), gone...))
	}}, list, gone[1])
	d.release()
	d.waitFor("a health answer", d.healthy)
	for _, name := range gone {
		d.waitFor("the removal of "+name, func() bool {
			return strings.Contains(d.callLog(), "mcp remove "+name+" -s user")
		})
	}
	for _, name := range others {
		if strings.Contains(d.callLog(), "mcp remove "+name+" ") {
			t.Errorf("the daemon removed %s\nclaude calls:\n%s", name, d.callLog())
		}
	}
}

func writeUserConfig(t *testing.T, home string, names []string) {
	t.Helper()
	servers := map[string]any{}
	for _, n := range names {
		servers[n] = map[string]any{"type": "stdio", "command": "x"}
	}
	raw, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// firstListCall starts a daemon whose `claude mcp list` stays unanswered and
// returns the process running it.
func firstListCall(t *testing.T) (*startupDaemon, int) {
	t.Helper()
	d := startStartupDaemon(t, "")
	d.waitFor("a health answer", d.healthy)
	d.waitFor("the cleanup's `claude mcp list` call", func() bool { return len(d.listPIDs()) > 0 })
	return d, d.listPIDs()[0]
}

func TestDaemonStop_EndsTheUnansweredCleanupCall(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	d, pid := firstListCall(t)
	if err := d.process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	d.waitFor("the daemon's exit", func() bool {
		select {
		case <-d.exited:
			return true
		default:
			return false
		}
	})
	// A killed child is gone as soon as it is reaped; a left one runs on.
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("`claude mcp list` (pid %d) still runs after the daemon exited", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A restart replaces the daemon without running any deferred call.
func TestDaemonRestart_EndsTheUnansweredCleanupCall(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	d, pid := firstListCall(t)
	resp, err := d.client().Post(d.baseURL+"/api/restart", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("restart request: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("restart request: %s", resp.Status)
	}
	d.waitFor("the end of the first daemon's `claude mcp list`", func() bool { return syscall.Kill(pid, 0) != nil })
}

// docs/commands.md "datawatch start" flag table: --no-server disables the web
// server only; the daemon and its chat backends keep running.
func TestDaemonStart_NoServerKeepsTheChatBackendRunning(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	d := startStartupDaemonAs(t, startupVariant{
		flags:       []string{"--no-server"},
		webhookPort: true,
		upLine:      "[" + startupHostname + "] datawatch v" + Version + " started.",
	}, "")
	d.waitFor("the webhook listener", func() bool { return d.chat("help") == nil })
	for _, text := range []string{"reload", "schedule spawn task=after-reload cron=0 0 1 1 *"} {
		if err := d.chat(text); err != nil {
			t.Fatalf("chat %q: %v\ndaemon log tail:\n%s", text, err, d.logTail())
		}
	}
	d.waitFor("the chat command sent after reload to be saved", func() bool {
		if strings.Contains(d.logText(), "panic") {
			t.Fatalf("the daemon panicked\ndaemon log tail:\n%s", d.logTail())
		}
		saved, _ := os.ReadFile(filepath.Join(d.data, "schedule.json"))
		return strings.Contains(string(saved), "after-reload")
	})
}
