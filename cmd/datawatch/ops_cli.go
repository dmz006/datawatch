package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dmz006/datawatch/internal/ops"
)

type opsFlag struct {
	name  string
	key   string
	value func() any
}

func addOpsCommands(root *cobra.Command, reg *ops.Registry) error {
	for _, def := range reg.All() {
		if !def.Surfaces.CLI.Offered {
			continue
		}
		cmd := root
		for _, word := range def.Names.CLI.Words {
			cmd = opsChild(cmd, word)
		}
		// A hand-written command that only groups others takes the definition; one that runs is never replaced.
		if cmd.Runnable() {
			return fmt.Errorf("%s: the command %q already exists", def.ID, cmd.CommandPath())
		}
		if err := opsFill(cmd, def); err != nil {
			return fmt.Errorf("%s: %w", def.ID, err)
		}
	}
	return nil
}

func opsChild(parent *cobra.Command, word string) *cobra.Command {
	for _, c := range parent.Commands() {
		if c.Name() == word {
			return c
		}
	}
	c := &cobra.Command{Use: word}
	parent.AddCommand(c)
	return c
}

func opsFill(cmd *cobra.Command, def ops.Definition) error {
	flags, err := opsFlags(cmd, def.Input)
	if err != nil {
		return err
	}
	examples, err := opsExamples(def.Names.CLI.Words, flags, def.Examples)
	if err != nil {
		return err
	}
	method, path, reply := def.Names.REST.Method, def.Names.REST.Path, def.Names.CLI.Reply
	if method == "" || (reply.Form != ops.ReplyJSON && reply.Form != ops.ReplyTitleBody) {
		return errors.New("a command needs a REST name and a known reply form")
	}
	cmd.Short, cmd.Long, cmd.Example = def.Summary, def.Description, examples
	cmd.Args = cobra.NoArgs
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		given := map[string]any{}
		for _, f := range flags {
			// An absent field and an empty one differ to the daemon, so only given flags are sent.
			if cmd.Flags().Changed(f.name) {
				given[f.key] = f.value()
			}
		}
		var body any = given
		callPath := path
		if method == http.MethodGet {
			body = nil
			if query := opsQuery(given); query != "" {
				callPath += "?" + query
			}
		}
		if reply.Form == ops.ReplyJSON {
			return daemonJSON(method, callPath, body)
		}
		resp, err := daemonJSONBody(method, callPath, body)
		if err != nil {
			return err
		}
		fmt.Println(reply.Title)
		if len(resp) == 0 {
			fmt.Println("ok")
			return nil
		}
		prettyPrint(resp)
		return nil
	}
	return nil
}

func opsQuery(given map[string]any) string {
	values := url.Values{}
	for key, v := range given {
		switch v := v.(type) {
		case string:
			values.Add(key, v)
		case []string:
			for _, item := range v {
				values.Add(key, item)
			}
		default:
			text, _ := json.Marshal(v)
			values.Add(key, string(text))
		}
	}
	return values.Encode()
}

func opsFlags(cmd *cobra.Command, input reflect.Type) ([]opsFlag, error) {
	var flags []opsFlag
	for _, field := range reflect.VisibleFields(input) {
		key, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		name := field.Tag.Get("cli")
		if field.Anonymous || !field.IsExported() || key == "-" || name == "-" {
			continue
		}
		if key == "" {
			key = field.Name
		}
		if name == "" {
			name = strings.ReplaceAll(strings.ToLower(key), "_", "-")
		}
		if cmd.Flags().Lookup(name) != nil || cmd.InheritedFlags().Lookup(name) != nil {
			return nil, fmt.Errorf("two inputs use the flag --%s", name)
		}
		set, usage := cmd.Flags(), field.Tag.Get("desc")
		var value func() any
		switch kind := field.Type.Kind(); {
		case kind == reflect.String:
			p := set.String(name, "", usage)
			value = func() any { return *p }
		case kind == reflect.Bool:
			p := set.Bool(name, false, usage)
			value = func() any { return *p }
		case kind == reflect.Int || kind == reflect.Int64:
			p := set.Int64(name, 0, usage)
			value = func() any { return *p }
		case kind == reflect.Float64:
			p := set.Float64(name, 0, usage)
			value = func() any { return *p }
		case kind == reflect.Slice && field.Type.Elem().Kind() == reflect.String:
			p := set.StringSlice(name, nil, usage)
			value = func() any { return *p }
		default:
			return nil, fmt.Errorf("input %q has a type no flag can carry: %s", key, field.Type)
		}
		if field.Tag.Get("required") == "true" {
			if err := cmd.MarkFlagRequired(name); err != nil {
				return nil, err
			}
		}
		flags = append(flags, opsFlag{name: name, key: key, value: value})
	}
	return flags, nil
}

func opsExamples(words []string, flags []opsFlag, examples []ops.Example) (string, error) {
	var lines []string
	for _, ex := range examples {
		var in map[string]any
		dec := json.NewDecoder(strings.NewReader(string(ex.Input)))
		dec.UseNumber()
		if err := dec.Decode(&in); err != nil {
			return "", fmt.Errorf("example %q: %w", ex.Name, err)
		}
		line := "  datawatch " + strings.Join(words, " ")
		for _, f := range flags {
			switch v := in[f.key].(type) {
			case nil:
			case bool:
				if v {
					line += " --" + f.name
				} else {
					line += " --" + f.name + "=false"
				}
			case []any:
				for _, item := range v {
					line += fmt.Sprintf(" --%s %q", f.name, item)
				}
			case string:
				line += fmt.Sprintf(" --%s %q", f.name, v)
			default:
				line += fmt.Sprintf(" --%s %v", f.name, v)
			}
		}
		if ex.Name != "" {
			lines = append(lines, "  # "+ex.Name)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}
