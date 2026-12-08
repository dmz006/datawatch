package settings_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

const handCopiedFile = "testdata/hand_copied.txt"

// Source: settings table design, "The count of hand-copied settings": it only falls, and a new one fails.
func TestHandCopiedSettingsOnlyFall(t *testing.T) {
	read := readByHandAtStart(t)
	raw, err := os.ReadFile(handCopiedFile)
	if err != nil {
		t.Fatalf("read the baseline: %v\nread by hand now (%d):\n%s", err, len(read), strings.Join(read, "\n"))
	}
	baseline := strings.Fields(string(raw))
	if n := len(slices.Compact(slices.Sorted(slices.Values(baseline)))); n != len(baseline) {
		t.Errorf("%s repeats %d name(s)", handCopiedFile, len(baseline)-n)
	}
	if added := without(read, baseline); len(added) > 0 {
		t.Errorf("runStart now reads %d setting(s) by hand that %s does not list. Declare them in the settings table instead:\n%s",
			len(added), handCopiedFile, strings.Join(added, "\n"))
	}
	if gone := without(baseline, read); len(gone) > 0 {
		t.Errorf("the count fell. Lower the baseline: remove these %d line(s) from %s:\n%s",
			len(gone), handCopiedFile, strings.Join(gone, "\n"))
	}
}

func without(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(s string) bool { return slices.Contains(b, s) })
}

func readByHandAtStart(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../../cmd/datawatch/*.go")
	if err != nil {
		t.Fatal(err)
	}
	var body *ast.BlockStmt
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range parsed.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "runStart" {
				body = fn.Body
			}
		}
	}
	if body == nil {
		t.Fatal("cmd/datawatch has no runStart function")
	}
	found := map[string]bool{}
	aliases := map[*ast.Object][]string{} //nolint:staticcheck // go/types would need all of cmd/datawatch type-checked; parser objects resolve these locals
	ast.Inspect(body, func(n ast.Node) bool {
		if as, ok := n.(*ast.AssignStmt); ok && as.Tok == token.DEFINE && len(as.Lhs) == len(as.Rhs) {
			for i, rhs := range as.Rhs {
				id, isIdent := as.Lhs[i].(*ast.Ident)
				if path, ok := cfgPath(rhs, aliases); ok && isIdent && id.Obj != nil && len(path) > 0 {
					aliases[id.Obj] = path
				}
			}
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		path, ok := cfgPath(sel, aliases)
		if !ok {
			return true
		}
		if name := settingName(path); name != "" {
			found[name] = true
		}
		return false
	})
	return slices.Sorted(maps.Keys(found))
}

func cfgPath(e ast.Expr, aliases map[*ast.Object][]string) ([]string, bool) { //nolint:staticcheck // go/types would need all of cmd/datawatch type-checked; parser objects resolve these locals
	switch x := e.(type) {
	case *ast.Ident:
		if path, ok := aliases[x.Obj]; ok && x.Obj != nil {
			return slices.Clone(path), true
		}
		return nil, x.Name == "cfg"
	case *ast.UnaryExpr:
		return cfgPath(x.X, aliases)
	case *ast.SelectorExpr:
		path, ok := cfgPath(x.X, aliases)
		return append(path, x.Sel.Name), ok
	}
	return nil, false
}

// A whole section passed on names no setting; a block inside a section does, so a new one is caught.
func settingName(path []string) string {
	root := reflect.TypeOf(config.Config{})
	typ := root
	var walked []string
	for _, name := range path {
		if typ.Kind() != reflect.Struct {
			break
		}
		f, ok := typ.FieldByName(name)
		if !ok {
			if _, method := reflect.PointerTo(typ).MethodByName(name); method {
				return "cfg." + strings.Join(append(walked, name), ".")
			}
			break
		}
		walked = append(walked, name)
		typ = f.Type
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
	}
	if len(walked) == 0 || len(walked) == 1 && typ.Kind() == reflect.Struct && typ.PkgPath() == root.PkgPath() {
		return ""
	}
	return "cfg." + strings.Join(walked, ".")
}
