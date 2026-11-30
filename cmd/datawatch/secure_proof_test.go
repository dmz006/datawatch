package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/secfile"
)

// snapshot is every file under the install, so a test can tell that nothing
// was written, made or removed.
func (in *secureSaltInstall) snapshot() string {
	in.t.Helper()
	root := filepath.Dir(in.path)
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out = append(out, p+"="+string(data))
		return nil
	})
	if err != nil {
		in.t.Fatal(err)
	}
	sort.Strings(out)
	return strings.Join(out, "\x00")
}

func (in *secureSaltInstall) write(name string, data, key []byte) {
	in.t.Helper()
	p := filepath.Join(in.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		in.t.Fatal(err)
	}
	if err := secfile.WriteFile(p, data, 0o600, key); err != nil {
		in.t.Fatal(err)
	}
}

// refused is a secure start that has to fail and leave every file as it was.
func (in *secureSaltInstall) refused(words ...string) {
	in.t.Helper()
	before := in.snapshot()
	secureMode = true
	_, key, err := loadConfigAndDeriveKey()
	if err == nil || key != nil {
		in.t.Fatalf("the start went on: key=%v err=%v", key != nil, err)
	}
	for _, w := range words {
		if !strings.Contains(err.Error(), w) {
			in.t.Fatalf("the error does not say %q: %v", w, err)
		}
	}
	if in.snapshot() != before {
		in.t.Fatal("the refused start changed files")
	}
}

// typed makes the password come from the keyboard: the given lines, in order.
// The count says how many were asked for.
func typed(t *testing.T, lines ...string) *int {
	t.Helper()
	t.Setenv("DATAWATCH_SECURE_PASSWORD", "")
	old := readTypedPassword
	t.Cleanup(func() { readTypedPassword = old })
	n := new(int)
	readTypedPassword = func(string) ([]byte, error) {
		if *n >= len(lines) {
			t.Fatalf("asked for password line %d, only %d typed", *n+1, len(lines))
		}
		*n++
		return []byte(lines[*n-1]), nil
	}
	return n
}

// upgraded is an install with a plain config, an enc.salt and a store sealed
// with test-password, as a settings change leaves it.
func upgraded(t *testing.T, store string) (*secureSaltInstall, []byte) {
	t.Helper()
	in := newSecureSaltInstall(t)
	in.runtimeSave(in.config())
	_, key := in.start()
	if store != "" {
		in.write(store, []byte("[]"), key)
	}
	return in, key
}

func TestWrongPasswordOverSealedStoresWritesNothing(t *testing.T) {
	for _, store := range []string{"commands.json", "skills.json", "sessions.d/p.ab12.rec", "inference/llms.json"} {
		t.Run(store, func(t *testing.T) {
			in, _ := upgraded(t, store)
			t.Setenv("DATAWATCH_SECURE_PASSWORD", "wrong-password")
			in.refused("Nothing was written")
		})
	}
}

