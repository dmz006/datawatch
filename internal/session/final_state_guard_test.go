// A new place that gives a session a final state fails here until it is
// reviewed. One for a gone terminal or process must go through gone_decision.go.

package session

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// finalWrites is how many writes of a final state a function has, how many must
// sit inside a function handed to endGone or judgeGoneFolder, and why.
type finalWrites struct {
	count, handed int
	why           string
}

const (
	gone       = "the terminal or process is gone"
	goneOrOpen = "one write for a gone terminal, one on a line read while it is open"
	theRun     = "what the run itself left or reported"
	whileOpen  = "a signal read while nothing shows the session gone"
	onPurpose  = "a kill, restart, abandoned launch or manual override"
	notAnEnd   = "a copied or restored state, or a schedule's own"
)

var reviewedFinalWrites = map[string]finalWrites{
	"finalise.go FinaliseGoneSessions":        {2, 2, gone},
	"finalise_folders.go folderUpdate":        {1, 1, gone},
	"manager.go ReconnectBackends":            {1, 1, gone},
	"manager.go ResumeMonitors":               {2, 2, gone},
	"manager.go reconcileSessions":            {1, 1, gone},
	"manager.go monitorOutput":                {2, 1, goneOrOpen},
	"launch_failed.go endAsLaunchFailure":     {1, 0, theRun},
	"launch_failed.go endRunExitedNonZero":    {1, 0, theRun},
	"one_time_shell.go endOneTimeShell":       {1, 0, theRun},
	"one_time_shell.go readOneTimeVerdict":    {1, 0, theRun},
	"one_time_shell.go endOneTimeShellIfGone": {1, 0, theRun},
	"shell_script_end.go failShellScript":     {1, 0, theRun},
	"manager.go subprocessFinish":             {2, 0, theRun},
	"manager.go StartScreenCapture":           {3, 0, whileOpen},
	"manager.go processOutputLine":            {2, 0, whileOpen},
	"state_engine.go markChannelEventAt":      {1, 0, whileOpen},
	"state_engine.go MarkACPEvent":            {1, 0, whileOpen},
	"oneshot_reap.go ReapFinishedOneShots":    {1, 0, whileOpen},
	"finish_signal.go finishOnSignal":         {1, 0, whileOpen},
	"finished_idle.go CloseFinishedIdle":      {1, 0, whileOpen},
	"end_reason.go EndSession":                {1, 0, onPurpose},
	"end_reason.go endSessionAs":              {1, 0, onPurpose},
	"end_reason.go abortLaunch":               {1, 0, onPurpose},
	"end_reason.go markEnded":                 {1, 0, onPurpose},
	"launch_registry.go DrainLaunches":        {1, 0, onPurpose},
	"manager.go RestartSession":               {1, 0, onPurpose},
	"manager.go SetState":                     {2, 0, onPurpose},
	"tracker.go RecordStateChange":            {1, 0, notAnEnd},
	"tracker.go RecordCompleteWithReason":     {1, 0, notAnEnd},
	"ui_prompt_blocked.go clearUIPrompt":      {1, 0, notAnEnd},
	"schedule_settle.go settleLocked":         {1, 0, notAnEnd},
}

// stateNotFinal reports a value that cannot end a session.
func stateNotFinal(e ast.Expr) bool {
	var name string
	switch v := e.(type) {
	case *ast.Ident:
		name = v.Name
	case *ast.SelectorExpr:
		name = v.Sel.Name
	case *ast.BasicLit:
		return true
	}
	switch name {
	case "StateRunning", "StateWaitingInput", "StateStalled", "StateRateLimited":
		return true
	}
	// Schedules and the work queue have states of their own.
	return strings.HasPrefix(name, "Sched") || strings.HasPrefix(name, "QueueState")
}

// endingArgument reports an argument of SetState or MarkChannelEvent that can
// end a session.
func endingArgument(e ast.Expr) bool {
	if id, ok := e.(*ast.Ident); ok && (id.Name == "EventRunning" || id.Name == "EventIdle") {
		return false
	}
	return !stateNotFinal(e)
}

