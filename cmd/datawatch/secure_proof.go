// A secure start over a plain config. The config does not say whether the
// password is right, and a wrong one must not seal the config or any store: it
// would lock the right one out. So the password is proven against what is
// already on disk before anything is written.

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/secfile"
)

const (
	// dataKeyCheckFile holds dataKeyCheckText sealed with the data key of
	// the last start that opened its stores.
	dataKeyCheckFile = "enc.check"
	dataKeyCheckText = "datawatch data key check"
	// sealedLinesTried bounds the lines tried in one line-sealed file.
	sealedLinesTried = 3
)

// plainConfigEntry is the password entry that made the data key of the last
// load, held only when that load found the config plain.
var plainConfigEntry []byte

// sealPlainConfigAtStart encrypts a config that a secure start found plain,
// with the proven entry that made the data key. It asks for nothing.
func sealPlainConfigAtStart(cfg *config.Config, path string) {
	pw := plainConfigEntry
	plainConfigEntry = nil
	defer zeroBytes(pw)
	if pw == nil || isConfigEncrypted(path) {
		return
	}
	if err := config.SaveSecureKeepingSalt(cfg, path, pw); err != nil {
		fmt.Printf("[warn] could not encrypt config: %v\n", err)
		return
	}
	fmt.Println("[secure] Config file encrypted.")
}

// provePlainConfigEntry refuses a password that does not open the existing
// data. When there is nothing to prove it against, a typed one is asked for a
// second time. It writes nothing.
func provePlainConfigEntry(cfg *config.Config, pw, key []byte) error {
	proven, err := proveDataKey(cfg, pw, key)
	if err != nil || proven || os.Getenv("DATAWATCH_SECURE_PASSWORD") != "" {
		return err
	}
	if err := confirmTypedPassword(pw); err != nil {
		return fmt.Errorf("%w. Nothing was written", err)
	}
	return nil
}

// proveSaveEntry checks the password of a save of the encrypted config: it has
// to open the config that is there or, while that is plain, the data.
func proveSaveEntry(cfg *config.Config, path string, pw []byte) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read config %s: %w", path, err)
	}
	if config.IsEncrypted(data) {
		if _, err := config.Decrypt(data, pw); err != nil {
			return fmt.Errorf("this password does not open %s. Nothing was written (datawatch cannot change the password)", path)
		}
		return nil
	}
	salt, err := config.PlainDataSalt(cfg.DataDir)
	if err != nil {
		return err
	}
	key := config.DeriveKey(pw, salt)
	defer zeroBytes(key)
	_, err = proveDataKey(cfg, pw, key)
	return err
}

// proveDataKey reports whether something in the data folder shows that the
// password and the data key made from it are the right ones. An error means
// they are not. false without an error means there is nothing to tell by. The
// check value of the last start decides when it is there; without it, any
// sealed store; without those, the delivery key file, which has its own salt
// and so shows only the password.
func proveDataKey(cfg *config.Config, pw, key []byte) (bool, error) {
	dataDir := expandHome(cfg.DataDir)
	checkPath := filepath.Join(dataDir, dataKeyCheckFile)
	data, err := os.ReadFile(checkPath)
	switch {
	case err == nil && secfile.IsEncrypted(data):
		if checkOpens(data, key) {
			return true, nil
		}
		return false, refusedEntry(dataDir, checkPath+" was sealed with another data key")
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return false, refusedEntry(dataDir, fmt.Sprintf("the check value cannot be read: %v", err))
	}
	first, opened := openSealedData(dataDir, key)
	if opened {
		return true, nil
	}
	if first != "" {
		return false, refusedEntry(dataDir, "it does not open the sealed data, for example "+first)
	}
	keyFile := filepath.Join(dataDir, filepath.FromSlash(delivery.KeyFile))
	if _, err := os.Stat(keyFile); err != nil {
		return false, nil
	}
	_, err = delivery.OpenStoreKey(dataDir, pw, delivery.DefaultKeyParams)
	if errors.Is(err, delivery.ErrStorePassword) {
		return false, refusedEntry(dataDir, "it does not open "+keyFile)
	}
	// A damaged key file shows nothing; it never stops datawatch.
	return err == nil, nil
}

func refusedEntry(dataDir, why string) error {
	msg := fmt.Sprintf("password refused: %s. Either the password is wrong, or %s is not the salt your data was sealed with",
		why, filepath.Join(dataDir, "enc.salt"))
	if _, err := os.Stat(filepath.Join(dataDir, "enc.salt")); errors.Is(err, fs.ErrNotExist) {
		msg += " (that file is missing)"
	}
	if entries, err := os.ReadDir(dataDir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "enc.salt.config-") {
				msg += ". The salt of an encrypted config that differed from enc.salt is kept in " +
					filepath.Join(dataDir, e.Name()) + "; see docs/encryption.md"
			}
		}
	}
	return errors.New(msg + ". Nothing was written")
}

