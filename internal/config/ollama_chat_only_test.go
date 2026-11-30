package config

import (
	"testing"

	"gopkg.in/yaml.v3"
)

// Ollama sessions are chat only. A stored ollama.output_mode from an older
// release, of any value, is ignored and the view is chat.
func TestOllamaOutputModeIsChatWhateverTheConfigSays(t *testing.T) {
	for _, mode := range []string{"terminal", "log", "chat", ""} {
		cfg := &Config{}
		doc := "ollama:\n  enabled: true\n  output_mode: " + mode + "\n"
		if mode == "" {
			doc = "ollama:\n  enabled: true\n"
		}
		if err := yaml.Unmarshal([]byte(doc), cfg); err != nil {
			t.Fatalf("unmarshal %q: %v", mode, err)
		}
		if got := cfg.GetOutputMode("ollama"); got != "chat" {
			t.Errorf("stored output_mode %q: GetOutputMode(ollama) = %q, want chat", mode, got)
		}
	}
}

// Other backends keep their view choices exactly as before.
func TestOtherBackendsKeepTheirOutputMode(t *testing.T) {
	cfg := &Config{}
	doc := "opencode:\n  output_mode: log\naider:\n  output_mode: terminal\n"
	if err := yaml.Unmarshal([]byte(doc), cfg); err != nil {
		t.Fatal(err)
	}
	if got := cfg.GetOutputMode("opencode"); got != "log" {
		t.Errorf("opencode = %q, want log", got)
	}
	if got := cfg.GetOutputMode("aider"); got != "terminal" {
		t.Errorf("aider = %q, want terminal", got)
	}
	if got := cfg.GetOutputMode("openwebui"); got != "chat" {
		t.Errorf("openwebui default = %q, want chat", got)
	}
}
