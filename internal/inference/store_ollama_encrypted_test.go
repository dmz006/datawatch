package inference

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/secfile"
)

// An encrypted llms.json written by an older release can hold an ollama
// entry with output_mode "terminal". The registry must serve it as chat,
// and updating that entry (as disabling it does) must succeed.
func TestEncryptedStoreOllamaStoredTerminalServedAsChat(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	path := filepath.Join(t.TempDir(), "llms.json")
	raw, err := json.Marshal([]LLM{{Name: "ollama", Kind: KindOllama, OutputMode: "terminal", InputMode: "tmux"}})
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	if err := secfile.WriteFile(path, raw, 0o600, key); err != nil {
		t.Fatalf("write encrypted fixture: %v", err)
	}
	r, err := NewRegistryFromFileEncrypted(path, key)
	if err != nil {
		t.Fatalf("NewRegistryFromFileEncrypted: %v", err)
	}
	got, err := r.Get("ollama")
	if err != nil {
		t.Fatalf("Get ollama: %v", err)
	}
	if got.OutputMode != "chat" {
		t.Errorf("served output_mode = %q, want chat", got.OutputMode)
	}
	disabled := *got
	disabled.Disabled = true
	if err := r.Update(&disabled); err != nil {
		t.Errorf("disabling the stored ollama entry: Update refused: %v", err)
	}
}
