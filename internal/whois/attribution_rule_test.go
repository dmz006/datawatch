package whois

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const whoisImportPath = "github.com/dmz006/datawatch/internal/whois"

var newPackages = []string{"workarea", "sessionfacts", "runner", "whois", "ops", "settings"}

var whoFieldNames = map[string]bool{
	"actor": true, "by": true, "caller": true,
	"createdby": true, "grantedby": true, "decidedby": true,
}

// Source: design piece 68 (who is this), second design read change 20: a stored "who" field holds Attribution.
func TestNewStoredStructuresHoldAttribution(t *testing.T) {
	for _, pkg := range newPackages {
		dir := filepath.Join("..", pkg)
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no Go files read in %s: %v", dir, err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			fset, file := parseSource(t, name)
			isAttribution := attributionMatcher(file, pkg == "whois")
			ast.Inspect(file, func(n ast.Node) bool {
				if spec, ok := n.(*ast.TypeSpec); ok && pkg == "whois" && spec.Name.Name == "Attribution" {
					return false
				}
				st, ok := n.(*ast.StructType)
				if !ok || !hasJSONTags(st) {
					return true
				}
				for _, f := range st.Fields.List {
					if isAttribution(f.Type) {
						continue
					}
					for _, field := range fieldNames(f) {
						if namesWho(field) || namesWho(jsonName(f)) {
							t.Errorf("%s: stored field %s names who acted: its type must be whois.Attribution",
								fset.Position(f.Pos()), field)
						}
					}
				}
				return true
			})
		}
	}
}

// Source: design piece 68, "every new record of an action keeps three fields": caller, name given and surface.
func TestListedActionRecordsHoldAttribution(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "action_records.txt"))
	if err != nil {
		t.Fatal(err)
	}
	listed := 0
	for i, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		listed++
		name, record, ok := strings.Cut(line, "\t")
		if !ok {
			t.Errorf("action_records.txt line %d: want file<TAB>StructName, got %q", i+1, line)
			continue
		}
		_, file := parseSource(t, filepath.Join("..", "..", filepath.FromSlash(name)))
		st := findStruct(file, record)
		if st == nil {
			t.Errorf("%s: listed record %s is gone", name, record)
			continue
		}
		isAttribution := attributionMatcher(file, path.Dir(name) == "internal/whois")
		holds := false
		for _, f := range st.Fields.List {
			holds = holds || isAttribution(f.Type)
		}
		if !holds {
			t.Errorf("%s: record of an action %s has no field of type whois.Attribution", name, record)
		}
	}
	if listed == 0 {
		t.Error("action_records.txt lists no record")
	}
}

func parseSource(t *testing.T, name string) (*token.FileSet, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return fset, file
}

// attributionMatcher accepts Attribution and *Attribution under the name this file knows the package by.
func attributionMatcher(file *ast.File, inWhois bool) func(ast.Expr) bool {
	local := ""
	for _, imp := range file.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err != nil || p != whoisImportPath {
			continue
		}
		local = "whois"
		if imp.Name != nil {
			local = imp.Name.Name
		}
	}
	return func(e ast.Expr) bool {
		if star, ok := e.(*ast.StarExpr); ok {
			e = star.X
		}
		switch x := e.(type) {
		case *ast.Ident:
			return inWhois && x.Name == "Attribution"
		case *ast.SelectorExpr:
			pkg, ok := x.X.(*ast.Ident)
			return ok && local != "" && pkg.Name == local && x.Sel.Name == "Attribution"
		}
		return false
	}
}

func findStruct(file *ast.File, name string) *ast.StructType {
	var found *ast.StructType
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, s := range gen.Specs {
			if spec, ok := s.(*ast.TypeSpec); ok && spec.Name.Name == name {
				found, _ = spec.Type.(*ast.StructType)
			}
		}
	}
	return found
}

func jsonTag(f *ast.Field) (string, bool) {
	if f.Tag == nil {
		return "", false
	}
	raw, err := strconv.Unquote(f.Tag.Value)
	if err != nil {
		return "", false
	}
	return reflect.StructTag(raw).Lookup("json")
}

func jsonName(f *ast.Field) string {
	tag, _ := jsonTag(f)
	name, _, _ := strings.Cut(tag, ",")
	return name
}

func hasJSONTags(st *ast.StructType) bool {
	for _, f := range st.Fields.List {
		if _, ok := jsonTag(f); ok {
			return true
		}
	}
	return false
}

func fieldNames(f *ast.Field) []string {
	var names []string
	for _, n := range f.Names {
		names = append(names, n.Name)
	}
	if len(names) > 0 {
		return names
	}
	// An embedded field is named after its type.
	e := f.Type
	if star, ok := e.(*ast.StarExpr); ok {
		e = star.X
	}
	switch x := e.(type) {
	case *ast.Ident:
		return []string{x.Name}
	case *ast.SelectorExpr:
		return []string{x.Sel.Name}
	}
	return nil
}

func namesWho(name string) bool {
	return whoFieldNames[strings.ToLower(strings.ReplaceAll(name, "_", ""))]
}
