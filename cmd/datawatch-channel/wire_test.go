package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

const runBridgeEnv = "DATAWATCH_CHANNEL_TEST_RUN_BRIDGE"

// TestMain lets the test binary run as the bridge itself, so the wire test
// below talks to the real main() over real pipes.
func TestMain(m *testing.M) {
	if os.Getenv(runBridgeEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type wireClient struct {
	t     *testing.T
	in    io.Writer
	lines chan string
}

func (c *wireClient) write(line string) {
	c.t.Helper()
	if _, err := io.WriteString(c.in, line+"\n"); err != nil {
		c.t.Fatalf("write to bridge: %v", err)
	}
}

func (c *wireClient) read() map[string]any {
	c.t.Helper()
	select {
	case line, ok := <-c.lines:
		if !ok {
			c.t.Fatal("bridge closed stdout")
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			c.t.Fatalf("not JSON on stdout: %q", line)
		}
		return m
	case <-time.After(5 * time.Second):
		c.t.Fatal("the bridge wrote nothing to stdout within 5s")
		return nil
	}
}

// Claude Code asks server/discover first. It sends initialize only when that
// request is not answered with a discover result, and a message sent to the
// bridge must then reach stdout.
func TestSendReachesStdoutForAClientThatTriesDiscoverFirst(t *testing.T) {
	ports := make(chan int, 1)
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/channel/ready" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Port int `json:"port"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		select {
		case ports <- body.Port:
		default:
		}
	}))
	defer daemon.Close()

	cmd := exec.Command(os.Args[0]) // #nosec G204 -- this test binary
	cmd.Env = []string{runBridgeEnv + "=1", "HOME=" + t.TempDir(),
		"DATAWATCH_API_URL=" + daemon.URL, "CLAUDE_SESSION_ID=host-abcd"}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()

	c := &wireClient{t: t, in: stdin, lines: make(chan string, 16)}
	go func() {
		defer close(c.lines)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			c.lines <- sc.Text()
		}
	}()

	var port int
	select {
	case port = <-ports:
	case <-time.After(10 * time.Second):
		t.Fatal("the bridge never announced its port")
	}

	c.write(`{"jsonrpc":"2.0","id":0,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"claude-code","version":"2.1.332"},"io.modelcontextprotocol/clientCapabilities":{}}}}`)
	discover := c.read()
	if _, accepted := discover["result"]; accepted {
		t.Fatalf("server/discover was answered with a result (%v), so a client would skip initialize, the bridge would never mark it ready, and channel messages would stop. An MCP library upgrade must not ship until this test passes.", discover)
	}
	if e, _ := discover["error"].(map[string]any); e == nil || e["code"] != float64(-32601) || discover["id"] != float64(0) {
		t.Fatalf("server/discover: want method-not-found for id 0, got %v", discover)
	}
	c.write(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"claude-code","version":"2.1.332"}}}`)
	if got, _ := json.Marshal(c.read()); !strings.Contains(string(got), `"claude/channel":{}`) {
		t.Fatalf("initialize reply does not declare claude/channel: %s", got)
	}
	c.write(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	c.write(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	c.read()
	time.Sleep(300 * time.Millisecond) // past the ready flag's short delay

	resp, err := http.Post("http://127.0.0.1:"+strconv.Itoa(port)+"/send", "application/json",
		strings.NewReader(`{"text":"hello","source":"datawatch","session_id":"host-abcd"}`))
	if err != nil {
		t.Fatal(err)
	}
	answer, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	t.Logf("/send answered %s", answer)

	n := c.read()
	if n["method"] != "notifications/claude/channel" {
		t.Fatalf("want the channel notification, got %v", n)
	}
	if params, _ := n["params"].(map[string]any); params["content"] != "hello" {
		t.Fatalf("wrong params: %v", n["params"])
	}
	if got := string(answer); got != `{"ok":true,"delivery":"sent"}` {
		t.Fatalf("/send answer = %s", got)
	}
}
