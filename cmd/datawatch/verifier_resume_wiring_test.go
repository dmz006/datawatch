package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"strings"
	"testing"
)

// 05-F032: the daemon wires the verifier resume hooks (see internal/autonomous/verifier_resume_boot_test.go).
func TestTheDaemonWiringGivesTheManagerAVerifierReattachWaiterAndResultReader(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool { //nolint:staticcheck // the scan wants every non-test file of the package, whatever its build tags
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	called := map[string]bool{}
	for _, pkg := range pkgs {
		for _, f := range pkg.Files {
			ast.Inspect(f, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if s, ok := c.Fun.(*ast.SelectorExpr); ok {
						called[s.Sel.Name] = true
					}
					if id, ok := c.Fun.(*ast.Ident); ok {
						called[id.Name] = true
					}
				}
				return true
			})
		}
	}
	if !called["wireVerifierResume"] {
		t.Error("no daemon code calls wireVerifierResume: a verifier that survived a restart is never re-attached")
	}
	for _, setter := range []string{"SetVerifierReattachFn", "SetVerifierResultReader"} {
		if !called[setter] {
			t.Errorf("no daemon code calls Manager.%s: a verifier that survived a restart is never re-attached", setter)
		}
	}
}
