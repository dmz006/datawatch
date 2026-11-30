package config

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// On a secure install every data store is sealed with a key derived from the
// password and one salt: the salt in the encrypted config's header or, while
// the config file is plain, the one in dataDir/enc.salt. A different salt is a
// different key, and the stores can then no longer be read.

const dataSaltFile = "enc.salt"

// dataSaltInUse returns the salt a secure write of the config at path has to
// keep. A new salt is made only when there is none yet.
func dataSaltInUse(path, dataDir string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	if IsEncrypted(data) {
		return ExtractSalt(data)
	}
	saltPath := filepath.Join(expandHome(dataDir), dataSaltFile)
	salt, err := os.ReadFile(saltPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read salt %s: %w", saltPath, err)
	}
	if len(salt) == saltLen {
		return salt, nil
	}
	salt = make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}
	return salt, nil
}

// KeepDataSalt records the salt of the data key in dataDir/enc.salt when that
// file does not exist. A setting saved by the running daemon rewrites the
// config without its header, and the next secure start then needs this file.
// A file that is already there is left as it is, whatever it holds.
func KeepDataSalt(dataDir string, salt []byte) error {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	saltPath := filepath.Join(dataDir, dataSaltFile)
	f, err := os.OpenFile(saltPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, werr := f.Write(salt)
	if serr := f.Sync(); werr == nil {
		werr = serr
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		// A half-written file made here would be taken for the salt.
		_ = os.Remove(saltPath)
	}
	return werr
}
