package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/secfile"
)

// A global rate-limit cooldown set before a daemon restart is still in force
// after it. A cleared or expired one stays gone.
func TestGlobalCooldownSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	open := func(key ...[]byte) *Manager {
		t.Helper()
		m, err := NewManager("h", dir, "/bin/true", time.Second, key...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = m.Close() })
		return m
	}

	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	open().SetGlobalCooldown(until, "provider 429")

	m := open()
	st := m.CooldownStatus()
	if !st.Active || !st.Until.Equal(until) || st.Reason != "provider 429" {
		t.Fatalf("after restart: %+v, want active until %s", st, until)
	}
	if !m.inGlobalCooldown() {
		t.Fatal("after restart: session starts would not be refused")
	}

	m.ClearGlobalCooldown()
	if st := open().CooldownStatus(); st.Active {
		t.Fatalf("a cleared cooldown came back: %+v", st)
	}

	// Expired while the daemon was down.
	short := time.Now().Add(100 * time.Millisecond)
	open().SetGlobalCooldown(short, "short")
	time.Sleep(time.Until(short) + 20*time.Millisecond)
	m = open()
	if st := m.CooldownStatus(); st.Active || m.inGlobalCooldown() {
		t.Fatalf("an expired cooldown came back: %+v", st)
	}
	if m.cooldown != nil && !m.cooldown.until.IsZero() {
		t.Fatalf("an expired cooldown was loaded: %s", m.cooldown.until)
	}
}

func TestGlobalCooldownFileSealed(t *testing.T) {
	dir := t.TempDir()
	key := []byte("0123456789abcdef0123456789abcdef")
	m1, err := NewManager("h", dir, "/bin/true", time.Second, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m1.Close() })
	m1.SetGlobalCooldown(time.Now().Add(time.Hour), "sealed-reason")

	raw, err := os.ReadFile(filepath.Join(dir, "cooldown.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !secfile.IsEncrypted(raw) || strings.Contains(string(raw), "sealed-reason") {
		t.Fatalf("cooldown file is not sealed: %q", raw)
	}
	m2, err := NewManager("h", dir, "/bin/true", time.Second, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m2.Close() })
	if st := m2.CooldownStatus(); !st.Active || st.Reason != "sealed-reason" {
		t.Fatalf("after restart with encryption: %+v", st)
	}
}