func checkOpens(data, key []byte) bool {
	got, err := secfile.Decrypt(data, key)
	return err == nil && string(got) == dataKeyCheckText
}

// recordDataKeyCheck keeps the check value of this start's data key. A file
// that is not a sealed check value is left as it is. One sealed with another
// key is replaced: it holds a fixed text only, and the key in hand is proven.
func recordDataKeyCheck(dataDir string, key []byte) error {
	path := filepath.Join(dataDir, dataKeyCheckFile)
	data, err := os.ReadFile(path)
	switch {
	case err == nil && !secfile.IsEncrypted(data):
		return fmt.Errorf("%s is not a check value and is left as it is", path)
	case err == nil && checkOpens(data, key):
		return nil
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return secfile.WriteFile(path, []byte(dataKeyCheckText), 0o600, key)
}

// sealedStores are the files under the data folder that are sealed with the
// data key, as fs.Glob patterns. The delivery records and the "done when"
// lists have a key of their own and are not among them.
var sealedStores = []string{
	"commands.json", "filters.json", "alerts.json", "schedule.json",
	"skills.json", "servers.json", "compute/nodes.json", "inference/llms.json",
	"channel_routing.json", "profiles/projects.json", "profiles/clusters.json",
	"lifecycle_subscriptions.json", "acme/account.json",
	"discussions/*/participants.json", "discussions/*/wal.jsonl",
	"plan-records/*/*.json",
	"sessions.d/*.rec", "sessions.json", "sessions-archive.jsonl",
	"daemon-app.log",
	"sessions/*/output.log.enc", "sessions/*/output.log", "sessions/*/fields/*.txt",
}

// openSealedData looks for sealed data under dataDir and tries key on it until
// one piece opens. first is a sealed or unreadable file that was found, "" if
// there is none.
func openSealedData(dataDir string, key []byte) (first string, opened bool) {
	for _, pattern := range sealedStores {
		names, _ := fs.Glob(os.DirFS(dataDir), pattern) // the patterns are fixed and valid
		for _, name := range names {
			path := filepath.Join(dataDir, filepath.FromSlash(name))
			sealed, ok := trySealedFile(path, key)
			if ok {
				return path, true
			}
			if sealed && first == "" {
				first = path
			}
		}
	}
	return first, false
}

// trySealedFile reports whether path holds sealed data, and whether key opens
// it. A file that cannot be read counts as sealed: it may be.
func trySealedFile(path string, key []byte) (sealed, opened bool) {
	f, err := os.Open(path)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist), false
	}
	defer f.Close() //nolint:errcheck
	r := bufio.NewReader(f)
	head, _ := r.Peek(len("DWDAT2\n"))
	switch {
	case secfile.IsEncryptedLog(head):
		return trySealedLog(path, key)
	case secfile.IsEncrypted(head):
		data, err := io.ReadAll(r)
		if err != nil {
			return true, false
		}
		_, err = secfile.Decrypt(data, key)
		return true, err == nil
	case strings.HasPrefix(string(head), "ENC:"), strings.HasSuffix(path, ".jsonl"):
		return trySealedLines(r, key)
	case strings.Contains(filepath.ToSlash(path), "/plan-records/"):
		var env struct {
			Sealed string `json:"sealed"`
		}
		if json.NewDecoder(r).Decode(&env) != nil || env.Sealed == "" {
			return false, false
		}
		_, err := secfile.Decrypt([]byte(env.Sealed), key)
		return true, err == nil
	}
	return false, false
}

func trySealedLog(path string, key []byte) (sealed, opened bool) {
	r, err := secfile.NewEncryptedLogReader(path, key)
	if err != nil {
		return true, false
	}
	defer r.Close() //nolint:errcheck
	_, err = r.ReadBlock()
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return false, false // no whole block yet
	}
	return true, err == nil
}

// trySealedLines tries the first sealed lines of a discussion log ("ENC:") or
// of the session archive (a sealed string inside a JSON line).
func trySealedLines(r *bufio.Reader, key []byte) (sealed, opened bool) {
	tried := 0
	for tried < sealedLinesTried {
		line, err := r.ReadString('\n')
		var found []string
		if b64, ok := strings.CutPrefix(strings.TrimSpace(line), "ENC:"); ok {
			found = []string{"DWDAT2\n" + b64}
		} else {
			var fields map[string]any
			if json.Unmarshal([]byte(line), &fields) == nil {
				for _, v := range fields {
					if s, ok := v.(string); ok && secfile.IsEncrypted([]byte(s)) {
						found = append(found, s)
					}
				}
			}
		}
		for _, s := range found {
			sealed = true
			tried++
			if _, derr := secfile.Decrypt([]byte(s+"\n"), key); derr == nil {
				return true, true
			}
		}
		if err != nil {
			break
		}
	}
	return sealed, false
}
