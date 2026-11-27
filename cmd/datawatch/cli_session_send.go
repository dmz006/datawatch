// What `datawatch session send` asks of the daemon and tells the sender.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
)

// cliSendSource is "cli" for a person. Run inside a datawatch session it is
// one session sending to another, which is not typed over unsent text.
func cliSendSource() string {
	if os.Getenv("DATAWATCH_SESSION_ID") != "" {
		return session.SessionCLIInputSource
	}
	return "cli"
}

// sendReply is the answer of POST /api/sessions/send.
type sendReply struct {
	OK    bool   `json:"ok"`
	Held  bool   `json:"held"`
	Error string `json:"error"`
}

// trySessionSend posts to the send endpoint. reached is false when no daemon
// answered. A daemon that did not type the text is an error, except a held
// message, which is reported in held.
func trySessionSend(cfg *config.Config, url string, body []byte) (reached bool, held string, err error) {
	client, token := daemonHTTPClient(cfg)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return false, "", nil
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, "", nil
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var r sendReply
	if json.Unmarshal(raw, &r) != nil {
		// Not this endpoint's answer: left as before.
		return true, "", nil
	}
	switch {
	case r.Held:
		return true, r.Error, nil
	case !r.OK && r.Error != "":
		return true, "", fmt.Errorf("%s", r.Error)
	}
	return true, "", nil
}
