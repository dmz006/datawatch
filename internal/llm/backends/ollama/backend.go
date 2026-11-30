// Package ollama implements the LLM backend for Ollama local models.
// Sessions are chat only: they talk to the Ollama chat API (/api/chat)
// on the configured host, optionally a remote server via host.
package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/llm"
)

// Backend runs an Ollama model through the chat API.
type Backend struct {
	model  string
	binary string
	host   string // OLLAMA_HOST base URL, e.g. "http://localhost:11434"
}

// modelResolver applies a compute node's model pin to a model about to run on
// host. The daemon registers it with SetModelResolver. Nil passes the model
// through unchanged.
var modelResolver func(host, model string) (string, error)

// SetModelResolver registers the callback that applies compute-node model pins
// to every model this backend runs.
func SetModelResolver(fn func(host, model string) (string, error)) {
	modelResolver = fn
}

// runModel returns the model this backend should run. A pinned node substitutes
// its pinned model, and an error means the call would evict that model.
func (b *Backend) runModel() (string, error) {
	if modelResolver == nil {
		return b.model, nil
	}
	return modelResolver(b.host, b.model)
}

// New creates a new Ollama backend. binary defaults to "ollama", model defaults to "llama3".
func New(model, binary string) llm.Backend {
	return NewWithHost(model, binary, "")
}

// NewWithHost creates an Ollama backend with an explicit host URL.
func NewWithHost(model, binary, host string) llm.Backend {
	if binary == "" {
		binary = "ollama"
	}
	if model == "" {
		model = "llama3"
	}
	return &Backend{model: model, binary: binary, host: host}
}

func (b *Backend) Name() string                   { return "ollama" }
func (b *Backend) SupportsInteractiveInput() bool { return false }

func (b *Backend) Version() string {
	// When a remote host is configured, probe the HTTP API instead of the local binary —
	// the binary may not be installed on this machine.
	if b.host != "" {
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get(b.host + "/api/tags")
		if err != nil || resp.StatusCode != http.StatusOK {
			return ""
		}
		_ = resp.Body.Close()
		return "remote:" + b.host
	}
	out, err := exec.Command(b.binary, "--version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Launch starts an Ollama chat session. It routes to LaunchChat(), which uses
// the /api/chat HTTP endpoint for structured chat_message events.
func (b *Backend) Launch(ctx context.Context, task, tmuxSession, projectDir, logFile string) error {
	if _, err := b.runModel(); err != nil {
		return err
	}
	// Register for the conversation manager; SendInput routes Ollama input here.
	registerBackend(tmuxSession, b)
	conversations.Store(tmuxSession, &conversationState{})

	// Ollama sessions are chat only: the API-based conversation manager
	// carries the session. There is no `ollama run` in the pane.
	return b.LaunchChat(ctx, task, tmuxSession, projectDir)
}

// ListModels queries the Ollama HTTP API for available models.
// host defaults to http://localhost:11434 if empty.
func ListModels(host string) ([]string, error) {
	if host == "" {
		host = "http://localhost:11434"
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(host + "/api/tags")
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", host, err)
	}
	defer resp.Body.Close() //nolint:errcheck
	var result struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	names := make([]string, 0, len(result.Models))
	for _, m := range result.Models {
		names = append(names, m.Name)
	}
	return names, nil
}
