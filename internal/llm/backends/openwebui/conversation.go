// Package openwebui implements the LLM backend for OpenWebUI (OpenAI-compatible API).
// conversation.go provides a Go-native conversation manager that maintains message
// history and streams responses, replacing the curl/python3 single-shot approach.
package openwebui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/llm"
)

// ChatMessage represents a single message in the OpenAI chat format (exported for persistence).
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatRequest is the OpenAI-compatible chat completion request body.
type chatRequest struct {
	Model    string        `json:"model"`
	Messages []ChatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
}

// conversationState holds per-session conversation history.
type conversationState struct {
	messages []ChatMessage
	mu       sync.Mutex
}

// InteractiveBackend uses Go HTTP to talk to OpenWebUI's OpenAI-compatible API.
// It maintains conversation history for multi-turn interactions.
type InteractiveBackend struct {
	baseURL string
	apiKey  string
	model   string

	// conversations stores per-tmux-session conversation state
	conversations sync.Map // key: tmuxSession, value: *conversationState
}

// NewInteractive creates an interactive OpenWebUI backend.
func NewInteractive(baseURL, apiKey, model string) llm.Backend {
	if baseURL == "" {
		baseURL = "http://localhost:3000"
	}
	if model == "" {
		model = "llama3"
	}
	return &InteractiveBackend{baseURL: baseURL, apiKey: apiKey, model: model}
}

func (b *InteractiveBackend) Name() string                   { return "openwebui" }
func (b *InteractiveBackend) SupportsInteractiveInput() bool { return true }

func (b *InteractiveBackend) Version() string {
	if b.baseURL == "" || b.apiKey == "" {
		return ""
	}
	req, _ := http.NewRequest("GET", b.baseURL+"/api/v1/models", nil)
	if b.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+b.apiKey)
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil || resp.StatusCode != 200 {
		return ""
	}
	_ = resp.Body.Close()
	return b.baseURL
}

// Launch starts a conversation with the initial task. It sends the first message
// to the API, streams the response into the tmux session, then waits for follow-up
// input via SendMessage.
func (b *InteractiveBackend) Launch(ctx context.Context, task, tmuxSession, projectDir, logFile string) error {
	// Initialize conversation state
	conv := &conversationState{}
	b.conversations.Store(tmuxSession, conv)

	// Build the shell command that runs the Go conversation loop.
	// We use a simple approach: send the first message via the API from Go,
	// pipe the streamed response to tmux, then show a prompt for follow-ups.
	// The follow-up loop is handled by datawatch's input system (send_input).

	projEscaped := strings.ReplaceAll(projectDir, "'", `'\''`)

	// Start with a prompt indicator, then stream the first response
	initCmd := fmt.Sprintf("cd '%s' && printf '[openwebui] interactive mode — model: %%s\\n' %s",
		projEscaped, paneWord(b.model))
	if err := exec.CommandContext(ctx, "tmux", "send-keys", "-t", tmuxSession, initCmd, "Enter").Run(); err != nil {
		return fmt.Errorf("init openwebui session: %w", err)
	}
	emitChat(tmuxSession, "system", fmt.Sprintf("Interactive mode — model: %s", b.model), false)

	// Send the initial task if provided
	if task != "" {
		go func() { _ = b.sendAndStream(ctx, tmuxSession, task, true) }()
	} else {
		// No task — show prompt and wait
		exec.CommandContext(ctx, "tmux", "send-keys", "-t", tmuxSession,
			"echo '[openwebui] ready — send a message to begin'", "Enter").Run() //nolint:errcheck
	}

	return nil
}

// chatMemoryHandler is set from main.go to handle memory commands in chat.
// Returns (response, handled). If handled=true, the message was a memory command.
var chatMemoryHandler func(tmuxSession, text string) (string, bool)

// SetChatMemoryHandler registers a handler for memory commands in chat sessions.
func SetChatMemoryHandler(fn func(tmuxSession, text string) (string, bool)) {
	chatMemoryHandler = fn
}

