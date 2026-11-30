package config

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/chacha20poly1305"
)

// Writes that keep the salt still differ in nonce and ciphertext.
func TestSaveSecureKeepingSaltUsesANewNonce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg := DefaultConfig()
	cfg.DataDir = dir
	var salts, nonces [][]byte
	for i := 0; i < 2; i++ {
		if err := SaveSecureKeepingSalt(cfg, path, []byte("pw")); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		salt, err := ExtractSalt(data)
		if err != nil {
			t.Fatal(err)
		}
		salts = append(salts, salt)
		nonces = append(nonces, envelopeNonce(t, data))
		if _, err := Decrypt(data, []byte("pw")); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(salts[0], salts[1]) {
		t.Fatal("the salt changed")
	}
	if bytes.Equal(nonces[0], nonces[1]) {
		t.Fatal("the nonce was used again")
	}
}

// An encrypted config whose salt cannot be read is not written over.
func TestSaveSecureKeepingSaltLeavesADamagedConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	damaged := []byte(magicV3 + "!!!\n")
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.DataDir = dir
	if err := SaveSecureKeepingSalt(cfg, path, []byte("pw")); err == nil {
		t.Fatal("no error")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, damaged) {
		t.Fatal("the damaged config was rewritten")
	}
}

func TestKeepDataSaltNeverReplacesTheFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	path := filepath.Join(dir, dataSaltFile)
	first := []byte("0123456789abcdef")
	if err := KeepDataSalt(dir, first); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("stat: %v %v", st, err)
	}
	for _, have := range [][]byte{first, []byte("short")} {
		if err := os.WriteFile(path, have, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := KeepDataSalt(dir, []byte("fedcba9876543210")); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); !bytes.Equal(got, have) {
			t.Fatal("enc.salt was replaced")
		}
	}
}

func envelopeNonce(t *testing.T, data []byte) []byte {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(string(data), magicV3)))
	if err != nil || len(raw) < saltLen+chacha20poly1305.NonceSizeX {
		t.Fatalf("envelope: %v", err)
	}
	return raw[saltLen : saltLen+chacha20poly1305.NonceSizeX]
}

// A plain save over an encrypted config drops its header. The salt in it stays
// on disk: in enc.salt, or beside an enc.salt that holds another one.
func TestPlainSaveKeepsTheHeaderSalt(t *testing.T) {
	for name, old := range map[string][]byte{"no enc.salt": nil, "another salt": []byte("0123456789abcdef"), "damaged": []byte("short")} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")
			cfg := DefaultConfig()
			cfg.DataDir = dir
			if err := SaveSecure(cfg, path, []byte("pw")); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			header, err := ExtractSalt(data)
			if err != nil {
				t.Fatal(err)
			}
			saltPath := filepath.Join(dir, dataSaltFile)
			if old != nil {
				if err := os.WriteFile(saltPath, old, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := Save(cfg, path); err != nil {
				t.Fatal(err)
			}
			want := saltPath
			if old != nil {
				if got, _ := os.ReadFile(saltPath); !bytes.Equal(got, old) {
					t.Fatal("enc.salt was rewritten")
				}
				kept, _ := filepath.Glob(saltPath + ".config-*")
				if len(kept) != 1 {
					t.Fatalf("not kept: %v", kept)
				}
				want = kept[0]
			}
			if got, _ := os.ReadFile(want); !bytes.Equal(got, header) {
				t.Fatalf("%s does not hold the header salt", want)
			}
		})
	}
}

// If the salt cannot be kept, the encrypted config stays as it is.
func TestPlainSaveThatCannotKeepTheSaltWritesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	notAFolder := filepath.Join(dir, "file")
	if err := os.WriteFile(notAFolder, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.DataDir = notAFolder
	if err := SaveSecure(cfg, path, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	if err := Save(cfg, path); err == nil {
		t.Fatal("no error")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("the encrypted config was written over")
	}
}
