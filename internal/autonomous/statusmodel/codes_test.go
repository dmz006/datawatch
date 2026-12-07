package statusmodel_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	sm "github.com/dmz006/datawatch/internal/autonomous/statusmodel"
	"github.com/dmz006/datawatch/internal/planrecords"
	"github.com/dmz006/datawatch/internal/session"
)

const (
	autonomousDir  = ".."
	sessionDir     = "../../session"
	planrecordsDir = "../../planrecords"
)

// ---- reading constants from the source ------------------------------------

// srcConst is one package-level string constant read from the source.
type srcConst struct {
	name, typ, value, file string
	// block numbers the const declaration the constant sits in.
	block int
}

// parseConsts reads every package-level string constant of the non-test files
// in dir. A constant of a named type that it cannot resolve fails the test, so
// that no new constant slips past unread.
func parseConsts(t *testing.T, dir string) []srcConst {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files in %s (%v)", dir, err)
	}
	type raw struct {
		name, typ, file string
		block           int
		expr            ast.Expr
	}
	var all []raw
	fset := token.NewFileSet()
	block := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			block++
			lastType := ""
			for _, s := range g.Specs {
				v := s.(*ast.ValueSpec)
				typ := ""
				if id, ok := v.Type.(*ast.Ident); ok {
					typ = id.Name
				}
				if len(v.Values) == 0 {
					// A repeated spec (iota style) carries no value of its
					// own; keep its type so a typed one is refused below.
					typ = lastType
				} else {
					lastType = typ
				}
				for i, n := range v.Names {
					r := raw{name: n.Name, typ: typ, file: filepath.Base(path), block: block}
					if i < len(v.Values) {
						r.expr = v.Values[i]
					}
					all = append(all, r)
				}
			}
		}
	}
	byName := map[string]raw{}
	for _, r := range all {
		byName[r.name] = r
	}
	var resolve func(r raw, depth int) (typ, val string, ok bool)
	resolve = func(r raw, depth int) (string, string, bool) {
		if depth > 8 {
			return r.typ, "", false
		}
		switch e := r.expr.(type) {
		case *ast.BasicLit:
			if e.Kind != token.STRING {
				return r.typ, "", false
			}
			s, err := strconv.Unquote(e.Value)
			return r.typ, s, err == nil
		case *ast.Ident:
			if to, found := byName[e.Name]; found {
				typ, val, ok := resolve(to, depth+1)
				if r.typ != "" {
					typ = r.typ
				}
				return typ, val, ok
			}
		case *ast.CallExpr:
			if id, isIdent := e.Fun.(*ast.Ident); isIdent && len(e.Args) == 1 {
				_, val, ok := resolve(raw{expr: e.Args[0]}, depth+1)
				return id.Name, val, ok
			}
		}
		return r.typ, "", false
	}
	watched := map[string]bool{"PRDStatus": true, "TaskStatus": true, "StoryStatus": true,
		"AutomationStatus": true, "MemberStatus": true, "WaitCause": true, "State": true,
		"LandingState": true, "PendingItemState": true}
	var out []srcConst
	for _, r := range all {
		typ, val, ok := resolve(r, 0)
		if !ok {
			if watched[typ] || hasWatchedPrefix(r.name) {
				t.Fatalf("%s/%s: constant %s (type %q) has a value this test cannot read", dir, r.file, r.name, typ)
			}
			continue
		}
		out = append(out, srcConst{name: r.name, typ: typ, value: val, file: r.file, block: r.block})
	}
	return out
}

var watchedPrefixes = []string{"LaneFillReason", "LaneOcc", "StallBlocker", "CursorStatus", "BudgetAction", "Outcome"}

func hasWatchedPrefix(name string) bool {
	return slices.ContainsFunc(watchedPrefixes, func(p string) bool { return strings.HasPrefix(name, p) })
}