// The sealed log and a sealed discussion line count as sealed data too.
func TestWrongPasswordOverASealedLogWritesNothing(t *testing.T) {
	in, key := upgraded(t, "")
	w, err := secfile.NewEncryptedLogWriter(filepath.Join(in.dir, "daemon-app.log"), key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("line\n")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	_, again := in.start()
	if !bytes.Equal(key, again) {
		t.Fatal("the right password got another key")
	}
	t.Setenv("DATAWATCH_SECURE_PASSWORD", "wrong-password")
	in.refused("Nothing was written")
}

// With no enc.salt, no new one is made for data that is already sealed.
func TestPlainConfigWithoutSaltOverSealedDataMakesNoSalt(t *testing.T) {
	in, _ := upgraded(t, "commands.json")
	if err := os.Remove(filepath.Join(in.dir, "enc.salt")); err != nil {
		t.Fatal(err)
	}
	in.refused("enc.salt", "Nothing was written")
}

// Only plain stores are left, and the check value of the last start says
// which password is the right one.
func TestWrongPasswordOverPlainStoresIsRefusedByTheCheckValue(t *testing.T) {
	in, key := upgraded(t, "")
	in.write("commands.json", []byte("[]"), nil)
	if err := recordDataKeyCheck(in.dir, key); err != nil {
		t.Fatal(err)
	}
	_, again := in.start()
	if !bytes.Equal(key, again) {
		t.Fatal("the right password got another key")
	}
	t.Setenv("DATAWATCH_SECURE_PASSWORD", "wrong-password")
	in.refused("enc.check", "Nothing was written")
}

// An install from before the check value has the delivery key file.
func TestWrongPasswordIsRefusedByTheDeliveryKeyFile(t *testing.T) {
	in, _ := upgraded(t, "")
	k, err := delivery.OpenStoreKey(in.dir, []byte("test-password"), delivery.KeyParams{Time: 1, MemoryKiB: 64, Threads: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := k.Commit(); err != nil {
		t.Fatal(err)
	}
	in.start()
	t.Setenv("DATAWATCH_SECURE_PASSWORD", "wrong-password")
	in.refused("Nothing was written")
}

// A damaged enc.salt is not replaced with a new one.
func TestDamagedSaltFileIsNotReplaced(t *testing.T) {
	in := newSecureSaltInstall(t)
	in.runtimeSave(in.config())
	if err := os.WriteFile(filepath.Join(in.dir, "enc.salt"), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	in.refused("enc.salt")
}

func TestFirstTypedPasswordThatDiffersWritesNothing(t *testing.T) {
	in := newSecureSaltInstall(t)
	in.runtimeSave(in.config())
	n := typed(t, "test-password", "test-passwrod")
	in.refused("do not match")
	if *n != 2 {
		t.Fatalf("asked %d times", *n)
	}
}

// The config is sealed with the entry that made the data key: nothing more is
// asked for, so a later typo cannot seal it.
func TestStartSealsTheConfigWithTheEntryThatMadeTheKey(t *testing.T) {
	for name, c := range map[string]struct {
		store string
		lines []string
		asked int
	}{
		"first ever": {"", []string{"test-password", "test-password", "typo"}, 2},
		"proven":     {"commands.json", []string{"test-password", "typo"}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			var in *secureSaltInstall
			if c.store == "" {
				in = newSecureSaltInstall(t)
				in.runtimeSave(in.config())
			} else {
				in, _ = upgraded(t, c.store)
			}
			n := typed(t, c.lines...)
			cfg, first := in.start()
			sealPlainConfigAtStart(cfg, in.path)
			if *n != c.asked {
				t.Fatalf("asked %d times, want %d", *n, c.asked)
			}
			data, err := os.ReadFile(in.path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := config.Decrypt(data, []byte("test-password")); err != nil {
				t.Fatalf("the config is not sealed with the first entry: %v", err)
			}
			t.Setenv("DATAWATCH_SECURE_PASSWORD", "test-password")
			_, key := in.start()
			if !bytes.Equal(first, key) {
				t.Fatal("the next start has another data key")
			}
		})
	}
}

// `config init` and `setup` ask for the password again when they save.
func TestSecureSaveRefusesAnotherPassword(t *testing.T) {
	for _, form := range []string{"encrypted config", "plain config"} {
		t.Run(form, func(t *testing.T) {
			var in *secureSaltInstall
			if form == "encrypted config" {
				in = newSecureSaltInstall(t)
				in.secureSave(in.config())
			} else {
				in, _ = upgraded(t, "commands.json")
			}
			secureMode = true
			typed(t, "wrong-password", "wrong-password")
			before := in.snapshot()
			if err := saveConfigSecure(in.config()); err == nil {
				t.Fatal("saved under another password")
			}
			if in.snapshot() != before {
				t.Fatal("the refused save changed files")
			}
			typed(t, "test-password", "test-password")
			if err := saveConfigSecure(in.config()); err != nil {
				t.Fatalf("the right password: %v", err)
			}
		})
	}
}

// feedStdin answers every question of a wizard with line.
func feedStdin(t *testing.T, line string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(f, []byte(strings.Repeat(line+"\n", 40)), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := os.Open(f)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; _ = r.Close() })
}

func TestSetupAfterAFailedLoadSavesNothing(t *testing.T) {
	for name, run := range map[string]func() error{
		"setup": func() error {
			cfg, err := setupLoadOrInit()
			if err != nil {
				return err
			}
			return setupSave(cfg)
		},
		"config init":  func() error { return runConfigInit(nil, nil) },
		"setup signal": func() error { return runLink(nil, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			in := newSecureSaltInstall(t)
			cfg := in.config()
			cfg.Hostname = "kept"
			in.secureSave(cfg)
			secureMode = false
			t.Setenv("PATH", t.TempDir()) // no signal-cli
			feedStdin(t, "")
			if name == "setup signal" {
				// its load never asks for the password
				feedStdin(t, "+15550000000")
			} else {
				typed(t, "wrong-password", "wrong-password", "wrong-password")
			}
			before := in.snapshot()
			if err := run(); err == nil {
				t.Error("no error")
			}
			if in.snapshot() != before {
				t.Fatal("the config was saved over")
			}
		})
	}
}

// An older enc.salt is beside the config that holds the salt of the data. A
// settings change drops the header: the salt stays on disk, and the next start
// does not seal the config under the old salt.
func TestSettingsSaveKeepsADifferingHeaderSalt(t *testing.T) {
	in := newSecureSaltInstall(t)
	in.secureSave(in.config())
	old := []byte("0123456789abcdef")
	if err := os.WriteFile(filepath.Join(in.dir, "enc.salt"), old, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, key := in.start()
	in.seal(key)
	in.write("commands.json", []byte("[]"), key)
	data, err := os.ReadFile(in.path)
	if err != nil {
		t.Fatal(err)
	}
	header, err := config.ExtractSalt(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := recordDataKeyCheck(in.dir, key); err != nil {
		t.Fatal(err)
	}
	// A file from before, still sealed under the old salt, proves nothing.
	in.write("alerts.json", []byte("[]"), config.DeriveKey([]byte("test-password"), old))

	in.runtimeSave(cfg)

	if !bytes.Equal(old, in.saltFile()) {
		t.Fatal("enc.salt was rewritten")
	}
	kept, _ := filepath.Glob(filepath.Join(in.dir, "enc.salt.config-*"))
	if len(kept) != 1 {
		t.Fatalf("the header salt was not kept: %v", kept)
	}
	if got, _ := os.ReadFile(kept[0]); !bytes.Equal(got, header) {
		t.Fatal("the kept file does not hold the header salt")
	}
	in.refused(filepath.Base(kept[0]), "Nothing was written")
}
