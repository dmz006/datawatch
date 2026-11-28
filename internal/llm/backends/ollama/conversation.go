package ollama

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/dmz006/datawatch/internal/llm"
)

// ChatMessage is an OpenAI-compatible message (exported for persistence).
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// conversationState holds per-session history.
type conversationState struct {
	messages []ChatMessage
	mu       sync.Mutex
}

// conversations stores per-session state.
var conversations sync.Map

// chatEmitter broadcasts structured chat messages.
var chatEmitter func(string, string, string, bool)

// SaveConversationFn persists conversation history for daemon restart reconnect.
// Signature: func(tmuxSession string, messages []ChatMessage)
var SaveConversationFn func(string, []ChatMessage)

// SetSaveConversationFn registers the conversation persistence callback.
func SetSaveConversationFn(fn func(string, []ChatMessage)) {
	SaveConversationFn = fn
}

// GetConversationHistory returns the current conversation for a session (for persistence).
func GetConversationHistory(tmuxSession string) []ChatMessage {
	val, ok := conversations.Load(tmuxSession)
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

// RestoreConversation loads conversation history into a session (for reconnect).
func RestoreConversation(tmuxSession string, messages []ChatMessage, b *Backend) {
	conv := &conversationState{messages: messages}
	conversations.Store(tmuxSession, conv)
	registerBackend(tmuxSession, b)
}

// SetChatEmitter registers the callback for Ollama chat messages.
func SetChatEmitter(fn func(sessionID, role, content string, streaming bool)) {
	chatEmitter = fn
}

// B98 — usageFn reports real per-turn token usage so the session's
// running TokensIn/TokensOut/EstCostUSD counters (internal/session/
// cost.go) actually populate for ollama-backed sessions, instead of
// staying at zero forever (AddUsage was previously only ever called
// from the manual POST /api/cost/usage endpoint). Ollama's /api/chat
// streaming response puts prompt_eval_count/eval_count only on the
// final ("done":true) chunk — this package already decodes that chunk
// to detect completion, so wiring it just means not discarding those
// two fields.
var usageFn func(tmuxSession string, tokensIn, tokensOut int)

// SetUsageFn registers the callback for per-turn token usage.
func SetUsageFn(fn func(tmuxSession string, tokensIn, tokensOut int)) {
	usageFn = fn
}

func emitChat(tmuxSession, role, content string, streaming bool) {
	if chatEmitter != nil {
		sessionID := strings.TrimPrefix(tmuxSession, "cs-")
		chatEmitter(sessionID, role, content, streaming)
	}
}

// LaunchChat starts an Ollama conversation using the API instead of `ollama run`.
// This enables structured chat_message events for the rich chat UI.
func (b *Backend) LaunchChat(ctx context.Context, task, tmuxSession, projectDir string) error {
	model, err := b.runModel()
	if err != nil {
		return err
	}
	conv := &conversationState{}
	conversations.Store(tmuxSession, conv)

	// Show init in tmux (for fallback/logging)
	exec.CommandContext(ctx, "tmux", "send-keys", "-t", tmuxSession,
		fmt.Sprintf("printf '[ollama] chat mode — model: %%s\\n' %s", paneWord(model)), "Enter").Run() //nolint:errcheck

	emitChat(tmuxSession, "system", fmt.Sprintf("Chat mode — model: %s", model), false)

	if task != "" {
		go func() { _ = b.sendAndStream(ctx, tmuxSession, task, true) }()
	} else {
		emitChat(tmuxSession, "system", "Ready — send a message to begin", false)
		exec.CommandContext(ctx, "tmux", "send-keys", "-t", tmuxSession,
			"echo '[ollama] ready — send a message'", "Enter").Run() //nolint:errcheck
	}
	return nil
}

// SendMessageOllama sends a follow-up message via the API.
func SendMessageOllama(tmuxSession, text string) bool {
	val, ok := conversations.Load(tmuxSession)
	if !ok {
		return false
	}
	_ = val
	// Find the backend instance — use the stored host/model
	go func() {
		b := findBackend(tmuxSession)
		if b == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		b.sendAndStream(ctx, tmuxSession, text, false) //nolint:errcheck
	}()
	return true
}

// paneWord is s as one quoted word of a line typed into the pane to show it.
func paneWord(s string) string { return llm.ShellQuote(llm.PrintableText(s)) }

var backendRegistry sync.Map

func registerBackend(tmuxSession string, b *Backend) {
	backendRegistry.Store(tmuxSession, b)
}

func findBackend(tmuxSession string) *Backend {
	val, ok := backendRegistry.Load(tmuxSession)
	if !ok {
		return nil
	}
	return val.(*Backend)
}

func (b *Backend) sendAndStream(ctx context.Context, tmuxSession, userMsg string, emitUser bool) error {
	val, _ := conversations.LoadOrStore(tmuxSession, &conversationState{})
	conv := val.(*conversationState)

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

	// Show user message in tmux (fallback)
	displayMsg := userMsg
	if len(displayMsg) > 200 {
		displayMsg = strings.ToValidUTF8(displayMsg[:197], "") + "..."
	}
	exec.Command("tmux", "send-keys", "-t", tmuxSession,
		fmt.Sprintf("printf '> %%s\\n' %s", paneWord(displayMsg)), "Enter").Run() //nolint:errcheck

	// Emit processing indicator so the user knows the prompt is being handled
	emitChat(tmuxSession, "system", "Processing...", false)

	// Build request — Ollama uses /api/chat
	host := b.host
	if host == "" {
		host = "http://localhost:11434"
	}

	// Resolved per turn: a refused swap must not reach the node.
	model, err := b.runModel()
	if err != nil {
		emitChat(tmuxSession, "system", fmt.Sprintf("Error: %v", err), false)
		return err
	}

	rec := RequestRecord{Session: tmuxSession, Model: model, Start: recordNow()}
	defer func() { emitRecord(rec, recordNow()) }()

	reqBody := map[string]interface{}{
		"model":    model,
		"messages": messages,
		"stream":   true,
	}
	bodyBytes, _ := json.Marshal(reqBody)

	req, err := http.NewRequestWithContext(ctx, "POST", host+"/api/chat",
		strings.NewReader(string(bodyBytes)))
	if err != nil {
		emitChat(tmuxSession, "system", fmt.Sprintf("Error: %v", err), false)
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		rec.Err = err
		emitChat(tmuxSession, "system", fmt.Sprintf("Error: %v", err), false)
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	rec.StatusCode = resp.StatusCode

	if resp.StatusCode != 200 {
		rec.Err = fmt.Errorf("ollama HTTP %d", resp.StatusCode)
		emitChat(tmuxSession, "system", fmt.Sprintf("Ollama error: HTTP %d", resp.StatusCode), false)
		return fmt.Errorf("ollama HTTP %d", resp.StatusCode)
	}

	// Stream response
	var fullResponse strings.Builder
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		var chunk struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Done            bool `json:"done"`
			PromptEvalCount int  `json:"prompt_eval_count"`
			EvalCount       int  `json:"eval_count"`
		}
		if json.Unmarshal([]byte(line), &chunk) != nil {
			continue
		}
		if chunk.Message.Content != "" {
			fullResponse.WriteString(chunk.Message.Content)
			emitChat(tmuxSession, "assistant", chunk.Message.Content, true)
		}
		if chunk.Done {
			rec.TokensIn, rec.TokensOut = chunk.PromptEvalCount, chunk.EvalCount
			if usageFn != nil && (chunk.PromptEvalCount > 0 || chunk.EvalCount > 0) {
				usageFn(tmuxSession, chunk.PromptEvalCount, chunk.EvalCount)
			}
			break
		}
	}

	// Finalize
	if fullResponse.Len() > 0 {
		conv.mu.Lock()
		conv.messages = append(conv.messages, ChatMessage{Role: "assistant", Content: fullResponse.String()})
		// Persist conversation for reconnect
		if SaveConversationFn != nil {
			msgs := make([]ChatMessage, len(conv.messages))
			copy(msgs, conv.messages)
			go SaveConversationFn(tmuxSession, msgs)
		}
		conv.mu.Unlock()
		emitChat(tmuxSession, "assistant", "", false) // signal streaming complete
	}

	// Show in tmux (fallback)
	exec.Command("tmux", "send-keys", "-t", tmuxSession,
		"echo '[ollama] ready for next message'", "Enter").Run() //nolint:errcheck

	return nil
}
