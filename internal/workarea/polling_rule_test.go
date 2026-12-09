package workarea

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var pollingCheckedPackages = []string{"workarea", "sessionfacts", "runner", "whois", "ops", "settings"}

// Source: design piece 60 (events, not polling) and second design read change 26: timers and sleeps in new packages stay at zero.
func TestNewPackagesDoNotPoll(t *testing.T) {
	checked := 0
	for _, pkg := range pollingCheckedPackages {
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
			checked++
			for _, found := range pollingCalls(t, name) {
				t.Errorf("%s: %s", found.pos, found.what)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no source files were checked")
	}
}

type pollingCall struct {
	pos  token.Position
	what string
}

func pollingCalls(t *testing.T, name string) []pollingCall {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	timeName := ""
	for _, imp := range file.Imports {
		if path, _ := strconv.Unquote(imp.Path.Value); path != "time" {
			continue
		}
		timeName = "time"
		if imp.Name != nil {
			timeName = imp.Name.Name
		}
	}
	if timeName == "" {
		return nil
	}
	var found []pollingCall
	var walk func(n ast.Node, inLoop bool)
	walk = func(n ast.Node, inLoop bool) {
		ast.Inspect(n, func(c ast.Node) bool {
			switch node := c.(type) {
			case *ast.ForStmt:
				if node.Init != nil {
					walk(node.Init, inLoop)
				}
				if node.Cond != nil {
					walk(node.Cond, inLoop)
				}
				if node.Post != nil {
					walk(node.Post, inLoop)
				}
				walk(node.Body, true)
				return false
			case *ast.RangeStmt:
				walk(node.X, inLoop)
				walk(node.Body, true)
				return false
			case *ast.CallExpr:
				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok || id.Name != timeName {
					return true
				}
				switch sel.Sel.Name {
				case "NewTicker", "Tick":
					found = append(found, pollingCall{fset.Position(node.Pos()), "time." + sel.Sel.Name + " is a polling timer"})
				case "Sleep", "After", "NewTimer":
					if inLoop {
						found = append(found, pollingCall{fset.Position(node.Pos()), "time." + sel.Sel.Name + " inside a loop is polling"})
					}
				}
			}
			return true
		})
	}
	walk(file, false)
	return found
}
