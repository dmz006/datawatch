package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/secfile"
)

// secureSaltInstall is a data folder and config path used through the real
// secure load and save code.
type secureSaltInstall struct {
	t         *testing.T
	path, dir string
}

func newSecureSaltInstall(t *testing.T) *secureSaltInstall {
	t.Helper()
	root := t.TempDir()
	oldPath, oldMode := cfgPath, secureMode
	t.Cleanup(func() { cfgPath, secureMode = oldPath, oldMode })
	t.Setenv("HOME", root)
	t.Setenv("DATAWATCH_SECURE_PASSWORD", "test-password")
	in := &secureSaltInstall{t: t, path: filepath.Join(root, "config.yaml"), dir: filepath.Join(root, "data")}
	if err := os.MkdirAll(in.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath = in.path
	return in
}

func (in *secureSaltInstall) config() *config.Config {
	cfg := config.DefaultConfig()
	cfg.DataDir = in.dir
	return cfg
}

// start is what a --secure start does to get its config and data key.
func (in *secureSaltInstall) start() (*config.Config, []byte) {
	in.t.Helper()
	secureMode = true
	cfg, key, err := loadConfigAndDeriveKey()
	if err != nil {
		in.t.Fatalf("load: %v", err)
	}
	return cfg, key
}

// secureSave is the write that runStart, `config init` and `setup` make.
func (in *secureSaltInstall) secureSave(cfg *config.Config) {
	in.t.Helper()
	if err := config.SaveSecureKeepingSalt(cfg, in.path, []byte("test-password")); err != nil {
		in.t.Fatalf("secure save: %v", err)
	}
}

// runtimeSave is the write the running daemon makes when a setting changes.
func (in *secureSaltInstall) runtimeSave(cfg *config.Config) {
	in.t.Helper()
	if err := config.Save(cfg, in.path); err != nil {
		in.t.Fatalf("runtime save: %v", err)
	}
}

func (in *secureSaltInstall) seal(key []byte) {
	in.t.Helper()
	if err := secfile.WriteFile(filepath.Join(in.dir, "store.json"), []byte("kept"), 0o600, key); err != nil {
		in.t.Fatal(err)
	}
}

func (in *secureSaltInstall) wantStore(step string, sealedWith, key []byte) {
	in.t.Helper()
	if !bytes.Equal(sealedWith, key) {
		in.t.Fatalf("%s: the data key is not the key the stores were sealed with", step)
	}
	got, err := secfile.ReadFile(filepath.Join(in.dir, "store.json"), key)
	if err != nil || string(got) != "kept" {
		in.t.Fatalf("%s: store read: %q %v", step, got, err)
	}
}

func (in *secureSaltInstall) saltFile() []byte {
	data, err := os.ReadFile(filepath.Join(in.dir, "enc.salt"))
	if err != nil && !os.IsNotExist(err) {
		in.t.Fatal(err)
	}
	return data
}

// The first --secure start over a plain config encrypts the config. Later
// starts must reach the same data key.
func TestFirstSecureStartKeepsTheDataKey(t *testing.T) {
	in := newSecureSaltInstall(t)
	in.runtimeSave(in.config())
	cfg, first := in.start()
	in.seal(first)
	salt := in.saltFile()
	in.secureSave(cfg) // runStart: "Config file encrypted."
	if !isConfigEncrypted(in.path) {
		t.Fatal("config not encrypted")
	}
	_, key := in.start()
	in.wantStore("second start", first, key)
	_, key = in.start()
	in.wantStore("third start", first, key)
	if !bytes.Equal(salt, in.saltFile()) {
		t.Fatal("enc.salt was rewritten")
	}
}

// `config init` and every `setup` command save the encrypted config again.
func TestSecureResaveKeepsTheDataKey(t *testing.T) {
	in := newSecureSaltInstall(t)
	in.secureSave(in.config()) // config encrypted before any store exists
	cfg, first := in.start()
	in.seal(first)
	for _, step := range []string{"first resave", "second resave"} {
		in.secureSave(cfg)
		var key []byte
		cfg, key = in.start()
		in.wantStore(step, first, key)
	}
}

// A setting changed while the daemon runs rewrites the config without its
// header. The next secure start, and the re-encryption it makes, keep the key.
// The install here was encrypted from the beginning and has no enc.salt, as
// earlier versions left it.
func TestRuntimeSaveKeepsTheDataKey(t *testing.T) {
	in := newSecureSaltInstall(t)
	in.secureSave(in.config())
	cfg, first := in.start()
	in.seal(first)
	cfg.Hostname = "changed"
	in.runtimeSave(cfg)
	cfg, key := in.start()
	in.wantStore("start after a runtime save", first, key)
	in.secureSave(cfg) // runStart encrypts it again
	cfg, key = in.start()
	in.wantStore("start after re-encryption", first, key)
	if cfg.Hostname != "changed" {
		t.Fatalf("setting lost: %q", cfg.Hostname)
	}
}

// An enc.salt that is already there is never replaced, even when the config
// header holds another salt. The header stays the one in use.
func TestExistingSaltFileIsNeverRewritten(t *testing.T) {
	in := newSecureSaltInstall(t)
	in.secureSave(in.config())
	_, first := in.start()
	in.seal(first)
	old := []byte("0123456789abcdef")
	if err := os.WriteFile(filepath.Join(in.dir, "enc.salt"), old, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, key := in.start()
	in.wantStore("start beside an older enc.salt", first, key)
	in.secureSave(cfg)
	_, key = in.start()
	in.wantStore("start after a resave", first, key)
	if !bytes.Equal(old, in.saltFile()) {
		t.Fatal("enc.salt was rewritten")
	}
}

// The tests above call the save the daemon and the setup commands call. A call
// of the save that takes a new salt would change the data key of the install.
func TestSecureWritesOfTheDaemonKeepTheSalt(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	keeping := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(src, []byte("config.SaveSecure(")) {
			t.Errorf("%s calls config.SaveSecure; use config.SaveSecureKeepingSalt", f)
		}
		keeping += bytes.Count(src, []byte("config.SaveSecureKeepingSalt("))
	}
	if keeping != 2 {
		t.Errorf("secure config writes = %d, want 2 (first secure start, saveConfigSecure); add a new one to these tests", keeping)
	}
}