func ofType(t *testing.T, consts []srcConst, typ string) []srcConst {
	t.Helper()
	var out []srcConst
	for _, c := range consts {
		if c.typ == typ {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		t.Fatalf("no constants of type %s found", typ)
	}
	return out
}

// codeList returns the constants named with prefix, plus every other constant
// that shares a const block with one of them in file.
func codeList(t *testing.T, consts []srcConst, file, prefix string) []srcConst {
	t.Helper()
	blocks := map[int]bool{}
	for _, c := range consts {
		if c.file == file && strings.HasPrefix(c.name, prefix) {
			blocks[c.block] = true
		}
	}
	if len(blocks) == 0 {
		t.Fatalf("no %s* constants found in %s", prefix, file)
	}
	var out []srcConst
	for _, c := range consts {
		if blocks[c.block] || strings.HasPrefix(c.name, prefix) {
			out = append(out, c)
		}
	}
	return out
}

func byNames(t *testing.T, consts []srcConst, names ...string) []srcConst {
	t.Helper()
	var out []srcConst
	for _, n := range names {
		i := slices.IndexFunc(consts, func(c srcConst) bool { return c.name == n })
		if i < 0 {
			t.Fatalf("constant %s is not in the source", n)
		}
		out = append(out, consts[i])
	}
	return out
}

// undecidedFindingStates are the plan record states that only a finding takes.
// Their status rule is not decided, so the table has no entry for them.
var undecidedFindingStates = []string{"StateTriaged", "StateFixed", "StateWontfix", "StateDuplicate"}

// profileStates are the project profile states. A profile is not a status
// level, so the status table has no entry for them.
var profileStates = []string{"StateProposed", "StateApproved", "StateChanged"}

type sources struct {
	// engine maps a level to the engine status constants it must cover.
	engine map[sm.Level][]srcConst
	// causes maps a cause set to the constants it must cover.
	causes map[sm.CauseSet][]srcConst
	// waitByFile splits the wait causes by the file that declares them.
	waitByFile map[string][]srcConst
}

func readSources(t *testing.T) sources {
	t.Helper()
	auto := parseConsts(t, autonomousDir)
	sess := parseConsts(t, sessionDir)
	plans := parseConsts(t, planrecordsDir)

	excluded := byNames(t, plans, undecidedFindingStates...)
	excluded = append(excluded, byNames(t, plans, profileStates...)...)
	var planStates []srcConst
	for _, c := range ofType(t, plans, "State") {
		if !slices.Contains(excluded, c) {
			planStates = append(planStates, c)
		}
	}
	s := sources{
		engine: map[sm.Level][]srcConst{
			sm.LevelAutomaton:  ofType(t, auto, "PRDStatus"),
			sm.LevelTask:       ofType(t, auto, "TaskStatus"),
			sm.LevelStory:      ofType(t, auto, "StoryStatus"),
			sm.LevelAutomation: ofType(t, auto, "AutomationStatus"),
			sm.LevelMember:     ofType(t, auto, "MemberStatus"),
			sm.LevelSession:    ofType(t, sess, "State"),
			sm.LevelPlan:       planStates,
		},
		causes: map[sm.CauseSet][]srcConst{
			sm.CauseWait:         ofType(t, auto, "WaitCause"),
			sm.CauseLaneFill:     codeList(t, auto, "lane_fill_eligibility.go", "LaneFillReason"),
			sm.CauseLaneOccupant: codeList(t, auto, "lane_fill_idle_occupant.go", "LaneOcc"),
			sm.CauseStall:        codeList(t, auto, "priority_stall.go", "StallBlocker"),
			// The untyped wait constants listed as "status or wait" in the
			// task's other-wait-constants.md.
			sm.CauseCursor:       codeList(t, auto, "models.go", "CursorStatus"),
			sm.CauseBudgetAction: codeList(t, auto, "automation.go", "BudgetAction"),
			sm.CauseVerify:       byNames(t, auto, "VerifyStateWaitingForVerifier"),
			sm.CauseMerge:        byNames(t, auto, "MergeStateHeld", "TriageStatusMergeBlocked"),
			sm.CauseLanding:      ofType(t, auto, "LandingState"),
			sm.CauseOutcome:      codeList(t, auto, "closed_outcome.go", "Outcome"),
			sm.CausePendingItem:  ofType(t, auto, "PendingItemState"),
			// A running member mirrors an Automaton or a nested Automation,
			// whatever its status.
			sm.CauseMemberAutomaton:  ofType(t, auto, "PRDStatus"),
			sm.CauseMemberAutomation: ofType(t, auto, "AutomationStatus"),
		},
		waitByFile: map[string][]srcConst{},
	}
	for _, c := range s.causes[sm.CauseWait] {
		s.waitByFile[c.file] = append(s.waitByFile[c.file], c)
	}
	return s
}

func has(entries []sm.Entry, match func(sm.Entry) bool) bool {
	return slices.ContainsFunc(entries, match)
}

func where(entries []sm.Entry, match func(sm.Entry) bool) []sm.Entry {
	var out []sm.Entry
	for _, e := range entries {
		if match(e) {
			out = append(out, e)
		}
	}
	return out
}

// one returns the single row for a level, engine value and cause.
func one(t *testing.T, level sm.Level, engine string, cause sm.Cause) sm.Entry {
	t.Helper()
	got := where(sm.Table(), func(e sm.Entry) bool {
		return e.Level == level && e.Engine == engine && e.Cause == cause
	})
	if len(got) != 1 {
		t.Fatalf("%s %q cause %+v: %d rows, want 1", level, engine, cause, len(got))
	}
	return got[0]
}

// ---- coverage -------------------------------------------------------------

// unfinished are the task statuses an executor can be in while it waits out a
// retry: the wait leaves the status as it was.
var unfinished = []autonomous.TaskStatus{autonomous.TaskPending, autonomous.TaskQueued, autonomous.TaskInProgress,
	autonomous.TaskRunningTests, autonomous.TaskVerifying, autonomous.TaskWaitingCapacity}

// textCauseStatuses says which task statuses carry each WaitCause declared in
// wait_reason_text.go.
var textCauseStatuses = map[autonomous.WaitCause][]autonomous.TaskStatus{
	autonomous.WaitCauseNoCandidateNode:   {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseOperatorPause:     {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseAutomationBudget:  {autonomous.TaskWaitingCapacity},
	autonomous.WaitCausePlacementApproval: {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseNoNodeLeased:      {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseModelLoad:         {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseSlotReserved:      {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseAdoptionPending:   {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseGPUBusy:           {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseSharedNode:        {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseSessionCap:        {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseWorkspaceLock:     {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseDaemonDraining:    {autonomous.TaskWaitingCapacity},
	autonomous.WaitCauseAttemptBackoff:    unfinished,
	autonomous.WaitCauseInfraRetry:        unfinished,
	autonomous.WaitCauseClaudeRetryLimit:  {autonomous.TaskWaitingDecision},
	autonomous.WaitCauseTaskMerge: {autonomous.TaskPending, autonomous.TaskQueued, autonomous.TaskWaitingCapacity,
		autonomous.TaskWaitingDecision},
}

func TestEveryEngineValueAndWaitCauseHasACode(t *testing.T) {
	src := readSources(t)
	table := sm.Table()
	var missing []string

	// Every engine value has a row for the value alone.
	for level, consts := range src.engine {
		for _, c := range consts {
			if !has(table, func(e sm.Entry) bool {
				return e.Level == level && e.Engine == c.value && e.Cause == (sm.Cause{}) && e.Code != ""
			}) {
				missing = append(missing, fmt.Sprintf("level %s: engine value %q (%s) has no code", level, c.value, c.name))
			}
		}
	}
	for set, consts := range src.causes {
		for _, c := range consts {
			if !has(table, func(e sm.Entry) bool { return e.Cause == (sm.Cause{Set: set, Value: c.value}) && e.Code != "" }) {
				missing = append(missing, fmt.Sprintf("cause set %s: %q (%s) has no code", set, c.value, c.name))
			}
		}
	}
	// waiting_capacity is worded from its cause, and a queued task from its
	// queue cause: each needs its own row on the task.
	fileStatuses := map[string][]autonomous.TaskStatus{
		"wait_reason.go":     {autonomous.TaskWaitingCapacity},
		"task_visibility.go": {autonomous.TaskPending, autonomous.TaskQueued},
	}
	for file, consts := range src.waitByFile {
		for _, c := range consts {
			engines, known := fileStatuses[file]
			if file == "wait_reason_text.go" {
				engines, known = textCauseStatuses[autonomous.WaitCause(c.value)]
			}
			if !known {
				missing = append(missing, fmt.Sprintf("WaitCause %s in %s: this test does not know which task status it words", c.name, file))
				continue
			}
			for _, status := range engines {
				engine := string(status)
				if !has(table, func(e sm.Entry) bool {
					return e.Level == sm.LevelTask && e.Engine == engine && e.Cause == (sm.Cause{Set: sm.CauseWait, Value: c.value})
				}) {
					missing = append(missing, fmt.Sprintf("task %s with wait cause %q (%s) has no code", engine, c.value, c.name))
				}
			}
		}
	}
	// A running member has a row for every status of what it mirrors.
	for _, set := range []sm.CauseSet{sm.CauseMemberAutomaton, sm.CauseMemberAutomation} {
		for _, c := range src.causes[set] {
			if !has(table, func(e sm.Entry) bool {
				return e.Level == sm.LevelMember && e.Engine == string(autonomous.MemberRunning) && e.Cause == (sm.Cause{Set: set, Value: c.value})
			}) {
				missing = append(missing, fmt.Sprintf("member running over %s %q (%s) has no code", set, c.value, c.name))
			}
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Errorf("%d engine values or wait causes have no code:\n%s", len(missing), strings.Join(missing, "\n"))
	}
}

// Operator decision 2026-12-14: profile words are kept and get no status wording.
// The exemption must therefore never be able to hide a plan or backlog state.
func TestOnlyProfileStatesTakeNoStatusCode(t *testing.T) {
	plans := parseConsts(t, planrecordsDir)
	profile := byNames(t, plans, profileStates...)
	want := planrecords.States(planrecords.KindProjectProfile)
	var listed []planrecords.State
	for _, c := range profile {
		listed = append(listed, planrecords.State(c.value))
	}
	slices.Sort(listed)
	slices.Sort(want)
	if !slices.Equal(listed, want) {
		t.Fatalf("profile states %v, planrecords lists %v", listed, want)
	}
	for _, c := range profile {
		for _, k := range []planrecords.Kind{planrecords.KindPlan, planrecords.KindRegistryRow} {
			if planrecords.ValidState(k, planrecords.State(c.value)) {
				t.Errorf("%s %q is a valid state of %s: a status level would have no code", c.name, c.value, k)
			}
		}
	}
	if planrecords.ValidKind(planrecords.KindProjectProfile) {
		t.Error("the project profile is a valid record kind")
	}
}

// The parsed lists agree with the lists the packages themselves publish.
func TestParsedStatesCoverThePublishedLists(t *testing.T) {
	src := readSources(t)
	inSource := func(level sm.Level, v string) bool {
		return slices.ContainsFunc(src.engine[level], func(c srcConst) bool { return c.value == v })
	}
	for _, s := range session.KnownStates() {
		if !inSource(sm.LevelSession, string(s)) {
			t.Errorf("session.KnownStates has %q, not read from the source", s)
		}
	}
	for _, s := range planrecords.States(planrecords.KindPlan) {
		if !inSource(sm.LevelPlan, string(s)) {
			t.Errorf("planrecords.States(plan) has %q, not read from the source or excluded as a finding state", s)
		}
	}
	for _, c := range src.engine[sm.LevelAutomaton] {
		if got := string(autonomous.NormalizePRDStatus(autonomous.PRDStatus(c.value))); got != c.value {
			t.Errorf("constant %s %q normalizes to %q: the table must hold normalized values", c.name, c.value, got)
		}
	}
}

// ---- shape ------------------------------------------------------------------

func TestLevelsAreExactlyTheEight(t *testing.T) {
	var got []string
	for _, c := range ofType(t, parseConsts(t, "."), "Level") {
		got = append(got, c.value)
	}
	sort.Strings(got)
	want := []string{"automation", "automaton", "member", "plan", "project", "session", "story", "task"}
	if !slices.Equal(got, want) {
		t.Fatalf("levels = %v, want %v", got, want)
	}
}

var (
	codeShape   = regexp.MustCompile(`^[a-z]+(_[a-z]+)*$`)
	placeholder = regexp.MustCompile(`\{[^}]*\}`)
)

func TestEveryEntryIsWellFormed(t *testing.T) {
	src := readSources(t)
	facts := map[string]bool{}
	for _, c := range parseConsts(t, ".") {
		if strings.HasPrefix(c.name, "Fact") {
			facts[c.value] = true
		}
	}
	filled := []string{"{activity}", "{last}", "{next}", "{reason}", "{way_out}", "{who}", "{delivered}", "{what}"}
	meaning := map[string]sm.Entry{}
	sourceKey := map[string]string{}
	for _, e := range sm.Table() {
		at := fmt.Sprintf("%s %q %+v -> %s", e.Level, e.Engine, e.Cause, e.Code)
		if !codeShape.MatchString(e.Code) {
			t.Errorf("%s: code is not lower_snake", at)
		}
		if e.WordingKey != "status."+string(e.Level)+"."+e.Code {
			t.Errorf("%s: wording key %q", at, e.WordingKey)
		}
		consts, known := src.engine[e.Level]
		if !known {
			t.Errorf("%s: level has no engine values and takes no entry", at)
		}
		if e.Engine != sm.NoEngineValue && !slices.ContainsFunc(consts, func(c srcConst) bool { return c.value == e.Engine }) {
			t.Errorf("%s: %q is not an engine value of this level", at, e.Engine)
		}
		if e.Engine == sm.NoEngineValue && e.Cause.Set != sm.CauseFact {
			t.Errorf("%s: a row with no engine value must name the fact it comes from", at)
		}
		switch e.Cause.Set {
		case "":
			if e.Cause.Value != "" {
				t.Errorf("%s: cause value with no set", at)
			}
		case sm.CauseFact:
			if !facts[e.Cause.Value] {
				t.Errorf("%s: unknown fact", at)
			}
		default:
			if !slices.ContainsFunc(src.causes[e.Cause.Set], func(c srcConst) bool { return c.value == e.Cause.Value }) {
				t.Errorf("%s: cause is not a constant of set %s", at, e.Cause.Set)
			}
		}
		// One source has one code.
		k := fmt.Sprintf("%s|%s|%s|%s", e.Level, e.Engine, e.Cause.Set, e.Cause.Value)
		if prev, dup := sourceKey[k]; dup {
			t.Errorf("%s: this source already has code %s", at, prev)
		}
		sourceKey[k] = e.Code
		// Within a level one code means one thing.
		ck := string(e.Level) + "|" + e.Code
		if first, seen := meaning[ck]; seen && (first.Kind != e.Kind || first.Text != e.Text) {
			t.Errorf("%s: code means two things: %s %q and %s %q", at, first.Kind, first.Text, e.Kind, e.Text)
		} else if !seen {
			meaning[ck] = e
		}
		for _, p := range placeholder.FindAllString(e.Text, -1) {
			if !slices.Contains(filled, p) {
				t.Errorf("%s: unknown placeholder %s", at, p)
			}
		}
		if problem := textShape(e); problem != "" {
			t.Errorf("%s: %s: %q", at, problem, e.Text)
		}
	}
}

// textShape checks that the text reads the way its kind says.
func textShape(e sm.Entry) string {
	starts := func(prefixes ...string) bool {
		return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(e.Text, p) })
	}
	switch e.Kind {
	case sm.KindDoing:
		if e.Text == "" || strings.Contains(e.Text, "awaiting") {
			return "a doing text names the activity"
		}
	case sm.KindWaiting:
		if done, next, ok := strings.Cut(e.Text, ", awaiting "); !ok || done == "" || next == "" {
			return `a waiting text reads "<just did>, awaiting <next>"`
		}
	case sm.KindStopped:
		if !starts("Held: ", "Blocked: ", "Failed: ", "Paused: ", "Cannot tell: ") {
			return "a stopped text starts Held, Blocked, Failed, Paused or Cannot tell"
		}
		if !starts("Cannot tell: ") && !strings.Contains(e.Text, "; way out: ") {
			return "a stopped text names the way out"
		}
	case sm.KindEnded:
		switch {
		case starts("Completed: ") && e.Level != sm.LevelSession:
		case e.Text == "Cancelled", e.Text == "Rejected", e.Text == "Closed before proof was required":
		case e.Level == sm.LevelAutomaton && e.Text == "Superseded: {reason}":
		case (e.Level == sm.LevelAutomaton || e.Level == sm.LevelMember) && e.Text == "Dropped: {reason}":
		case e.Level == sm.LevelSession && (e.Text == "Session ended" || e.Text == "Stopped by {who}"):
		case e.Level == sm.LevelMember && e.Text == "Skipped by {who}":
		default:
			return "not an ended wording"
		}
	default:
		return fmt.Sprintf("unknown kind %q", e.Kind)
	}
	return ""
}

// ---- rule 7 -----------------------------------------------------------------

// sharedCodeException is a code that may come from more than one engine value.
// An empty level means any level; nil engines means any engine values.
type sharedCodeException struct {
	why     string
	level   sm.Level
	code    string
	engines []string
}

// rule7Exceptions is the whole list of allowed shared codes.
var rule7Exceptions = []sharedCodeException{
	{why: "the Automaton value active is a legacy alias of running", level: sm.LevelAutomaton, code: "running",
		engines: []string{string(autonomous.PRDActive), string(autonomous.PRDRunning)}},
	{why: "closed before proof was required may have several sources", code: "closed_before_proof"},
	{why: "cannot tell may have several sources", code: "cannot_tell"},
}

// sharedCodeViolations lists every code that comes from two engine values at
// one level and is not allowed to.
func sharedCodeViolations(entries []sm.Entry) []string {
	engines := map[[2]string]map[string]bool{}
	for _, e := range entries {
		k := [2]string{string(e.Level), e.Code}
		if engines[k] == nil {
			engines[k] = map[string]bool{}
		}
		engines[k][e.Engine] = true
	}
	var out []string
	for k, set := range engines {
		if len(set) < 2 {
			continue
		}
		allowed := slices.ContainsFunc(rule7Exceptions, func(x sharedCodeException) bool {
			if x.code != k[1] || (x.level != "" && string(x.level) != k[0]) {
				return false
			}
			if x.engines == nil {
				return true
			}
			for engine := range set {
				if !slices.Contains(x.engines, engine) {
					return false
				}
			}
			return true
		})
		if !allowed {
			var names []string
			for engine := range set {
				names = append(names, engine)
			}
			sort.Strings(names)
			out = append(out, fmt.Sprintf("level %s code %s comes from %q", k[0], k[1], names))
		}
	}
	sort.Strings(out)
	return out
}

func TestNoCodeComesFromTwoEngineValues(t *testing.T) {
	table := sm.Table()
	if v := sharedCodeViolations(table); len(v) > 0 {
		t.Errorf("shared codes:\n%s", strings.Join(v, "\n"))
	}

	row := func(level sm.Level, code, engine string) sm.Entry {
		return sm.Entry{Level: level, Code: code, Engine: engine}
	}
	// Each exception is used by the table and is allowed.
	for _, x := range rule7Exceptions {
		used := map[sm.Level]map[string]bool{}
		for _, e := range table {
			if e.Code == x.code && (x.level == "" || e.Level == x.level) {
				if used[e.Level] == nil {
					used[e.Level] = map[string]bool{}
				}
				used[e.Level][e.Engine] = true
			}
		}
		shared := false
		for _, set := range used {
			shared = shared || len(set) > 1
		}
		if !shared {
			t.Errorf("exception %q: the table never gives %s two engine values", x.why, x.code)
		}
		level := x.level
		if level == "" {
			level = sm.LevelTask
		}
		engines := x.engines
		if engines == nil {
			engines = []string{"one", "two", "three"}
		}
		var rows []sm.Entry
		for _, engine := range engines {
			rows = append(rows, row(level, x.code, engine))
		}
		if v := sharedCodeViolations(rows); len(v) != 0 {
			t.Errorf("exception %q is refused: %v", x.why, v)
		}
	}
	// Anything else fails.
	refused := map[string][]sm.Entry{
		"another value joins the running code": append(sm.Table(),
			row(sm.LevelAutomaton, "running", string(autonomous.PRDPaused))),
		"the running exception is for the Automaton level only": {
			row(sm.LevelTask, "running", "active"), row(sm.LevelTask, "running", "running")},
		"active and running may share only the running code": {
			row(sm.LevelAutomaton, "doing_work", "active"), row(sm.LevelAutomaton, "doing_work", "running")},
		"any other shared code": append(sm.Table(),
			row(sm.LevelTask, "failed", string(autonomous.TaskBlocked))),
		"a state with no engine value joins an engine value": append(sm.Table(),
			row(sm.LevelTask, "failed", sm.NoEngineValue)),
	}
	for name, rows := range refused {
		if len(sharedCodeViolations(rows)) == 0 {
			t.Errorf("%s: not refused", name)
		}
	}
	// The same code at two levels is two codes, and several causes of one
	// engine value may share one.
	fine := []sm.Entry{row(sm.LevelTask, "failed", "failed"), row(sm.LevelStory, "failed", "other"),
		row(sm.LevelTask, "x", "a"), row(sm.LevelTask, "x", "a")}
	if v := sharedCodeViolations(fine); len(v) != 0 {
		t.Errorf("wrongly refused: %v", v)
	}
}

// ---- the owner's wording rules --------------------------------------------

// words splits a code or a text into lower-case words.
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r < 'a' || r > 'z' })
}

func TestOnlyNextInLineReadsReady(t *testing.T) {
	nextInLine := sm.Cause{Set: sm.CauseWait, Value: string(autonomous.WaitCauseNextInLine)}
	// Only a full pool and a busy node are a wait for capacity.
	capacityCauses := []sm.Cause{
		{Set: sm.CauseWait, Value: string(autonomous.WaitCausePoolFull)},
		{Set: sm.CauseWait, Value: string(autonomous.WaitCauseNodeBusy)},
	}
	seenNext, seenCapacity := 0, 0
	for _, e := range sm.Table() {
		said := append(words(e.Code), words(e.Text)...)
		ready := slices.Contains(said, "ready")
		if e.Cause == nextInLine {
			seenNext++
			if !ready || !strings.HasPrefix(e.Text, "Ready, ") {
				t.Errorf("%s %s: next in line must read plain Ready: %q", e.Level, e.Code, e.Text)
			}
		} else if ready {
			t.Errorf("%s %s (cause %+v) reads ready: %q", e.Level, e.Code, e.Cause, e.Text)
		}
		saysCapacity := slices.Contains(said, "capacity")
		if slices.Contains(capacityCauses, e.Cause) {
			seenCapacity++
			if !strings.Contains(e.Text, "awaiting capacity") {
				t.Errorf("%s %s: a full pool or busy node reads awaiting capacity: %q", e.Level, e.Code, e.Text)
			}
		} else if saysCapacity {
			t.Errorf("%s %s (cause %+v) reads capacity: %q", e.Level, e.Code, e.Cause, e.Text)
		}
	}
	if seenNext == 0 || seenCapacity == 0 {
		t.Errorf("next in line rows %d, capacity rows %d: both must exist", seenNext, seenCapacity)
	}
}

var claimsWork = regexp.MustCompile(`(?i)complet|deliver|done|finish|shipped|verified|accepted|succe|proved|proven`)

func TestNoSessionCodeClaimsWorkCompleted(t *testing.T) {
	rows := where(sm.Table(), func(e sm.Entry) bool { return e.Level == sm.LevelSession })
	if len(rows) == 0 {
		t.Fatal("the table has no session rows")
	}
	for _, e := range rows {
		if claimsWork.MatchString(e.Code) || claimsWork.MatchString(e.Text) {
			t.Errorf("session %q -> %s %q claims work was completed", e.Engine, e.Code, e.Text)
		}
	}
	if got := one(t, sm.LevelSession, string(session.StateKilled), sm.Cause{}); got.Text != "Stopped by {who}" {
		t.Errorf("a session ended by hand reads %q", got.Text)
	}
}

func TestOwnerWordingRules(t *testing.T) {
	fact := func(v string) sm.Cause { return sm.Cause{Set: sm.CauseFact, Value: v} }
	want := func(level sm.Level, engine string, cause sm.Cause, kind sm.Kind, text string) {
		t.Helper()
		if e := one(t, level, engine, cause); e.Kind != kind || e.Text != text {
			t.Errorf("%s %q %+v = %s %q, want %s %q", level, engine, cause, e.Kind, e.Text, kind, text)
		}
	}
	for _, level := range []sm.Level{sm.LevelAutomaton, sm.LevelStory, sm.LevelTask} {
		if level != sm.LevelAutomaton {
			want(level, sm.NoEngineValue, fact(sm.FactBuiltAwaitingProof), sm.KindWaiting, "Built, awaiting proof")
		}
		want(level, sm.NoEngineValue, fact(sm.FactUsedRedoneResult), sm.KindWaiting, "{last}, awaiting recheck")
	}
	want(sm.LevelAutomaton, string(autonomous.PRDBuiltAwaitingProof), sm.Cause{}, sm.KindWaiting, "Built, awaiting proof")
	for _, level := range []sm.Level{sm.LevelStory, sm.LevelTask} {
		want(level, "completed", fact(sm.FactCheckPassed), sm.KindWaiting, "Verified, awaiting {next}")
		// A completed value alone says no check ran.
		want(level, "completed", sm.Cause{}, sm.KindWaiting, "{last}, awaiting {next}")
		want(level, "pending", sm.Cause{}, sm.KindWaiting, "{last}, awaiting pickup")
	}
	want(sm.LevelAutomaton, "completed", sm.Cause{}, sm.KindEnded, "Completed: {delivered}")
	want(sm.LevelAutomaton, "cancelled", fact(sm.FactEndReasonDelivered), sm.KindEnded, "Cancelled")
	want(sm.LevelAutomaton, "archived", sm.Cause{}, sm.KindEnded, "Closed before proof was required")
	want(sm.LevelAutomaton, "completed", fact(sm.FactNoProof), sm.KindEnded, "Closed before proof was required")
	// There is no delivered status, and a sent message is never delivered
	// work.
	for _, e := range sm.Table() {
		if e.Code == "delivered" || strings.HasPrefix(e.Text, "Delivered") {
			t.Errorf("%s %s is a delivered status: %q", e.Level, e.Code, e.Text)
		}
	}
}
