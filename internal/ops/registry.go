package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/dmz006/datawatch/internal/whois"
)

var (
	ErrBadDefinition    = errors.New("ops: bad definition")
	ErrUnknownOperation = errors.New("ops: unknown operation")
	ErrNoHandler        = errors.New("ops: operation has no handler")
	ErrNotWired         = errors.New("ops: gate, record writer or audit is missing")
	ErrBadInput         = errors.New("ops: bad input")
	ErrRefused          = errors.New("ops: refused")
	ErrNotRecorded      = errors.New("ops: the operation ran but was not recorded")
)

type Call struct {
	Caller whois.Caller
}

type Action struct {
	Operation string
	Record    Record
	By        whois.Attribution
	Input     any
	Output    any
}

// Handler receives the input as a value of the definition's Input type.
type Handler func(ctx context.Context, call Call, in any) (any, error)

type Gate func(ctx context.Context, call Call, def Definition) error

type Writer func(ctx context.Context, action Action) error

// Registry's zero value lists definitions; running one also needs Gate, and Record and Audit if it writes.
type Registry struct {
	Gate   Gate
	Record Writer
	Audit  Writer

	mu       sync.RWMutex
	defs     map[string]Definition
	handlers map[string]Handler
}

func (r *Registry) Register(def Definition) error {
	if err := check(def); err != nil {
		return fmt.Errorf("%w: %q: %w", ErrBadDefinition, def.ID, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, taken := r.defs[def.ID]; taken {
		return fmt.Errorf("%w: %q is registered twice", ErrBadDefinition, def.ID)
	}
	for _, other := range r.defs {
		if name := sharedName(def.Names, other.Names); name != "" {
			return fmt.Errorf("%w: %q: %s name is taken by %q", ErrBadDefinition, def.ID, name, other.ID)
		}
	}
	if r.defs == nil {
		r.defs = map[string]Definition{}
	}
	r.defs[def.ID] = def
	return nil
}

func (r *Registry) Bind(id string, handler Handler) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.defs[id]; !ok {
		return fmt.Errorf("%w: %q", ErrUnknownOperation, id)
	}
	if handler == nil || r.handlers[id] != nil {
		return fmt.Errorf("%w: %q needs exactly one handler", ErrBadDefinition, id)
	}
	if r.handlers == nil {
		r.handlers = map[string]Handler{}
	}
	r.handlers[id] = handler
	return nil
}

func (r *Registry) Get(id string) (Definition, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	def, ok := r.defs[id]
	return def, ok
}

// All is sorted by ID so that produced surfaces and reports do not change from run to run.
func (r *Registry) All() []Definition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	all := make([]Definition, 0, len(r.defs))
	for _, def := range r.defs {
		all = append(all, def)
	}
	slices.SortFunc(all, func(a, b Definition) int { return strings.Compare(a.ID, b.ID) })
	return all
}

func (r *Registry) Call(ctx context.Context, id string, call Call, input []byte) (json.RawMessage, error) {
	r.mu.RLock()
	def, known := r.defs[id]
	handler := r.handlers[id]
	r.mu.RUnlock()
	switch {
	case !known:
		return nil, fmt.Errorf("%w: %q", ErrUnknownOperation, id)
	case handler == nil:
		return nil, fmt.Errorf("%w: %q", ErrNoHandler, id)
	// Checked before the handler runs: an action must not happen if it cannot be gated and recorded.
	case r.Gate == nil || (def.Record.Kind != "" && r.Record == nil) || (def.Record.AuditAction != "" && r.Audit == nil):
		return nil, fmt.Errorf("%w: %q", ErrNotWired, id)
	}
	in, err := decode(def.Input, input)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	if err := r.Gate(ctx, call, def); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRefused, err)
	}
	out, err := handler(ctx, call, in)
	if err != nil {
		return nil, err
	}
	action := Action{Operation: id, Record: def.Record, By: call.Caller.Attribution(), Input: in, Output: out}
	var recordErr, auditErr error
	if def.Record.Kind != "" {
		recordErr = r.Record(ctx, action)
	}
	if def.Record.AuditAction != "" {
		auditErr = r.Audit(ctx, action)
	}
	if err := errors.Join(recordErr, auditErr); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotRecorded, err)
	}
	return json.Marshal(out)
}