// SendMessage sends a follow-up message to an active conversation and streams the response.
// Called by the session manager when input is sent to an openwebui session.
func (b *InteractiveBackend) SendMessage(tmuxSession, text string) error {
	// Check if this is a memory command (remember:, recall:, memories, forget, kg, etc.)
	if chatMemoryHandler != nil {
		if response, handled := chatMemoryHandler(tmuxSession, text); handled {
			// User message already emitted by session manager (SendInput).
			emitChat(tmuxSession, "system", response, false)
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	return b.sendAndStream(ctx, tmuxSession, text, false)
}

// sendAndStream sends a message to the API, streams the SSE response, and writes
// each content chunk to the tmux session.
// emitUser controls whether to emit the user chat message (true for initial Launch,
// false for follow-ups routed through SendInput where the manager already emits).
func (b *InteractiveBackend) sendAndStream(ctx context.Context, tmuxSession, userMsg string, emitUser bool) error {
	// Get or create conversation state
	val, _ := b.conversations.LoadOrStore(tmuxSession, &conversationState{})
	conv := val.(*conversationState)

	// Add user message to history
	conv.mu.Lock()
	conv.messages = append(conv.messages, ChatMessage{Role: "user", Content: userMsg})
	messages := make([]ChatMessage, len(conv.messages))
	copy(messages, conv.messages)
	conv.mu.Unlock()

	// emitUser=true for initial launch task (bypasses SendInput).
	// emitUser=false for follow-ups routed through SendInput (manager already emits).
	if emitUser {
		emitChat(tmuxSession, "user", userMsg, false)
	}

	// Show the user message in tmux (kept for completion detection / fallback)
	displayMsg := userMsg
	if len(displayMsg) > 200 {
		displayMsg = strings.ToValidUTF8(displayMsg[:197], "") + "..."
	}
	exec.Command("tmux", "send-keys", "-t", tmuxSession,
		fmt.Sprintf("printf '\\n> %%s\\n' %s", paneWord(displayMsg)), "Enter").Run() //nolint:errcheck

	// Emit processing indicator so the user knows the prompt is being handled
	emitChat(tmuxSession, "system", "Processing...", false)

	// Build request
	reqBody := chatRequest{
		Model:    b.model,
		Messages: messages,
		Stream:   true,
	}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", b.baseURL+"/api/chat/completions",
		strings.NewReader(string(bodyBytes)))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if b.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+b.apiKey)
	}

	rec := RequestRecord{Session: tmuxSession, Model: b.model, Start: recordNow()}
	defer func() { emitRecord(rec, recordNow()) }()

	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		rec.Err = err
		errMsg := fmt.Sprintf("printf '[openwebui] error: %%s\\n' %s", paneWord(err.Error()))
		exec.Command("tmux", "send-keys", "-t", tmuxSession, errMsg, "Enter").Run() //nolint:errcheck
		return fmt.Errorf("API request: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck
	rec.StatusCode = resp.StatusCode

	if resp.StatusCode != 200 {
		rec.Err = fmt.Errorf("API returned %d", resp.StatusCode)
		body, _ := io.ReadAll(resp.Body)
		errMsg := fmt.Sprintf("printf '[openwebui] API error %d: %%s\\n' %s", resp.StatusCode,
			paneWord(strings.ToValidUTF8(string(body[:min(len(body), 200)]), "")))
		exec.Command("tmux", "send-keys", "-t", tmuxSession, errMsg, "Enter").Run() //nolint:errcheck
		return fmt.Errorf("API returned %d", resp.StatusCode)
	}

	// Stream SSE response, collecting chunks and writing to tmux via echo
	var fullResponse strings.Builder
	var lineBuffer strings.Builder
	var usageIn, usageOut int
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Usage.InputTokens > 0 || chunk.Usage.OutputTokens > 0 {
			usageIn, usageOut = chunk.Usage.InputTokens, chunk.Usage.OutputTokens
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
			content := chunk.Choices[0].Delta.Content
			fullResponse.WriteString(content)
			lineBuffer.WriteString(content)
			// Emit streaming chunk via chat
			emitChat(tmuxSession, "assistant", content, true)
			// Flush each line to tmux via printf (not send-keys, which executes as shell)
			if strings.Contains(content, "\n") {
				parts := strings.Split(lineBuffer.String(), "\n")
				for i, p := range parts {
					if i < len(parts)-1 {
						// Complete line — echo it
						exec.Command("tmux", "send-keys", "-t", tmuxSession,
							fmt.Sprintf("printf '%%s\\n' %s", paneWord(p)), "Enter").Run() //nolint:errcheck
					}
				}
				lineBuffer.Reset()
				// Keep the incomplete tail
				lineBuffer.WriteString(parts[len(parts)-1])
			}
		}
	}

	// Flush any remaining content in the line buffer
	if lineBuffer.Len() > 0 {
		exec.Command("tmux", "send-keys", "-t", tmuxSession,
			fmt.Sprintf("printf '%%s\\n' %s", paneWord(lineBuffer.String())), "Enter").Run() //nolint:errcheck
	}

	rec.TokensIn, rec.TokensOut = usageIn, usageOut
	if usageFn != nil && (usageIn > 0 || usageOut > 0) {
		usageFn(tmuxSession, usageIn, usageOut)
	}

	// Add assistant response to history and emit final chat message
	if fullResponse.Len() > 0 {
		conv.mu.Lock()
		conv.messages = append(conv.messages, ChatMessage{
			Role:    "assistant",
			Content: fullResponse.String(),
		})
		// Persist conversation for reconnect
		if SaveConversationFn != nil {
			msgs := make([]ChatMessage, len(conv.messages))
			copy(msgs, conv.messages)
			go SaveConversationFn(tmuxSession, msgs)
		}
		conv.mu.Unlock()
		// Signal streaming complete (content empty, streaming=false)
		emitChat(tmuxSession, "assistant", "", false)
	}

	// Show ready prompt
	exec.Command("tmux", "send-keys", "-t", tmuxSession,
		"echo '[openwebui] ready for next message'", "Enter").Run() //nolint:errcheck

	return nil
}

