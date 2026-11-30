package main

import (
	"testing"

	"github.com/dmz006/datawatch/internal/llm/backends/ollama"
	"github.com/dmz006/datawatch/internal/llm/backends/openwebui"
	"github.com/dmz006/datawatch/internal/session"
)

// An empty ollama.host or openwebui.url means the default address when a
// session starts, so it must not leave a restarted session without its
// conversation.
func TestRestoreChatConversationWithDefaultAddress(t *testing.T) {
	openwebui.SetActiveBackend(openwebui.NewInteractive("", "", ""))
	history := []session.ChatMessage{{Role: "user", Content: "hello"}}

	restoreChatConversation(&session.Session{FullID: "box-r1", TmuxSession: "cs-box-r1"},
		&session.BackendState{Backend: "ollama", ConversationHistory: history})
	if got := ollama.GetConversationHistory("cs-box-r1"); len(got) != 1 || got[0].Content != "hello" {
		t.Errorf("ollama conversation not restored: %v", got)
	}

	restoreChatConversation(&session.Session{FullID: "box-r2", TmuxSession: "cs-box-r2"},
		&session.BackendState{Backend: "openwebui", ConversationHistory: history})
	if got := openwebui.GetConversationHistory("cs-box-r2"); len(got) != 1 || got[0].Content != "hello" {
		t.Errorf("openwebui conversation not restored: %v", got)
	}
}
