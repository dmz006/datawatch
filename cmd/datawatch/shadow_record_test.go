package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/secfile"
)

const shadowAsk = "fix the login crash: users report the zzq-private-word handler no longer completes"

type shadowRig struct {
	cfg  *config.Config
	amgr *autonomouspkg.Manager
	dir  string
	file string
	logs *bytes.Buffer
}

func newShadowRig(t *testing.T) *shadowRig {
	t.Helper()
	cfg := deliveryTestConfig(t)
	dir := t.TempDir()
	amgr, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	amgr.SetProjectLinkProjectsFn(func() map[string]autonomouspkg.ProjectLinkProject {
		return map[string]autonomouspkg.ProjectLinkProject{"proj": {Dir: dir}}
	})
	logs := &bytes.Buffer{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &shadowRig{cfg: cfg, amgr: amgr, dir: dir, logs: logs,
		file: filepath.Join(cfg.DataDir, "delivery", "shadow-requests.json")}
}

// start wires the request sources as a daemon start does; a new call is a restart. Nil password: no key.
func (r *shadowRig) start(t *testing.T, password []byte) *deliveryWiring {
	t.Helper()
	w := deliveryTestWiring()
	if password != nil {
		if err := w.openKey(r.cfg, password); err != nil {
			t.Fatal(err)
		}
		if err := w.key.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := w.key.SealDone(); err != nil {
			t.Fatal(err)
		}
	}
	reqs, err := delivery.OpenRequests(delivery.RequestOptions{
		Dir: filepath.Join(r.cfg.DataDir, "queue.d"), Key: []byte(strings.Repeat("k", 32))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w.startRequests(ctx, deliveryDeps{cfg: r.cfg, autonomy: r.amgr, firstPassDelay: time.Hour}, reqs)
	return w
}

func (r *shadowRig) bug(t *testing.T) string {
	t.Helper()
	prd, err := r.amgr.CreatePRD(shadowAsk, r.dir, "opencode", "", autonomouspkg.EffortNormal)
	if err != nil {
		t.Fatal(err)
	}
	return prd.ID
}

func (r *shadowRig) refile(t *testing.T, id string) {
	t.Helper()
	if _, err := autonomouspkg.NewAPI(r.amgr).SetPRDKind(id, "bug"); err != nil {
		t.Fatal(err)
	}
}

func (r *shadowRig) lines() int { return strings.Count(r.logs.String(), "shadow request (recorded") }

func (r *shadowRig) read(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(r.file)
	if err != nil {
		t.Fatalf("the record-only request is not on disk: %v", err)
	}
	return data
}

type keptRecord struct {
	Key      string         `json:"key"`
	Kind     string         `json:"kind"`
	Role     string         `json:"role"`
	Scope    delivery.Scope `json:"scope"`
	At       time.Time      `json:"at"`
	AskBytes int            `json:"ask_bytes"`
}

func keptRecords(t *testing.T, data []byte) []keptRecord {
	t.Helper()
	var f struct {
		Requests []keptRecord `json:"requests"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return f.Requests
}

// Source: docs/datawatch-definitions.md, "Recorded, not delivered": the file, and no second record after a restart.
func TestShadowRecordIsKeptWithoutTheAskText(t *testing.T) {
	r := newShadowRig(t)
	r.start(t, nil)
	before := time.Now().Add(-time.Second)
	first := r.bug(t)
	second := r.bug(t)

	data := r.read(t)
	if bytes.Contains(data, []byte("zzq-private-word")) || bytes.Contains(data, []byte("Act on the bug")) {
		t.Fatalf("the ask text is in the file: %s", data)
	}
	got := keptRecords(t, data)
	if len(got) != 2 || got[0].Key != "bug:"+first+":1" || got[1].Key != "bug:"+second+":1" {
		t.Fatalf("records: %+v", got)
	}
	if g := got[0]; g.Kind != "bug" || g.Role != "supervisor" || g.Scope.Kind != delivery.ScopeProject || g.Scope.ID != "proj" ||
		g.AskBytes != len("Act on the bug filed as Automaton "+first+".") || g.At.Before(before) || g.At.After(time.Now()) {
		t.Fatalf("record: %+v", g)
	}

	r.start(t, nil)
	r.refile(t, first)
	r.refile(t, second)
	if n := r.lines(); n != 2 {
		t.Fatalf("%d requests recorded, want 2: a restart recorded one again\n%s", n, r.logs)
	}
	if got := keptRecords(t, r.read(t)); len(got) != 2 {
		t.Fatalf("after the restart: %+v", got)
	}
}

// Source: docs/datawatch-definitions.md, "Recorded, not delivered": on an install with a key the file is sealed.
func TestShadowRecordIsSealedWithAKey(t *testing.T) {
	r := newShadowRig(t)
	w := r.start(t, []byte("pw"))
	id := r.bug(t)

	data := r.read(t)
	if !secfile.IsEncrypted(data) {
		t.Fatalf("the file is plain: %s", data)
	}
	plain, err := secfile.Decrypt(data, w.key.Key())
	if err != nil {
		t.Fatal(err)
	}
	if got := keptRecords(t, plain); len(got) != 1 || got[0].Key != "bug:"+id+":1" {
		t.Fatalf("records: %+v", got)
	}
	r.start(t, []byte("pw"))
	r.refile(t, id)
	if n := r.lines(); n != 1 {
		t.Fatalf("%d requests recorded, want 1: the sealed file was not read\n%s", n, r.logs)
	}
}

// Source: docs/datawatch-definitions.md, "Recorded, not delivered": a file that cannot be read is left as it is.
func TestShadowRecordLeavesAnUnreadableFile(t *testing.T) {
	sealedElsewhere, err := secfile.Encrypt([]byte(`{"requests":[]}`), []byte(strings.Repeat("x", 32)))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		body     []byte
		password []byte
	}{
		"not JSON, no key":                 {[]byte("not json {"), nil},
		"sealed, and the install has none": {sealedElsewhere, nil},
		"sealed with another key":          {sealedElsewhere, []byte("pw")},
		"plain on a secure install":        {[]byte(`{"requests":[]}`), []byte("pw")},
	} {
		t.Run(name, func(t *testing.T) {
			r := newShadowRig(t)
			if err := os.MkdirAll(filepath.Dir(r.file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(r.file, c.body, 0o600); err != nil {
				t.Fatal(err)
			}
			r.start(t, c.password)
			id := r.bug(t)
			r.refile(t, id)
			if got := r.read(t); !bytes.Equal(got, c.body) {
				t.Fatalf("the file was changed to: %q", got)
			}
			if n := r.lines(); n != 1 {
				t.Fatalf("%d requests recorded, want 1 kept in memory\n%s", n, r.logs)
			}
			if !strings.Contains(r.logs.String(), "shadow-requests.json is left as it is") {
				t.Fatalf("nothing says the file was not used:\n%s", r.logs)
			}
		})
	}

	// A file that could be replaced but not read: replacing it would lose what it holds.
	t.Run("cannot be read", func(t *testing.T) {
		r := newShadowRig(t)
		body := []byte(`{"requests":[]}`)
		if err := os.MkdirAll(filepath.Dir(r.file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(r.file, body, 0o000); err != nil {
			t.Fatal(err)
		}
		r.start(t, nil)
		r.bug(t)
		if err := os.Chmod(r.file, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := r.read(t); !bytes.Equal(got, body) {
			t.Fatalf("the file was changed to: %q", got)
		}
		if n := r.lines(); n != 1 || !strings.Contains(r.logs.String(), "shadow-requests.json is left as it is") {
			t.Fatalf("lines %d:\n%s", n, r.logs)
		}
	})
}

// Source: docs/datawatch-definitions.md, "Recorded, not delivered": sealed when a key is added to the install.
func TestShadowRecordPlainFileIsSealedAtTheSecureStart(t *testing.T) {
	r := newShadowRig(t)
	r.start(t, nil)
	id := r.bug(t)
	if secfile.IsEncrypted(r.read(t)) {
		t.Fatal("sealed with no key")
	}

	w := deliveryTestWiring()
	if err := w.openKey(r.cfg, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := w.start(ctx, deliveryDeps{cfg: r.cfg, sessions: wireTestManager(t, r.cfg), autonomy: r.amgr, firstPassDelay: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if !secfile.IsEncrypted(r.read(t)) {
		t.Fatalf("not sealed at the secure start: %s\n%s", r.read(t), r.logs)
	}
	r.refile(t, id)
	if n := r.lines(); n != 1 {
		t.Fatalf("%d requests recorded, want 1: the sealed records were not loaded\n%s", n, r.logs)
	}
}

// Source: docs/datawatch-definitions.md, "Recorded, not delivered": a plain file is sealed while plain records are adopted.
func TestShadowRecordPlainFileIsSealedByTheSourcesAtTheAdoptingTime(t *testing.T) {
	r := newShadowRig(t)
	r.start(t, nil)
	id := r.bug(t)

	w := deliveryTestWiring()
	if err := w.openKey(r.cfg, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	// Committed and not SealDone: the adopting time is still open.
	if err := w.key.Commit(); err != nil {
		t.Fatal(err)
	}
	reqs, err := delivery.OpenRequests(delivery.RequestOptions{
		Dir: filepath.Join(r.cfg.DataDir, "queue2.d"), Key: []byte(strings.Repeat("k", 32))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.startRequests(ctx, deliveryDeps{cfg: r.cfg, autonomy: r.amgr, firstPassDelay: time.Hour}, reqs)
	if !secfile.IsEncrypted(r.read(t)) {
		t.Fatalf("not sealed: %s\n%s", r.read(t), r.logs)
	}
	r.refile(t, id)
	if n := r.lines(); n != 1 {
		t.Fatalf("%d requests recorded, want 1\n%s", n, r.logs)
	}
}
