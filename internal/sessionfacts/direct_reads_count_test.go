package sessionfacts

import (
	"bufio"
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

// Skeleton-rules check, row 3: no new direct read of an agent's screen, processes or log outside the session adapter.
var directReadKinds = map[string]string{
	"CapturePaneLiveTail":   "screen",
	"CapturePaneScrollback": "screen",
	"CapturePaneVisible":    "screen",
	"CapturePaneANSI":       "screen",
	"PanePID":               "process",
	"PaneTTY":               "process",
	"PaneCommand":           "process",
	"TailOutput":            "log",
}

// TestDirectSessionReadsOnlyFall enforces the design rule of the skeleton-rules check (row 3): it fails on a direct read outside the allowed files and on a baselined read that is gone.
func TestDirectSessionReadsOnlyFall(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := readTestLines(t, filepath.Join("testdata", "direct_read_allowed.txt"))
	baseline := map[string]int{}
	for _, line := range readTestLines(t, filepath.Join("testdata", "direct_reads.txt")) {
		cut := strings.LastIndex(line, "\t")
		n, err := strconv.Atoi(line[cut+1:])
		if cut < 0 || err != nil {
			t.Fatalf("testdata/direct_reads.txt: want file<TAB>line<TAB>times, got %q", line)
		}
		baseline[line[:cut]] = n
	}

	current := map[string]int{}
	kinds := map[string]int{}
	for _, r := range scanDirectReads(t, root, allowed) {
		current[r.key]++
		kinds[r.kind]++
	}
	t.Logf("direct reads outside the allowed files: screen %d, process %d, log %d", kinds["screen"], kinds["process"], kinds["log"])

	keys := make([]string, 0, len(current)+len(baseline))
	for k := range current {
		keys = append(keys, k)
	}
	for k := range baseline {
		if _, ok := current[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	var problems []string
	for _, k := range keys {
		have, want := current[k], baseline[k]
		switch {
		case have > want:
			problems = append(problems, fmt.Sprintf("NEW direct read (%d now, %d in baseline): %s\n  ask the facts before adding it to testdata/direct_reads.txt, or move the read behind the session adapter", have, want, strings.ReplaceAll(k, "\t", "  ")))
		case have < want:
			problems = append(problems, fmt.Sprintf("GONE direct read (%d now, %d in baseline): %s\n  lower testdata/direct_reads.txt to match", have, want, strings.ReplaceAll(k, "\t", "  ")))
		}
	}
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

type directRead struct {
	key  string
	kind string
}

func scanDirectReads(t *testing.T, root string, allowed []string) []directRead {
	t.Helper()
	fset := token.NewFileSet()
	var reads []directRead
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if isDirectReadAllowed(rel, allowed) {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			file, err := parser.ParseFile(fset, path, src, 0)
			if err != nil {
				return err
			}
			lines := strings.Split(string(src), "\n")
			add := func(pos token.Pos, kind string) {
				line := lines[fset.Position(pos).Line-1]
				reads = append(reads, directRead{key: rel + "\t" + strings.TrimSpace(line), kind: kind})
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					sel, ok := x.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					if kind, hit := directReadKinds[sel.Sel.Name]; hit {
						add(x.Pos(), kind)
					} else if id, ok := sel.X.(*ast.Ident); ok && id.Name == "os" {
						for _, arg := range x.Args {
							if a, ok := arg.(*ast.SelectorExpr); ok && a.Sel.Name == "LogFile" {
								add(x.Pos(), "log")
							}
						}
					}
				case *ast.BasicLit:
					if v, err := strconv.Unquote(x.Value); x.Kind == token.STRING && err == nil && strings.HasPrefix(v, "/proc") {
						add(x.Pos(), "process")
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return reads
}

func isDirectReadAllowed(rel string, allowed []string) bool {
	for _, a := range allowed {
		if rel == a || (strings.HasSuffix(a, "/") && strings.HasPrefix(rel, a)) {
			return true
		}
	}
	return false
}

func readTestLines(t *testing.T, name string) []string {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if s := strings.TrimSpace(sc.Text()); s != "" {
			out = append(out, s)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
