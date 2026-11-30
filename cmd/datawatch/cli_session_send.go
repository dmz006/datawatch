// What `datawatch session send` asks of the daemon and tells the sender.

package main

import (
	"encoding/json"
	"errors"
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

// sendAnswer is the answer of POST /api/sessions/send.
type sendAnswer struct {
	OK    bool   `json:"ok"`
	Held  bool   `json:"held"`
	Error string `json:"error"`
}

// noSendEndpoint is a refusal that says the daemon has no send endpoint.
type noSendEndpoint struct{ refusal error }

func (e *noSendEndpoint) Error() string { return e.refusal.Error() }

// trySessionSend posts to the send endpoint. reached is false when no daemon
// answered. A daemon that did not type the text is an error, except a held
// message, which is reported in held.
func trySessionSend(cfg *config.Config, url string, body []byte) (reached bool, held string, err error) {
	reply, reached := postSend(cfg, url, body)
	if !reached {
		return false, "", nil
	}
	var a sendAnswer
	parsed := json.Unmarshal(reply.body, &a) == nil
	if parsed && a.Held {
		return true, a.Error, nil
	}
	if err := reply.refusal(); err != nil {
		if reply.status == http.StatusNotFound {
			err = &noSendEndpoint{err}
		}
		return true, "", err
	}
	if parsed && !a.OK && a.Error != "" {
		return true, "", errors.New(a.Error)
	}
	return true, "", nil
}
