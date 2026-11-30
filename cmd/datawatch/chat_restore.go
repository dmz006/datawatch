package main

import (
	"fmt"

	"github.com/dmz006/datawatch/internal/llm"
	"github.com/dmz006/datawatch/internal/llm/backends/ollama"
	"github.com/dmz006/datawatch/internal/llm/backends/openwebui"
	"github.com/dmz006/datawatch/internal/session"
)

// restoreChatConversation reloads an Ollama or OpenWebUI session's
// conversation after a daemon restart. A saved empty host or address means the
// backend's default, as it did when the session started.
func restoreChatConversation(sess *session.Session, bs *session.BackendState) {
	switch bs.Backend {
	case "ollama":
		// Restore conversation history and re-register backend
		b, _ := llm.Get("ollama")
		ob, _ := b.(*ollama.Backend)
		if ob == nil {
			// Create a fresh backend if registry doesn't have one
			ob = ollama.NewWithHost(bs.OllamaModel, "ollama", bs.OllamaHost).(*ollama.Backend)
		}
		var msgs []ollama.ChatMessage
		for _, cm := range bs.ConversationHistory {
			msgs = append(msgs, ollama.ChatMessage{Role: cm.Role, Content: cm.Content})
		}
		ollama.RestoreConversation(sess.TmuxSession, msgs, ob)
		fmt.Printf("[reconnect] Ollama session %s restored (%d messages)\n", sess.FullID, len(msgs))
	case "openwebui":
		// Restore conversation history
		var msgs []openwebui.ChatMessage
		for _, cm := range bs.ConversationHistory {
			msgs = append(msgs, openwebui.ChatMessage{Role: cm.Role, Content: cm.Content})
		}
		openwebui.RestoreConversation(sess.TmuxSession, msgs)
		fmt.Printf("[reconnect] OpenWebUI session %s restored (%d messages)\n", sess.FullID, len(msgs))
	}
}
