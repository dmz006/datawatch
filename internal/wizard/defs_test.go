package wizard

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

// A config that cannot be loaded, such as an encrypted one, is not replaced
// with defaults.
func TestLoadAndSaveAfterAFailedLoadSavesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := config.DefaultConfig()
	cfg.DataDir = t.TempDir()
	if err := config.SaveSecureKeepingSalt(cfg, path, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := loadAndSave(path, func(c *config.Config) { c.Hostname = "changed" }); err == nil {
		t.Error("no error")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("the config was saved over")
	}
}
