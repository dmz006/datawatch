package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	"github.com/dmz006/datawatch/internal/ops"
)

// Chosen by method, not by path: /api/pause serves GET and POST and they move one at a time.
func (s *Server) opsRoute(reg *ops.Registry, path string, old http.HandlerFunc) http.HandlerFunc {
	// Installed here so that no registry can be mounted without the capability check.
	reg.Gate = s.opsGate()
	return func(w http.ResponseWriter, r *http.Request) {
		id := opsRouteID(reg, ops.RESTName{Method: r.Method, Path: path})
		if id == "" {
			old(w, r)
			return
		}
		// Bounded because the registry reads the input before it asks the gate.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, requestMaxBody))
		if err != nil {
			http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodGet && len(body) == 0 {
			def, _ := reg.Get(id)
			body = opsQueryBody(def.Input, r.URL.Query())
		}
		ctx := context.WithValue(r.Context(), opsRequestKey{}, r)
		out, err := reg.Call(ctx, id, ops.Call{Caller: s.requestCaller(r)}, body)
		if err != nil {
			opsWriteErr(w, err)
			return
		}
		writeJSONOK(w, out)
	}
}

// opsRequestKey carries the web request to a handler whose action is alerted on by the caller's address and client.
type opsRequestKey struct{}

// opsRequest is the web request behind a call, or nil when the call did not come in on a route.
func opsRequest(ctx context.Context) *http.Request {
	r, _ := ctx.Value(opsRequestKey{}).(*http.Request)
	return r
}

// opsQueryBody reads a GET's query into the operation's input, since a GET carries no body.
func opsQueryBody(input reflect.Type, query url.Values) []byte {
	given := map[string]any{}
	for _, f := range reflect.VisibleFields(input) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		values, present := query[name]
		if !f.IsExported() || name == "" || name == "-" || !present {
			continue
		}
		switch f.Type.Kind() {
		case reflect.Bool:
			given[name] = values[0] == "1" || values[0] == "true"
		case reflect.Slice:
			given[name] = values
		default:
			given[name] = values[0]
		}
	}
	body, _ := json.Marshal(given)
	return body
}

func opsRouteID(reg *ops.Registry, name ops.RESTName) string {
	for _, def := range reg.All() {
		if def.Names.REST == name {
			return def.ID
		}
	}
	return ""
}

func (s *Server) opsGate() ops.Gate {
	return func(ctx context.Context, _ ops.Call, def ops.Definition) error {
		refusal := &bufferedReply{header: http.Header{}}
		if s.fedCap(refusal, (&http.Request{}).WithContext(ctx), def.Permission) {
			return nil
		}
		return errors.New(strings.TrimSpace(refusal.body.String()))
	}
}

func opsWriteErr(w http.ResponseWriter, err error) {
	status, text := http.StatusInternalServerError, err.Error()
	var own interface{ HTTPStatus() int }
	switch {
	case errors.Is(err, ops.ErrBadInput):
		status, text = http.StatusBadRequest, "bad request: "+strings.TrimPrefix(text, ops.ErrBadInput.Error()+": ")
	case errors.Is(err, ops.ErrRefused):
		status, text = http.StatusForbidden, strings.TrimPrefix(text, ops.ErrRefused.Error()+": ")
	case errors.As(err, &own):
		status = own.HTTPStatus()
	}
	http.Error(w, text, status)
}
