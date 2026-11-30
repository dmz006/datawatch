package config

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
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

// PlainDataSalt returns the salt of the data key while the config is plain:
// the one in dataDir/enc.salt, or a new one when there is no such file. It
// writes nothing. A file that cannot be used is an error: it is never replaced.
func PlainDataSalt(dataDir string) ([]byte, error) {
	saltPath := filepath.Join(expandHome(dataDir), dataSaltFile)
	salt, err := os.ReadFile(saltPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		salt = make([]byte, saltLen)
		if _, err := rand.Read(salt); err != nil {
			return nil, fmt.Errorf("generate salt: %w", err)
		}
		return salt, nil
	case err != nil:
		return nil, fmt.Errorf("read salt %s: %w", saltPath, err)
	case len(salt) != saltLen:
		return nil, fmt.Errorf("%s holds %d bytes, not a %d-byte salt. It is never replaced: restore it. Nothing was written", saltPath, len(salt), saltLen)
	}
	return salt, nil
}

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
	return PlainDataSalt(dataDir)
}

// KeepDataSalt records the salt of the data key in dataDir/enc.salt when that
// file does not exist. A setting saved by the running daemon rewrites the
// config without its header, and the next secure start then needs this file.
// A file that is already there is left as it is, whatever it holds.
func KeepDataSalt(dataDir string, salt []byte) error {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	return createSaltFile(filepath.Join(dataDir, dataSaltFile), salt)
}

// KeepHeaderSalt makes sure the salt in an encrypted config's header is also
// on disk outside the config. It goes in enc.salt when there is none. When
// enc.salt holds something else it is left alone, and the header salt goes in a
// second file named after it, whose path is returned. No file is replaced.
func KeepHeaderSalt(dataDir string, salt []byte) (string, error) {
	dataDir = expandHome(dataDir)
	if err := KeepDataSalt(dataDir, salt); err != nil {
		return "", err
	}
	if have, err := os.ReadFile(filepath.Join(dataDir, dataSaltFile)); err == nil && bytes.Equal(have, salt) {
		return "", nil
	}
	sum := sha256.Sum256(salt)
	kept := filepath.Join(dataDir, fmt.Sprintf("%s.config-%x", dataSaltFile, sum[:4]))
	if err := createSaltFile(kept, salt); err != nil {
		return "", err
	}
	have, err := os.ReadFile(kept)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(have, salt) {
		return "", fmt.Errorf("%s does not hold the salt of the config and is not replaced", kept)
	}
	return kept, nil
}

// SaltConflictWarning tells the operator that enc.salt and the salt of the
// encrypted config differ.
func SaltConflictWarning(dataDir, kept string) string {
	return fmt.Sprintf("[warn] encryption: %s is not the salt in the encrypted config. The config's salt is kept in %s. "+
		"After a settings change config.yaml is plain and datawatch uses enc.salt, which may not open your data. "+
		"Do not delete either file; see docs/encryption.md.", filepath.Join(expandHome(dataDir), dataSaltFile), kept)
}

// keepSaltOfSealedConfig keeps the header salt of the config at path, if that
// file is encrypted.
func keepSaltOfSealedConfig(dataDir, path string) error {
	data, err := os.ReadFile(path)
	if err != nil || !IsEncrypted(data) {
		return nil
	}
	salt, err := ExtractSalt(data)
	if err != nil {
		return err
	}
	kept, err := KeepHeaderSalt(dataDir, salt)
	if err == nil && kept != "" {
		fmt.Fprintln(os.Stderr, SaltConflictWarning(dataDir, kept))
	}
	return err
}

// createSaltFile writes salt to a file that does not exist yet. An existing
// file is left as it is.
func createSaltFile(saltPath string, salt []byte) error {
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