func check(def Definition) error {
	switch {
	case def.ID == "":
		return errors.New("no id")
	case def.Input == nil || def.Input.Kind() != reflect.Struct:
		return errors.New("input is not a struct type")
	case def.Output == nil:
		return errors.New("no output type")
	case def.Permission == "":
		return errors.New("no permission")
	case def.Level == "":
		return errors.New("no level")
	case def.Mode != Immediate && def.Mode != LongRunning:
		return errors.New("no mode")
	case (def.Surfaces.WebApp.Screen == "") == (def.Surfaces.WebApp.Reason == ""):
		return errors.New("web app needs a screen or a reason for none, not both")
	}
	n, s := def.Names, def.Surfaces
	for _, c := range []struct {
		surface string
		offer   Offer
		named   bool
		given   bool
	}{
		{string(whois.SurfaceREST), s.REST, n.REST.Method != "" && n.REST.Path != "", n.REST != RESTName{}},
		{string(whois.SurfaceMCP), s.MCP, n.MCP != "", n.MCP != ""},
		{string(whois.SurfaceCLI), s.CLI, len(n.CLI.Words) > 0 && n.CLI.Reply.Form != "", len(n.CLI.Words) > 0},
		{string(whois.SurfaceChat), s.Chat, n.Chat.Verb != "" && n.Chat.Reply.Form != "", n.Chat != ChatName{}},
		{"openapi", s.OpenAPI, true, false},
	} {
		switch {
		case c.offer.Offered == (c.offer.Reason != ""):
			return fmt.Errorf("%s needs to be offered or have a reason, not both", c.surface)
		case c.offer.Offered && !c.named:
			return fmt.Errorf("%s is offered without its full name", c.surface)
		case !c.offer.Offered && c.given:
			return fmt.Errorf("%s has a name but is left out", c.surface)
		}
	}
	if rest := n.Chat.RestField; rest != "" && !slices.ContainsFunc(reflect.VisibleFields(def.Input),
		func(f reflect.StructField) bool { return FieldName(f) == rest }) {
		return fmt.Errorf("the input has no field %q", rest)
	}
	return nil
}

func sharedName(a, b Names) string {
	switch {
	case a.REST != RESTName{} && a.REST == b.REST:
		return string(whois.SurfaceREST)
	case a.MCP != "" && a.MCP == b.MCP:
		return string(whois.SurfaceMCP)
	case len(a.CLI.Words) > 0 && slices.Equal(a.CLI.Words, b.CLI.Words):
		return string(whois.SurfaceCLI)
	case a.Chat.Verb != "" && a.Chat.Verb == b.Chat.Verb:
		return string(whois.SurfaceChat)
	}
	return ""
}

func decode(t reflect.Type, body []byte) (any, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte("{}")
	}
	in := reflect.New(t)
	if err := json.Unmarshal(body, in.Interface()); err != nil {
		return nil, err
	}
	var given map[string]json.RawMessage
	if err := json.Unmarshal(body, &given); err != nil {
		return nil, err
	}
	for _, f := range reflect.VisibleFields(t) {
		if f.Tag.Get("required") != "true" {
			continue
		}
		name := FieldName(f)
		// Presence is read from the body because 0 and false are real values; empty text is not.
		present := false
		for key, value := range given {
			present = present || (strings.EqualFold(key, name) && string(value) != "null")
		}
		if !present || (f.Type.Kind() == reflect.String && in.Elem().FieldByIndex(f.Index).String() == "") {
			return nil, fmt.Errorf("%q is required", name)
		}
	}
	return in.Elem().Interface(), nil
}

// FieldName is the name a field has in the input's JSON, which the required check and the produced tools both use.
func FieldName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "" {
		return f.Name
	}
	return name
}