// finalWriteCount counts, per function, the writes that can end a session and
// how many of them sit inside a function handed to the gone decision.
func finalWriteCount(f *ast.File, file string, total, decided map[string]int) {
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		key := file + " " + fn.Name.Name
		var handed []ast.Node
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "endGone" || sel.Sel.Name == "judgeGoneFolder") {
					for _, arg := range call.Args {
						if lit, ok := arg.(*ast.FuncLit); ok {
							handed = append(handed, lit)
						}
					}
				}
			}
			return true
		})
		count := func(n ast.Node) {
			total[key]++
			for _, lit := range handed {
				if n.Pos() >= lit.Pos() && n.End() <= lit.End() {
					decided[key]++
					return
				}
			}
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.AssignStmt:
				for i, lhs := range v.Lhs {
					sel, ok := lhs.(*ast.SelectorExpr)
					if ok && sel.Sel.Name == "State" && len(v.Rhs) == len(v.Lhs) && !stateNotFinal(v.Rhs[i]) {
						count(v)
					}
				}
			case *ast.CallExpr:
				switch fun := v.Fun.(type) {
				case *ast.SelectorExpr:
					switch fun.Sel.Name {
					case "markEnded", "endSessionAs", "endOneTimeShell":
						count(v)
					case "SetState", "MarkChannelEvent":
						if len(v.Args) > 0 && endingArgument(v.Args[len(v.Args)-1]) {
							count(v)
						}
					}
				case *ast.Ident:
					// The reading of printed output alone is a fallback too.
					if fun.Name == "GoneFinalState" {
						count(v)
					}
				}
			}
			return true
		})
	}
}

func scanFinalWrites(t *testing.T, sources map[string]string) (total, decided map[string]int) {
	t.Helper()
	total, decided = map[string]int{}, map[string]int{}
	for name, src := range sources {
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		finalWriteCount(f, name, total, decided)
	}
	return total, decided
}

func finalWriteProblems(total, decided map[string]int, reviewed map[string]finalWrites) []string {
	var out []string
	for key, n := range total {
		want, known := reviewed[key]
		switch {
		case !known:
			out = append(out, fmt.Sprintf("%s: %d write(s) of a final state, not reviewed", key, n))
		case n != want.count:
			out = append(out, fmt.Sprintf("%s: %d write(s) of a final state, %d reviewed", key, n, want.count))
		case decided[key] != want.handed:
			out = append(out, fmt.Sprintf("%s: %d write(s) inside the gone decision, %d reviewed", key, decided[key], want.handed))
		}
	}
	for key := range reviewed {
		if total[key] == 0 {
			out = append(out, key+": reviewed, but writes no final state now")
		}
	}
	sort.Strings(out)
	return out
}

func TestEveryFinalStateWriteIsReviewed(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{}
	for _, e := range entries {
		if name := e.Name(); strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			sources[name] = string(b)
		}
	}
	total, decided := scanFinalWrites(t, sources)
	if problems := finalWriteProblems(total, decided, reviewedFinalWrites); len(problems) > 0 {
		t.Errorf("a session that ends because its terminal or process is gone writes its state only inside the "+
			"function given to endGone or judgeGoneFolder; any other new write needs a row in reviewedFinalWrites:\n%s",
			strings.Join(problems, "\n"))
	}
}

