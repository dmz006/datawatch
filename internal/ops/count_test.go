package ops_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const repoRoot = "../.."

// A registration in these files is produced from a definition, so it is not written by hand.
var producedAdapters = []string{
	"internal/server/ops_http.go",
	"internal/mcp/ops_tools.go",
	"cmd/datawatch/ops_cli.go",
	"internal/router/ops_cmd.go",
}

type surfaceCounts struct {
	Registrations int            `json:"registrations"`
	Kinds         map[string]int `json:"kinds"`
}

type sourceFile struct {
	path string
	ast  *ast.File
}

func goSources(t *testing.T, fset *token.FileSet) []sourceFile {
	t.Helper()
	var out []sourceFile
	for _, top := range []string{"internal", "cmd"} {
		walkFiles(t, top, func(rel string) {
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return
			}
			f, err := parser.ParseFile(fset, filepath.Join(repoRoot, rel), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("parse %s: %v", rel, err)
			}
			out = append(out, sourceFile{rel, f})
		})
	}
	return out
}

func walkFiles(t *testing.T, top string, visit func(rel string)) {
	t.Helper()
	err := filepath.WalkDir(filepath.Join(repoRoot, top), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(repoRoot, p)
		if err != nil {
			return err
		}
		visit(filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatalf("read %s: %v", top, err)
	}
}

// Go lets slice and map elements leave the type name out; skipping those would leave a definition unchecked.
func literals(f *ast.File, isType func(ast.Expr) bool) []*ast.CompositeLit {
	wanted := func(e ast.Expr) bool {
		if star, ok := e.(*ast.StarExpr); ok {
			e = star.X
		}
		return e != nil && isType(e)
	}
	var out []*ast.CompositeLit
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if lit.Type != nil && isType(lit.Type) {
			out = append(out, lit)
		}
		var elem ast.Expr
		switch typ := lit.Type.(type) {
		case *ast.ArrayType:
			elem = typ.Elt
		case *ast.MapType:
			elem = typ.Value
		}
		if !wanted(elem) {
			return true
		}
		for _, e := range lit.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				e = kv.Value
			}
			if inner, ok := e.(*ast.CompositeLit); ok && inner.Type == nil {
				out = append(out, inner)
			}
		}
		return true
	})
	return out
}

func selector(pkg, name string) func(ast.Expr) bool {
	return func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != name {
			return false
		}
		x, ok := sel.X.(*ast.Ident)
		return ok && x.Name == pkg
	}
}

func methodCalls(f *ast.File, args int, names ...string) int {
	n := 0
	ast.Inspect(f, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || (args > 0 && len(call.Args) != args) {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && slices.Contains(names, sel.Sel.Name) {
			n++
		}
		return true
	})
	return n
}

func typedConstants(f *ast.File, typeName string) int {
	n := 0
	ast.Inspect(f, func(node ast.Node) bool {
		decl, ok := node.(*ast.GenDecl)
		if !ok || decl.Tok != token.CONST {
			return true
		}
		for _, spec := range decl.Specs {
			value := spec.(*ast.ValueSpec)
			if id, ok := value.Type.(*ast.Ident); ok && id.Name == typeName {
				n += len(value.Names)
			}
		}
		return true
	})
	return n
}

func countSurfaces(t *testing.T) surfaceCounts {
	t.Helper()
	kinds := map[string]int{"web_api": 0, "agent_tools": 0, "command_line": 0, "chat_commands": 0, "api_description_files": 0}
	for _, src := range goSources(t, token.NewFileSet()) {
		if slices.Contains(producedAdapters, src.path) {
			continue
		}
		switch {
		case strings.HasPrefix(src.path, "internal/server/"):
			kinds["web_api"] += methodCalls(src.ast, 2, "Handle", "HandleFunc")
		case strings.HasPrefix(src.path, "internal/mcp/"):
			kinds["agent_tools"] += methodCalls(src.ast, 0, "AddTool", "AddTools")
		case strings.HasPrefix(src.path, "cmd/datawatch/"):
			kinds["command_line"] += len(literals(src.ast, selector("cobra", "Command")))
		case strings.HasPrefix(src.path, "internal/router/"):
			kinds["chat_commands"] += typedConstants(src.ast, "CommandType")
		}
	}
	total := kinds["web_api"] + kinds["agent_tools"] + kinds["command_line"] + kinds["chat_commands"]
	for _, top := range []string{"internal", "docs"} {
		walkFiles(t, top, func(rel string) {
			if base := path.Base(rel); base == "openapi.yaml" || base == "openapi.yml" {
				kinds["api_description_files"]++
			}
		})
	}
	return surfaceCounts{Registrations: total, Kinds: kinds}
}

// Design piece 64: the count of hand-written surfaces can only fall.
func TestHandWrittenSurfaceCountOnlyFalls(t *testing.T) {
	raw, err := os.ReadFile("testdata/counts.json")
	if err != nil {
		t.Fatalf("read the baseline: %v", err)
	}
	var base surfaceCounts
	if err := json.Unmarshal(raw, &base); err != nil {
		t.Fatalf("read the baseline: %v", err)
	}
	got := countSurfaces(t)
	published, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("hand-written surfaces: %s", published)

	compare := func(what string, have, want int) {
		switch {
		case have > want:
			t.Errorf("%s: %d hand-written, above the baseline of %d: define the action once as an ops.Definition", what, have, want)
		case have < want:
			t.Errorf("%s: %d hand-written, below the baseline of %d: lower the baseline to %d in internal/ops/testdata/counts.json", what, have, want, have)
		}
	}
	compare("registrations", got.Registrations, base.Registrations)
	for kind, have := range got.Kinds {
		compare(kind, have, base.Kinds[kind])
	}
}

func definitionType(src sourceFile) func(ast.Expr) bool {
	if path.Dir(src.path) == "internal/ops" {
		return func(e ast.Expr) bool {
			id, ok := e.(*ast.Ident)
			return ok && id.Name == "Definition"
		}
	}
	for _, imp := range src.ast.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err != nil || p != "github.com/dmz006/datawatch/internal/ops" {
			continue
		}
		name := "ops"
		if imp.Name != nil {
			name = imp.Name.Name
		}
		return selector(name, "Definition")
	}
	return nil
}

func setsText(lit *ast.CompositeLit, field string) bool {
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != field {
			continue
		}
		basic, ok := kv.Value.(*ast.BasicLit)
		return !ok || (basic.Value != `""` && basic.Value != "``")
	}
	return false
}

// Design piece 58: every operation definition declares its permission and its level.
func TestEveryOperationDeclaresPermissionAndLevel(t *testing.T) {
	fset := token.NewFileSet()
	for _, src := range goSources(t, fset) {
		isDefinition := definitionType(src)
		if isDefinition == nil {
			continue
		}
		for _, lit := range literals(src.ast, isDefinition) {
			for _, field := range []string{"Permission", "Level"} {
				if !setsText(lit, field) {
					t.Errorf("%s:%d: this operation definition does not set %s", src.path, fset.Position(lit.Pos()).Line, field)
				}
			}
		}
	}
}
