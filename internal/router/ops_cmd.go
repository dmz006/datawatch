package router

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/dmz006/datawatch/internal/ops"
)

// opsRegistry panics on a bad definition: that is a mistake in the source, and every start would hit it.
func opsRegistry(defs ...ops.Definition) *ops.Registry {
	r := &ops.Registry{}
	for _, def := range defs {
		if err := r.Register(def); err != nil {
			panic(err)
		}
	}
	return r
}

func parseOperation(text string) (Command, bool) {
	words := strings.Fields(text)
	defs := chatOps.All()
	// The longest verb is tried first, so that "pause status" is not read as "pause" with a reason.
	slices.SortStableFunc(defs, func(a, b ops.Definition) int {
		return cmp.Compare(len(strings.Fields(b.Names.Chat.Verb)), len(strings.Fields(a.Names.Chat.Verb)))
	})
	for _, def := range defs {
		verb := strings.Fields(def.Names.Chat.Verb)
		if !def.Surfaces.Chat.Offered || len(words) < len(verb) || !slices.EqualFunc(words[:len(verb)], verb, strings.EqualFold) {
			continue
		}
		args, ok := operationArgs(def, words[len(verb):])
		if !ok {
			continue
		}
		cmd := Command{
			Type:       CmdOperation,
			Text:       cmp.Or(def.Names.Chat.Reply.Title, def.Names.Chat.Verb),
			RestMethod: def.Names.REST.Method,
			RestPath:   def.Names.REST.Path,
		}
		if cmd.RestMethod != http.MethodGet {
			body, _ := json.Marshal(args)
			cmd.RestBody = string(body)
		} else if q := operationQuery(args); len(q) > 0 {
			cmd.RestPath += "?" + q.Encode()
		}
		return cmd, true
	}
	return Command{}, false
}

// operationArgs is false when words are left over and the definition has no field to take them.
func operationArgs(def ops.Definition, words []string) (map[string]any, bool) {
	fields := map[string]reflect.Type{}
	for _, f := range reflect.VisibleFields(def.Input) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || f.Anonymous || name == "-" {
			continue
		}
		typ := f.Type
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		fields[cmp.Or(name, f.Name)] = typ
	}
	args := map[string]any{}
	var rest []string
	for _, word := range words {
		key, value, pair := strings.Cut(word, "=")
		name := ""
		for field := range fields {
			if pair && field != def.Names.Chat.RestField && strings.EqualFold(field, key) {
				name = field
			}
		}
		if name == "" {
			rest = append(rest, word)
			continue
		}
		switch kind := fields[name].Kind(); {
		case kind == reflect.Slice:
			list, _ := args[name].([]string)
			for _, item := range strings.Split(value, ",") {
				if item = strings.TrimSpace(item); item != "" {
					list = append(list, item)
				}
			}
			args[name] = list
		default:
			args[name] = operationValue(kind, value)
		}
	}
	if len(rest) > 0 {
		if def.Names.Chat.RestField == "" {
			return nil, false
		}
		args[def.Names.Chat.RestField] = strings.Join(rest, " ")
	}
	return args, true
}

// operationValue leaves a value that does not fit its field as text, so that the route refuses it by name.
func operationValue(kind reflect.Kind, value string) any {
	switch {
	case kind == reflect.Bool:
		if b, err := strconv.ParseBool(value); err == nil {
			return b
		}
	case kind >= reflect.Int && kind <= reflect.Float64:
		var n float64
		if json.Unmarshal([]byte(value), &n) == nil && value != "null" {
			return json.RawMessage(value)
		}
	}
	return value
}

func operationQuery(args map[string]any) url.Values {
	q := url.Values{}
	for name, value := range args {
		switch v := value.(type) {
		case []string:
			q[name] = v
		case string:
			q.Set(name, v)
		default:
			b, _ := json.Marshal(v)
			q.Set(name, string(b))
		}
	}
	return q
}

func (r *Router) handleOperation(cmd Command) {
	if cmd.RestPath == "" {
		r.reply(cmd.Text+" failed", "the operation has no web API route")
		return
	}
	out, err := r.commJSON(cmd.RestMethod, cmd.RestPath, cmd.RestBody)
	if err != nil {
		r.reply(cmd.Text+" failed", err.Error())
		return
	}
	r.reply(cmd.Text, out)
}
