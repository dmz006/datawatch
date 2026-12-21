// Source: work-area design, new-code rules 1 and 4. Each committed list may only get shorter.

package workarea

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	repoLinesFile = "testdata/daemon_wide_repo_lines.txt"
	barePathsFile = "testdata/paths_without_machine.txt"
)

func TestDaemonWideRepositoryReadsOnlyFall(t *testing.T) {
	found := map[string]int{}
	eachSourceFile(t, []string{"internal", "cmd"}, func(rel string, src []byte, fset *token.FileSet, tree *ast.File) {
		lines := strings.Split(string(src), "\n")
		seen := map[int]bool{}
		// Identifiers only, so a comment that mentions the setting is not a read.
		ast.Inspect(tree, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && (id.Name == "WorktreeBaseRepo" || id.Name == "MergeBaseRepo") {
				if line := fset.Position(id.Pos()).Line; !seen[line] {
					seen[line] = true
					text := strings.ReplaceAll(strings.TrimSpace(lines[line-1]), "\t", " ")
					found[rel+"\t"+text]++
				}
			}
			return true
		})
	})

	allowed := map[string]int{}
	for _, cols := range readBaseline(t, repoLinesFile) {
		if len(cols) < 3 {
			t.Fatalf("%s: want file, line text and number of times, got %q", repoLinesFile, cols)
		}
		n, err := strconv.Atoi(cols[2])
		if err != nil || n < 1 {
			t.Fatalf("%s: bad number of times in %q", repoLinesFile, cols)
		}
		allowed[cols[0]+"\t"+cols[1]] += n
	}

	compareCounts(t, found, allowed,
		"new line naming the daemon-wide repository: ask the work-area interface (internal/workarea) instead",
		"line no longer found: lower internal/workarea/"+repoLinesFile)
}

func TestStoredPathsWithoutAMachineOnlyFall(t *testing.T) {
	found := map[string]int{}
	eachSourceFile(t, []string{"internal"}, func(rel string, _ []byte, _ *token.FileSet, tree *ast.File) {
		count := func(name string, st *ast.StructType) {
			for _, field := range barePathFields(st) {
				found[rel+"\t"+name+"."+field]++
			}
		}
		for _, decl := range tree.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				name := d.Name.Name
				if d.Recv != nil {
					name = receiverName(d.Recv.List[0].Type) + "." + name
				}
				walkStructs(d, name, count)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						walkStructs(s.Type, s.Name.Name, count)
					case *ast.ValueSpec:
						walkStructs(s, s.Names[0].Name, count)
					}
				}
			}
		}
	})

	allowed := map[string]int{}
	for _, cols := range readBaseline(t, barePathsFile) {
		if len(cols) != 2 {
			t.Fatalf("%s: want file and Struct.Field, got %q", barePathsFile, cols)
		}
		allowed[cols[0]+"\t"+cols[1]]++
	}

	compareCounts(t, found, allowed,
		"new stored path with no machine: store a workarea.Place or add a Machine field beside it",
		"field no longer found: remove it from internal/workarea/"+barePathsFile)
}

func barePathFields(st *ast.StructType) []string {
	var out []string
	tagged := false
	for _, f := range st.Fields.List {
		var tag reflect.StructTag
		if f.Tag != nil {
			raw, _ := strconv.Unquote(f.Tag.Value)
			tag = reflect.StructTag(raw)
		}
		var tagNames []string
		stored := false
		for _, key := range []string{"json", "yaml"} {
			if v, ok := tag.Lookup(key); ok {
				tagged = true
				name, _, _ := strings.Cut(v, ",")
				tagNames = append(tagNames, name)
				stored = stored || v != "-"
			}
		}
		neverStored := len(tagNames) > 0 && !stored
		for _, id := range f.Names {
			if id.Name == "Machine" {
				return nil
			}
			if !id.IsExported() || neverStored || !isStringOrStrings(f.Type) {
				continue
			}
			for _, name := range append([]string{id.Name}, tagNames...) {
				if namesAPath(name) {
					out = append(out, id.Name)
					break
				}
			}
		}
	}
	if !tagged {
		return nil
	}
	return out
}

func namesAPath(name string) bool {
	name = strings.ToLower(name)
	for _, word := range []string{"dir", "dirs", "path", "paths", "folder", "folders", "repo", "repos"} {
		if strings.HasSuffix(name, word) {
			return true
		}
	}
	return false
}

func isStringOrStrings(e ast.Expr) bool {
	if a, ok := e.(*ast.ArrayType); ok && a.Len == nil {
		e = a.Elt
	}
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "string"
}

// walkStructs also names anonymous and local structs, by what encloses them, so no entry needs a line number.
func walkStructs(root ast.Node, name string, found func(string, *ast.StructType)) {
	ast.Inspect(root, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.TypeSpec:
			walkStructs(x.Type, name+"."+x.Name.Name, found)
			return false
		case *ast.StructType:
			found(name, x)
			for _, f := range x.Fields.List {
				inner := name
				if len(f.Names) > 0 {
					inner += "." + f.Names[0].Name
				}
				walkStructs(f.Type, inner, found)
			}
			return false
		}
		return true
	})
}

func receiverName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return receiverName(x.X)
	case *ast.IndexExpr:
		return receiverName(x.X)
	case *ast.IndexListExpr:
		return receiverName(x.X)
	case *ast.Ident:
		return x.Name
	}
	return "?"
}

func eachSourceFile(t *testing.T, dirs []string, visit func(rel string, src []byte, fset *token.FileSet, tree *ast.File)) {
	t.Helper()
	root := filepath.Join("..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("module root: %v", err)
	}
	for _, dir := range dirs {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fset := token.NewFileSet()
			tree, err := parser.ParseFile(fset, path, src, 0)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			visit(filepath.ToSlash(rel), src, fset, tree)
			return nil
		})
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
	}
}

func readBaseline(t *testing.T, path string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, strings.Split(line, "\t"))
	}
	return out
}

func compareCounts(t *testing.T, found, allowed map[string]int, newHint, goneHint string) {
	t.Helper()
	keys := map[string]bool{}
	for k := range found {
		keys[k] = true
	}
	for k := range allowed {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		switch {
		case found[k] > allowed[k]:
			t.Errorf("%s\n  found %d, allowed %d: %s", newHint, found[k], allowed[k], k)
		case found[k] < allowed[k]:
			t.Errorf("%s\n  found %d, allowed %d: %s", goneHint, found[k], allowed[k], k)
		}
	}
}