// paneWord is s as one quoted word of a line typed into the pane to show it.
func paneWord(s string) string { return llm.ShellQuote(llm.PrintableText(s)) }

// Cleanup removes conversation state for a tmux session.
func (b *InteractiveBackend) Cleanup(tmuxSession string) {
	b.conversations.Delete(tmuxSession)
}

// chatEmitter is set from main.go to broadcast structured chat messages via WS.
// Signature: func(sessionID, role, content string, streaming bool)
var chatEmitter func(string, string, string, bool)

// SaveConversationFn persists conversation history for daemon restart reconnect.
var SaveConversationFn func(string, []ChatMessage)

// SetSaveConversationFn registers the conversation persistence callback.
func SetSaveConversationFn(fn func(string, []ChatMessage)) {
	SaveConversationFn = fn
}

// GetConversationHistory returns current conversation for a session (for persistence).
func GetConversationHistory(tmuxSession string) []ChatMessage {
	if activeBackend == nil {
		return nil
	}
	val, ok := activeBackend.conversations.Load(tmuxSession)
	if !ok {
		return nil
	}
	conv := val.(*conversationState)
	conv.mu.Lock()
	defer conv.mu.Unlock()
	msgs := make([]ChatMessage, len(conv.messages))
	copy(msgs, conv.messages)
	return msgs
}

// RestoreConversation loads conversation history into the active backend.
func RestoreConversation(tmuxSession string, messages []ChatMessage) {
	if activeBackend == nil {
		return
	}
	conv := &conversationState{messages: messages}
	activeBackend.conversations.Store(tmuxSession, conv)
}

// SetChatEmitter registers the callback for broadcasting chat messages.
func SetChatEmitter(fn func(sessionID, role, content string, streaming bool)) {
	chatEmitter = fn
}

// B98 — usageFn reports real per-turn token usage so the session's
// running TokensIn/TokensOut/EstCostUSD counters (internal/session/
// cost.go) actually populate for openwebui-backed sessions, instead of
// staying at zero forever. Live-verified (real OpenWebUI 0.11.4 instance
// routed to a local Ollama model) that /api/chat/completions' final SSE
// chunk -- the one carrying finish_reason -- includes a top-level
// "usage" object with input_tokens/output_tokens; sendAndStream already
// scans every chunk looking for choices[].delta.content, so this just
// means not discarding that field when present.
var usageFn func(tmuxSession string, tokensIn, tokensOut int)

// SetUsageFn registers the callback for per-turn token usage.
func SetUsageFn(fn func(tmuxSession string, tokensIn, tokensOut int)) {
	usageFn = fn
}

// emitChat sends a structured chat message if the emitter is registered.
func emitChat(tmuxSession, role, content string, streaming bool) {
	if chatEmitter != nil {
		// tmuxSession is like "cs-XXXX", strip "cs-" to get the full session ID
		sessionID := strings.TrimPrefix(tmuxSession, "cs-")
		chatEmitter(sessionID, role, content, streaming)
	}
}

// activeBackend holds a reference to the registered interactive backend
// so SendMessageOWUI can find it from the session manager.
var activeBackend *InteractiveBackend

// SetActiveBackend stores the backend reference for SendMessageOWUI routing.
func SetActiveBackend(b llm.Backend) {
	if ib, ok := b.(*InteractiveBackend); ok {
		activeBackend = ib
	}
}

// SetAPIKey updates the active backend's API key in place. NewInteractive
// is called during early backend registration (cmd/datawatch/main.go),
// well before the secrets store exists and secrets.ResolveConfig runs --
// a config value of "${secret:name}" would otherwise be baked into the
// backend's apiKey field verbatim and sent as a literal, invalid bearer
// token forever (live-verified: produced a real 401 from a real OpenWebUI
// instance before this setter existed). The caller re-applies the
// now-resolved cfg.OpenWebUI.APIKey after ResolveConfig succeeds.
func SetAPIKey(key string) {
	if activeBackend != nil {
		activeBackend.apiKey = key
	}
}

// SendMessageOWUI routes input through the Go HTTP conversation manager
// instead of tmux send-keys. Returns true if handled, false to fall back to tmux.
func SendMessageOWUI(tmuxSession, text string) bool {
	if activeBackend == nil {
		return false
	}
	// Check if this tmux session has an active conversation
	if _, ok := activeBackend.conversations.Load(tmuxSession); !ok {
		return false
	}
	go func() {
		if err := activeBackend.SendMessage(tmuxSession, text); err != nil {
			fmt.Printf("[openwebui] SendMessage error: %v\n", err)
		}
	}()
	return true
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
