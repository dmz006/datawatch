package whois

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Helpers that return the word as something other than who acted: deriveBox groups memories by source.
var operatorNotAName = map[string]bool{"internal/memory/room_detector.go:deriveBox": true}

type operatorLiterals struct {
	fallbacks, unsure map[string]int
	comparisons       int
}

// Design 4.3 section 12, "Rules for new code": no new name that falls back to "operator".
func TestFallbacksToOperatorOnlyFall(t *testing.T) {
	found := scanOperatorLiterals(t, filepath.Join("..", ".."))

	added, gone := diffBaseline(t, "testdata/operator_fallbacks.txt", found.fallbacks)
	for _, e := range added {
		t.Errorf("new fallback to \"operator\" (leave the name empty or use whois.From):\n%s", e)
	}
	for _, e := range gone {
		t.Errorf("fallback is gone, lower testdata/operator_fallbacks.txt:\n%s", e)
	}

	added, gone = diffBaseline(t, "testdata/operator_unsure.txt", found.unsure)
	for _, e := range added {
		t.Logf("unsure use added:\n%s", e)
	}
	for _, e := range gone {
		t.Logf("unsure use gone:\n%s", e)
	}
	t.Logf("fallbacks %d, unsure %d, comparisons left out %d", total(found.fallbacks), total(found.unsure), found.comparisons)
}

func scanOperatorLiterals(t *testing.T, root string) operatorLiterals {
	t.Helper()
	found := operatorLiterals{fallbacks: map[string]int{}, unsure: map[string]int{}}
	files := 0
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if rel == "internal/whois" || d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			files++
			return found.addFile(path, rel)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files == 0 {
		t.Fatalf("no Go files read under %s", root)
	}
	return found
}

func (found *operatorLiterals) addFile(path, rel string) error {
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		return err
	}
	lines := strings.Split(string(src), "\n")
	var stack []ast.Node
	fn := ""
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			if _, ok := stack[len(stack)-1].(*ast.FuncDecl); ok {
				fn = ""
			}
			stack = stack[:len(stack)-1]
			return true
		}
		if d, ok := n.(*ast.FuncDecl); ok {
			fn = d.Name.Name
		}
		stack = append(stack, n)
		lit, ok := n.(*ast.BasicLit)
		if !ok || stringValue(lit) != "operator" {
			return true
		}
		text := strings.ReplaceAll(strings.TrimSpace(lines[fset.Position(lit.Pos()).Line-1]), "\t", " ")
		key := rel + "\t" + text
		switch p := stack[len(stack)-2].(type) {
		case *ast.BinaryExpr:
			if p.Op == token.EQL || p.Op == token.NEQ {
				found.comparisons++
				return true
			}
		case *ast.AssignStmt:
			for i, v := range p.Rhs {
				if v == lit && len(p.Lhs) == len(p.Rhs) && namesAnActor(targetName(p.Lhs[i])) {
					found.fallbacks[key]++
					return true
				}
			}
		case *ast.ValueSpec:
			for i, v := range p.Values {
				if v == lit && namesAnActor(p.Names[i].Name) {
					found.fallbacks[key]++
					return true
				}
			}
		case *ast.KeyValueExpr:
			if id, ok := p.Key.(*ast.Ident); ok && p.Value == lit && namesAnActor(id.Name) {
				found.fallbacks[key]++
				return true
			}
		case *ast.ReturnStmt:
			if !operatorNotAName[rel+":"+fn] {
				found.fallbacks[key]++
				return true
			}
		}
		found.unsure[key]++
		return true
	})
	return nil
}

func stringValue(e ast.Expr) string {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return s
}

func targetName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return v.Sel.Name
	case *ast.StarExpr:
		return targetName(v.X)
	case *ast.IndexExpr:
		// body["actor"] = "operator" is how the request builders guard an empty name.
		return stringValue(v.Index)
	}
	return ""
}

func namesAnActor(name string) bool {
	n := strings.ToLower(strings.ReplaceAll(name, "_", ""))
	return n == "caller" || strings.HasSuffix(n, "actor") || strings.HasSuffix(n, "by")
}

func diffBaseline(t *testing.T, path string, found map[string]int) (added, gone []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		i := strings.LastIndex(line, "\t")
		if i < 0 {
			t.Fatalf("%s: bad entry %q", path, line)
		}
		times, err := strconv.Atoi(line[i+1:])
		if err != nil {
			t.Fatalf("%s: bad entry %q", path, line)
		}
		want[line[:i]] = times
	}
	for key, times := range found {
		if times > want[key] {
			added = append(added, fmt.Sprintf("%s\t%d", key, times))
		}
	}
	for key, times := range want {
		if found[key] < times {
			gone = append(gone, fmt.Sprintf("%s\t%d", key, times))
		}
	}
	sort.Strings(added)
	sort.Strings(gone)
	return added, gone
}

func total(m map[string]int) (n int) {
	for _, times := range m {
		n += times
	}
	return n
}
