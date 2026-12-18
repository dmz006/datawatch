package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/server"
	"github.com/dmz006/datawatch/internal/session"
)

// maxSendReply bounds how much of the daemon's answer to a send is read.
const maxSendReply = 64 << 10

// sendThroughDaemon gives a session's input to the daemon. answered is false
// only when no daemon answered, which alone lets the caller type into the
// terminal itself. Once a daemon has answered, anything but an accepted or held
// send is an error; held says that the daemon keeps the message and why. Only
// the send endpoint looks at the input box, so a send from inside a session
// uses no other route.
func sendThroughDaemon(cfg *config.Config, id, text, source string) (answered bool, held string, err error) {
	commandURL := daemonAPIURL(cfg)
	command, _ := json.Marshal(map[string]string{"text": fmt.Sprintf("send %s: %s", id, text)})
	uncheckedAllowed := source != session.SessionCLIInputSource

	// The dedicated send endpoint (v8.12.9+) bypasses text command parsing,
	// uses scheduleSettleMs settle time and returns a structured JSON error.
	body, _ := json.Marshal(map[string]string{"session_id": id, "text": text, "source": source})
	reached, held, sendErr := trySessionSend(cfg, strings.TrimSuffix(commandURL, "/api/command")+"/api/sessions/send", body)
	var reply sendReply
	var noEndpoint *noSendEndpoint
	switch {
	case !reached:
		if !uncheckedAllowed {
			return false, "", nil
		}
		if reply, reached = postSend(cfg, commandURL, command); !reached {
			return false, "", nil
		}
	case uncheckedAllowed && errors.As(sendErr, &noEndpoint):
		// Daemons before v8.12.9 have only the text command endpoint.
		if reply, reached = postSend(cfg, commandURL, command); !reached {
			return true, "", sendErr
		}
	default:
		return true, held, sendErr
	}

	if err := reply.refusal(); err != nil {
		return true, "", err
	}
	// The command endpoint reports a refused send in a successful response.
	var out struct {
		Code   string   `json:"code"`
		Args   []string `json:"args"`
		Failed bool     `json:"failed"`
	}
	if json.Unmarshal(reply.body, &out) != nil || out.Code == "" {
		return true, "", errors.New("the daemon's answer could not be read, so the input may not have been sent")
	}
	if !out.Failed {
		return true, "", nil
	}
	text, textErr := server.ReplyFailureText(out.Code, out.Args)
	if textErr != nil {
		return true, "", textErr
	}
	return true, "", errors.New(text)
}

type sendReply struct {
	status int
	body   []byte
}

// refusal is the daemon's own error for an answer outside 2xx, else nil.
func (r sendReply) refusal() error {
	if r.status >= 200 && r.status < 300 {
		return nil
	}
	var out struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(r.body, &out) == nil && out.Error != "" {
		return errors.New(out.Error)
	}
	msg := strings.TrimSpace(string(r.body))
	if msg == "" {
		msg = http.StatusText(r.status)
	}
	return fmt.Errorf("the daemon refused the input (HTTP %d): %s", r.status, msg)
}

// postSend posts one send request. reached is false when no answer came back.
func postSend(cfg *config.Config, url string, body []byte) (reply sendReply, reached bool) {
	client, token := daemonHTTPClient(cfg)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return sendReply{}, false
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return sendReply{}, false
	}
	defer func() { _ = resp.Body.Close() }()
	// A cut-off body leaves the status, and an unreadable result is reported.
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxSendReply))
	return sendReply{status: resp.StatusCode, body: raw}, true
}
