package ollama

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dmz006/datawatch/internal/llm/typedtest"
)

func sendOne(t *testing.T, text string) (lines []string, received string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []ChatMessage `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if r.URL.Path == "/api/chat" && len(req.Messages) > 0 {
			received = req.Messages[len(req.Messages)-1].Content
		}
		_, _ = fmt.Fprintln(w, `{"message":{"content":"ok"},"done":true}`)
	}))
	defer srv.Close()
	typed := typedtest.Capture(t)
	b := NewWithHost("m", "ollama", srv.URL).(*Backend)
	session := "cs-typed-" + t.Name()
	defer conversations.Delete(session)
	if err := b.sendAndStream(context.Background(), session, text, false); err != nil {
		t.Fatalf("send: %v", err)
	}
	return typed(), received
}

func TestTypedChatMessageStaysText(t *testing.T) {
	for name, text := range typedtest.SampleTexts {
		t.Run(name, func(t *testing.T) {
			lines, received := sendOne(t, text)
			if received != text {
				t.Errorf("API received %q, want %q", received, text)
			}
			dir := t.TempDir()
			if got, want := typedtest.Run(t, dir, lines[0]), "> "+text+"\n"; got != want {
				t.Errorf("pane shows %q, want %q", got, want)
			}
			if typedtest.Probed(dir) {
				t.Error("part of the message was run by the shell")
			}
		})
	}
}

func TestTypedChatLongMessage(t *testing.T) {
	text := "a" + strings.Repeat("é'", 4000)
	lines, received := sendOne(t, text)
	if received != text {
		t.Error("API did not receive the long message whole")
	}
	got := typedtest.Run(t, t.TempDir(), lines[0])
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "...\n") || !strings.HasPrefix(text, strings.TrimSuffix(strings.TrimPrefix(got, "> "), "...\n")) {
		t.Errorf("shortened display is wrong: %q", got)
	}
}

func TestTypedChatControlKeysAreNotTyped(t *testing.T) {
	text := "a\x03b\x15c\x7fd\te\x1b[Af"
	lines, received := sendOne(t, text)
	if received != text {
		t.Errorf("API received %q, want %q", received, text)
	}
	for _, line := range lines {
		typedtest.NoControlKeys(t, line)
	}
}
