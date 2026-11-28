package openwebui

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

// sendOne runs one chat turn against a stand-in API and returns the typed lines
// and the last message text the API received.
func sendOne(t *testing.T, model, text string, status int, body string) (lines []string, received string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		received = req.Messages[len(req.Messages)-1].Content
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = fmt.Fprint(w, body)
			return
		}
		c, _ := json.Marshal(body)
		_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\ndata: [DONE]\n", c)
	}))
	defer srv.Close()
	typed := typedtest.Capture(t)
	b := NewInteractive(srv.URL, "", model).(*InteractiveBackend)
	_ = b.sendAndStream(context.Background(), "cs-typed", text, false)
	return typed(), received
}

func TestTypedChatMessageStaysText(t *testing.T) {
	for name, text := range typedtest.SampleTexts {
		t.Run(name, func(t *testing.T) {
			lines, received := sendOne(t, "m", text, http.StatusOK, "ok")
			if received != text {
				t.Errorf("API received %q, want %q", received, text)
			}
			dir := t.TempDir()
			if got, want := typedtest.Run(t, dir, lines[0]), "\n> "+text+"\n"; got != want {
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
	lines, received := sendOne(t, "m", text, http.StatusOK, "ok")
	if received != text {
		t.Error("API did not receive the long message whole")
	}
	got := typedtest.Run(t, t.TempDir(), lines[0])
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "...\n") || !strings.HasPrefix(text, strings.TrimSuffix(strings.TrimPrefix(got, "\n> "), "...\n")) {
		t.Errorf("shortened display is wrong: %q", got)
	}
}

func TestTypedChatControlKeysAreNotTyped(t *testing.T) {
	text := "a\x03b\x15c\x7fd\te\x1b[Af"
	lines, received := sendOne(t, "m\x03", text, http.StatusOK, "line\x03one\n\tindented\x15\n")
	if received != text {
		t.Errorf("API received %q, want %q", received, text)
	}
	for _, line := range lines {
		typedtest.NoControlKeys(t, line)
	}
}

func TestTypedServerErrorStaysText(t *testing.T) {
	body := "can't find $(touch " + typedtest.ProbeFile + "), isn't\x03 there"
	lines, _ := sendOne(t, "m", "hi", http.StatusInternalServerError, body)
	last := lines[len(lines)-1]
	typedtest.NoControlKeys(t, last)
	dir := t.TempDir()
	if got, want := typedtest.Run(t, dir, last), "[openwebui] API error 500: "+strings.ReplaceAll(body, "\x03", " ")+"\n"; got != want {
		t.Errorf("pane shows %q, want %q", got, want)
	}
	if typedtest.Probed(dir) {
		t.Error("part of the server error was run by the shell")
	}
}

func TestTypedModelNameStaysText(t *testing.T) {
	model := "bob's $(touch " + typedtest.ProbeFile + ") model"
	typed := typedtest.Capture(t)
	dir := t.TempDir()
	if err := NewInteractive("http://127.0.0.1:1", "", model).Launch(context.Background(), "", "cs-typed", dir, ""); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if got, want := typedtest.Run(t, dir, typed()[0]), "[openwebui] interactive mode — model: "+model+"\n"; got != want {
		t.Errorf("pane shows %q, want %q", got, want)
	}
	if typedtest.Probed(dir) {
		t.Error("part of the model name was run by the shell")
	}
}

// A terminal drops what passes its line limit (4095 bytes) while the shell is
// busy, which would cut a quoted line open. No typed line may reach it, and the
// whole reply must still be shown.
func TestTypedLongReplyStaysUnderTheLineLimit(t *testing.T) {
	reply := strings.Repeat("it's a very long reply é ", 600)
	lines, _ := sendOne(t, "m", "hi", http.StatusOK, reply)
	dir, shown := t.TempDir(), ""
	for _, line := range lines {
		for _, physical := range strings.Split(line, "\n") {
			if len(physical) >= 4095 {
				t.Errorf("typed line of %d bytes reaches the terminal line limit", len(physical))
			}
		}
		shown += typedtest.Run(t, dir, line)
	}
	if !utf8.ValidString(shown) || !strings.Contains(strings.ReplaceAll(shown, "\n", ""), reply) {
		t.Error("the whole reply was not shown")
	}
}
