package main

import (
	"bufio"
	"encoding/json"
	"io"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"
)

// legacyHandshakeOnly makes the bridge answer server/discover with
// method-not-found, so the client goes on to the initialize handshake.
//
// A client that gets a discover result speaks protocol 2026-07-28 and sends no
// initialize. The bridge then never marks the client ready, and every channel
// notification stays in its buffer. mcp-go has no server option to turn
// discover off, but it refuses a discover request that carries no protocol
// metadata, so the params are removed before it reads the line.
func legacyHandshakeOnly(in io.Reader) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		br := bufio.NewReader(in)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				if _, werr := pw.Write(stripDiscoverParams(line)); werr != nil {
					return
				}
			}
			if err != nil {
				_ = pw.CloseWithError(err) // io.EOF reads as a plain EOF
				return
			}
		}
	}()
	return pr
}

// stripDiscoverParams returns line unchanged unless it is a server/discover
// request.
func stripDiscoverParams(line []byte) []byte {
	var msg map[string]json.RawMessage
	if json.Unmarshal(line, &msg) != nil {
		return line
	}
	var method string
	if json.Unmarshal(msg["method"], &method) != nil || method != string(mcpsdk.MethodServerDiscover) {
		return line
	}
	delete(msg, "params")
	out, err := json.Marshal(msg)
	if err != nil {
		return line
	}
	return append(out, '\n')
}
