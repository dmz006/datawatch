package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/dmz006/datawatch/internal/ops"
)

// opsRoute serves one path: a method with a definition runs through the registry, any other goes to old.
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
		out, err := reg.Call(r.Context(), id, ops.Call{Caller: s.requestCaller(r)}, body)
		if err != nil {
			opsWriteErr(w, err)
			return
		}
		writeJSONOK(w, out)
	}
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
		refusal := &capRefusal{header: http.Header{}}
		if s.fedCap(refusal, (&http.Request{}).WithContext(ctx), def.Permission) {
			return nil
		}
		return errors.New(strings.TrimSpace(refusal.String()))
	}
}

// capRefusal keeps the text fedCap would send, so that a moved route refuses in the same words.
type capRefusal struct {
	strings.Builder
	header http.Header
}

func (c *capRefusal) Header() http.Header { return c.header }

func (c *capRefusal) WriteHeader(int) {}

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