// The guard itself: each way round the decision is reported.
func TestFinalStateGuardSeesARouteThatGoesRound(t *testing.T) {
	reviewed := map[string]finalWrites{"x.go route": {1, 1, gone}}
	for name, body := range map[string]string{
		"its own checks, then its own write": `if m.endIfLaunchFailed(id) { return }; s.State = StateComplete`,
		"markEnded outside":                  `m.markEnded(s, StateComplete, why)`,
		"a state held in a variable":         `s.State, s.UpdatedAt = state, now`,
		"a completion event":                 `m.MarkChannelEvent(id, EventComplete)`,
		"the manual override":                `m.SetState(id, StateComplete)`,
		"the printed-line reading alone":     `state, _ := GoneFinalState(tail); _ = state`,
		"a second write beside the decision": `m.endGone(id, func() { s.State = StateComplete }); s.State = StateFailed`,
	} {
		total, decided := scanFinalWrites(t, map[string]string{"x.go": "package session\nfunc route() {" + body + "}"})
		if len(finalWriteProblems(total, decided, reviewed)) == 0 {
			t.Errorf("%s: not reported", name)
		}
	}
	total, decided := scanFinalWrites(t, map[string]string{
		"x.go": "package session\nfunc route() { m.endGone(id, func() { s.State = StateComplete }) }"})
	if p := finalWriteProblems(total, decided, reviewed); len(p) != 0 {
		t.Errorf("a route through the decision is reported: %v", p)
	}
}

// Every scan for a printed completion line asks whether the pi launch's own
// result allows it.
func TestEveryPrintedCompletionScanAsksForThePiResult(t *testing.T) {
	asks := func(n ast.Node) (found bool) {
		ast.Inspect(n, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "piResultAllows" {
				found = true
			}
			return !found
		})
		return found
	}
	scans := 0
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.RangeStmt:
				call, ok := v.X.(*ast.CallExpr)
				if !ok {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "effectiveCompletionPatterns" {
					scans++
					if !asks(v.Body) {
						t.Errorf("%s: a completion scan does not ask piResultAllows", fset.Position(v.Pos()))
					}
				}
			case *ast.FuncDecl:
				if v.Name.Name == "oneShotFinishReason" {
					scans++
					if !asks(v) {
						t.Errorf("%s: the reaper's scan does not ask piResultAllows", fset.Position(v.Pos()))
					}
				}
			}
			return true
		})
	}
	if scans < 7 {
		t.Errorf("%d completion scans found, 7 reviewed; the guard may have stopped seeing them", scans)
	}
}

func namesSessionManager(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name == "mgr" || v.Name == "manager"
	case *ast.SelectorExpr:
		return v.Sel.Name == "mgr" || v.Sel.Name == "manager"
	}
	return false
}

// Outside this package a session is ended through the manager. These are the
// places that write a final state themselves, none for a gone terminal.
func TestNoOtherPackageWritesAFinalState(t *testing.T) {
	reviewed := map[string]int{
		"cmd/datawatch/cli_end_record.go":       1, // the CLI's own kill
		"cmd/datawatch/council_session_end.go":  2, // a persona's answer, no terminal
		"internal/server/agent_api.go SetState": 1, // a worker's reported result
		"internal/server/api.go SetState":       1, // the manual override
	}
	got := map[string]int{}
	here, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			if dir, err := filepath.Abs(filepath.Dir(path)); err != nil || dir == here {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			rel := strings.TrimPrefix(filepath.ToSlash(path), "../../")
			ast.Inspect(f, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.AssignStmt:
					for i, rhs := range v.Rhs {
						sel, ok := rhs.(*ast.SelectorExpr)
						if !ok || i >= len(v.Lhs) || stateNotFinal(sel) {
							continue
						}
						pkg, isPkg := sel.X.(*ast.Ident)
						to, isField := v.Lhs[i].(*ast.SelectorExpr)
						if isPkg && isField && pkg.Name == "session" && to.Sel.Name == "State" {
							got[rel]++
						}
					}
				case *ast.CallExpr:
					if sel, ok := v.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "SetState" && namesSessionManager(sel.X) {
						got[rel+" SetState"]++
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	for key, n := range got {
		if reviewed[key] != n {
			t.Errorf("%s: %d final-state write(s), %d reviewed; end a session through the manager", key, n, reviewed[key])
		}
	}
	for key := range reviewed {
		if got[key] == 0 {
			t.Errorf("%s: reviewed, but not found; the scan may have stopped seeing it", key)
		}
	}
}
