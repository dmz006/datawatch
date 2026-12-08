package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/dmz006/datawatch/internal/ops"
)

func (s *Server) addOpsTools(mcpSrv *server.MCPServer, tracked func(func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error)) func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error), defs ...ops.Definition) {
	for _, def := range defs {
		if def.Surfaces.MCP.Offered {
			mcpSrv.AddTool(opsTool(def), tracked(s.opsHandler(def)))
		}
	}
}

func opsTool(def ops.Definition) mcpsdk.Tool {
	text := def.Description
	for _, e := range def.Examples {
		text += fmt.Sprintf("\nExample, %s: %s", e.Name, e.Input)
	}
	options := []mcpsdk.ToolOption{mcpsdk.WithDescription(text)}
	for _, f := range opsFields(def.Input) {
		var props []mcpsdk.PropertyOption
		if desc := f.tag.Get("desc"); desc != "" {
			props = append(props, mcpsdk.Description(desc))
		}
		if f.tag.Get("required") == "true" {
			props = append(props, mcpsdk.Required())
		}
		add := mcpsdk.WithObject
		switch f.typ.Kind() {
		case reflect.String:
			add = mcpsdk.WithString
		case reflect.Bool:
			add = mcpsdk.WithBoolean
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			add = mcpsdk.WithInteger
		case reflect.Float32, reflect.Float64:
			add = mcpsdk.WithNumber
		case reflect.Slice, reflect.Array:
			add = mcpsdk.WithArray
			if f.typ.Elem().Kind() == reflect.String {
				props = append(props, mcpsdk.WithStringItems())
			}
		}
		options = append(options, add(f.name, props...))
	}
	return mcpsdk.NewTool(def.Names.MCP, options...)
}

type opsField struct {
	name string
	typ  reflect.Type
	tag  reflect.StructTag
}

func opsFields(input reflect.Type) []opsField {
	var out []opsField
	for _, f := range reflect.VisibleFields(input) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || f.Anonymous || name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		typ := f.Type
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		out = append(out, opsField{name, typ, f.Tag})
	}
	return out
}

func (s *Server) opsHandler(def ops.Definition) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		// Checked here: the loopback call carries this server's own credential, so the route cannot see the peer.
		if deny := mcpFedCap(ctx, def.Permission); deny != nil {
			return deny, nil
		}
		if def.Names.REST.Path == "" {
			return toolErrorf(def.Names.MCP, "the operation has no web API route"), nil
		}
		args := map[string]any{}
		for _, f := range opsFields(def.Input) {
			if v := req.GetArguments()[f.name]; v != nil {
				args[f.name] = v
			}
		}
		var out []byte
		var err error
		if def.Names.REST.Method == http.MethodGet {
			out, err = s.proxyGet(def.Names.REST.Path, opsQuery(args))
		} else {
			out, err = s.proxyJSON(def.Names.REST.Method, def.Names.REST.Path, args)
		}
		if err != nil {
			return toolError(def.Names.MCP, err), nil
		}
		return textOK(string(out)), nil
	}
}

func opsQuery(args map[string]any) url.Values {
	q := url.Values{}
	for name, value := range args {
		values, many := value.([]any)
		if !many {
			values = []any{value}
		}
		for _, v := range values {
			text, ok := v.(string)
			if !ok {
				// JSON text, so that a large number is not written with an exponent.
				b, _ := json.Marshal(v)
				text = string(b)
			}
			q.Add(name, text)
		}
	}
	return q
}
