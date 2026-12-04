// plan_coverage_findings.go — deterministic, no-LLM *structural* plan
// checking. Where plan_coverage.go verdicts how well a plan covers the
// spec's extractable requirements, this file checks the plan's internal
// shape: dependency resolution, acyclicity, file provenance, per-task
// verification (or an explicit B124 exemption), and naming hygiene.
// Everything here is pure string/path logic: no LLM call, no daemon, no
// state — the same PRD + stories always produce the same report.
//
// Rules (each violation is one typed StructuralFinding):
//
//  1. depends_on resolution — every story/task depends_on id must exist
//     in the plan and point to an *earlier or same-story* target;
//     unknown ids are dangling findings, later-story targets are
//     forward findings;
//
//  2. acyclicity — no depends_on cycle in the combined story+task
//     dependency graph (DFS over both node sets);
//
//  3. file provenance — every file-like path named in a story/task
//     (FilesGenerated entries and file-like tokens in titles/specs)
//     must either exist in the project tree (relative to
//     PRD.ProjectDir when set, else the current tree) or be produced by
//     a plan task at or before the referencing point (present in that
//     task's FilesGenerated); a story/task's own FilesGenerated list is
//     a *declared output*, i.e. the source of the "created by a task"
//     allowance — those entries are not treated as references, but
//     every FilesGenerated entry of a story that no task in the plan
//     generates is flagged.
//
//     Created-by-the-plan allowance (PlanStructureOptions.
//     SuppressCreatedFiles, opt-in per call — zero options keep the
//     historical report of every finding): a path the *plan itself
//     creates* — the referencing title/spec clause names it with an
//     un-negated creation intent, or it is listed in a story or task's
//     FilesPlanned — is not flagged when its parent directory exists
//     or is created by the plan. Findings withheld this way are counted once each in
//     PlanStructureReport.Suppressed (identity: kind, story, task,
//     detail — a path named twice in one task counts once). A path
//     that merely is referenced (no creation intent, not planned), or
//     that cannot be created (parent directory missing and created by
//     no task), still produces a finding.
//
//     File-token recognition is deliberately conservative so that prose
//     is not mistaken for paths:
//
//     a) a *bare* file name (no directory component, "executor.go")
//     is a path only if it ends in a known file extension (an
//     explicit allowlist — go, md, js, ts, tsx, jsx, json, yaml,
//     yml, sh, py, html, css, txt, toml, sql, mod, sum, proto,
//     svg, png, log, tf, mjs, cfg, conf, ini, xml) and it passes
//     when a file with that base name exists *anywhere* under the
//     project base dir (the tree is walked lazily, once per
//     CheckPlanStructure call; .git, node_modules, vendor and
//     .datawatch directories are skipped); dotted identifiers with
//     non-file finals ("GuardrailVerdict.Issues", "json.Unmarshal")
//     are therefore never candidates;
//     b) a *slash-separated* token ("task/story/PRD", "absent/null/
//     empty", "ollama/qwen3.8") is a path candidate only if its
//     last segment has an allowlisted extension, or its *first*
//     segment names an existing directory under the base dir —
//     slash-containing word lists that satisfy neither are prose
//     and ignored;
//     c) runtime artifacts (output.log, *.log, *.pid, *.tmp, *.out)
//     are ignored entirely if they are not present in the tree;
//     d) pure-numeric tokens and traversal-looking paths ("..") are
//     excluded, as before;
//
//  4. verification — every task must carry a VerificationScript OR an
//     explicit VerificationScriptReason (the B124 exemption: a task may
//     legitimately have no script, but it must say why);
//
//  5. naming — no task title or generated file name may embed a tracker
//     id (BL + digits, case-insensitive), per AGENT.md's naming rule;
//
//  6. failing — any finding of any kind fails the check (Pass == false);
//     the caller decides whether that means warn or block;
//
//  7. write task files — every task whose title starts with a write verb
//     (planWriteTaskVerbs) must declare the files it will change in
//     FilesPlanned; FilesGenerated is verification output and does not
//     satisfy the rule. The rule is waived for a read-only task (first
//     spec line starts with planReadOnlyMarker or the read_only flag is
//     set), a task declaring a report_path instead, a smoke or final_gate
//     task, and a task whose title holds a planGateTitlePhrases phrase;
//
//  8. report path on a writer — report_path is only valid on a read-only
//     task (read_only flag set, or the spec's first line starts with
//     planReadOnlyMarker); a task with a non-empty report_path that is
//     not read-only is a finding;
//
//  9. read-only verifiability — a read_only task carries no changed
//     files to inspect: when it fails, that failure has to be provable
//     by its own check (verification_script) or by the report it writes
//     under .datawatch/reports/ (report_path — the only file a read-only
//     task may write). A read_only task with neither a verification
//     script nor a usable report path is a finding; no task kind is
//     exempt (a smoke or final_gate task is read-only work too).
package autonomous

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The typed kinds a StructuralFinding can carry. String constants so
// callers can pattern-match without duplicating the spellings.
const (
	// FindingDanglingDependsOn — a depends_on id that exists nowhere in
	// the plan.
	FindingDanglingDependsOn = "depends_on_dangling"
	// FindingForwardDependsOn — a depends_on target in a *later* story;
	// dependencies must point to an earlier or same-story target.
	FindingForwardDependsOn = "depends_on_forward"
	// FindingDependencyCycle — a cycle in the combined story+task
	// dependency graph; Detail is the cycle path (e.g. "a -> b -> a").
	FindingDependencyCycle = "dependency_cycle"
	// FindingUnresolvedFile — a named file-like path that exists neither
	// in the project tree nor in any producing task's FilesGenerated.
	FindingUnresolvedFile = "unresolved_file"
	// FindingMissingVerification — a task with neither
	// VerificationScript nor VerificationScriptReason (no B124
	// exemption stated).
	FindingMissingVerification = "missing_verification"
	// FindingTrackerIDInName — a task title or generated file name that
	// embeds a tracker id (bl + digits, case-insensitive).
	FindingTrackerIDInName = "tracker_id_in_name"
	// FindingWriteTaskWithoutFiles — a task whose title starts with a
	// write verb (planWriteTaskVerbs) but whose FilesPlanned list is
	// empty, and which is not read-only, smoke, final_gate or a gate
	// or check task by title.
	FindingWriteTaskWithoutFiles = "write_task_without_files"
	// FindingReportPathOnWriterTask — a task with a non-empty report_path
	// that is not read-only (read_only flag or spec READ-ONLY marker);
	// report_path is only valid on a read_only task.
	FindingReportPathOnWriterTask = "report_path_on_writer_task"
	// FindingReadOnlyUnverifiable — a read-only task (read_only flag or
	// spec READ-ONLY: marker) that declares neither a verification script
	// nor a usable report path under .datawatch/reports/; with neither,
	// its failure produces nothing to inspect. No task kind is exempt.
	FindingReadOnlyUnverifiable = "readonly_unverifiable"
	// FindingUnexecutableVerification — a task whose non-empty
	// VerificationScript is not a runnable file in the project: a command
	// string, or a path that fails CheckVerifierPrestart. A script the same
	// task lists in FilesGenerated is accepted.
	FindingUnexecutableVerification = "unexecutable_verification"
)

// StructuralFinding is one typed, deterministic finding in a decomposed
// plan. Kind is one of the Finding* constants; Detail is a stable,
// human-readable sentence (safe to diff and log, never LLM-generated).
// StoryID/TaskID identify the offending story/task when applicable
// (zero value when the finding is plan-level or story-level).
type StructuralFinding struct {
	Kind    string
	Detail  string
	StoryID string
	TaskID  string
}

// PlanStructureReport is the full result of CheckPlanStructure.
// Findings is the typed, deduplicated, plan-ordered finding list; Pass
// mirrors len(Findings) == 0 — per rule 6, a finding of *any* kind
// fails the check, and the caller decides whether that means warn or
// block.
type PlanStructureReport struct {
	Findings []StructuralFinding
	Pass     bool

	// Suppressed — the count of rule 3 findings withheld by the
	// created-file allowance (PlanStructureOptions.SuppressCreatedFiles):
	// paths the plan itself names or plans to create, with a creatable
	// parent, counted once per distinct finding (kind, story, task,
	// detail). Always 0 when the option is off.
	Suppressed int

	// Advisory — rule findings from plan_rules_findings.go. They never
	// affect Pass or Count and never block approval.
	Advisory []StructuralFinding
}

// PlanStructureOptions tunes CheckPlanStructureWithOptions.
type PlanStructureOptions struct {
	// SuppressCreatedFiles — when true, a rule 3 unresolved_file finding
	// is withheld when the referencing title/spec clause names the path
	// with an un-negated creation intent (see textCreatesFile), or the
	// path sits in a story or task's FilesPlanned (see plannedNewFile),
	// and the path's parent directory exists or is created by the plan
	// (see parentDirCreatable). Withheld findings are counted in
	// PlanStructureReport.Suppressed. A path that is only referenced, or
	// whose parent cannot be created, still produces a finding.
	SuppressCreatedFiles bool
}

// Count returns the number of structural findings in the report (0 for
// a nil report).
func (r *PlanStructureReport) Count() int {
	if r == nil {
		return 0
	}
	return len(r.Findings)
}

var (
	// planFileRefRe — a *candidate* file-like token in free text: either
	// a slash-separated potential path ("reports/daily.txt",
	// "pkg/util/helper.go") or a bare name carrying a dotted final
	// ("store.go", "README.md", "GuardrailVerdict.Issues"). This regex
	// is deliberately permissive — the policy decision is made in
	// fileLikeTokens / pathTokenCandidate against the file-extension
	// allowlist, so dotted Go identifiers and slash-separated word
	// lists are rejected there rather than by ad-hoc width limits here.
	// Pure-numeric finals ("v5.26.64") and single-letter finals ("e.g")
	// are filtered below as well.
	planFileRefRe = regexp.MustCompile(
		`(?:[A-Za-z0-9_+./-]+/)+[A-Za-z0-9_+.-]+|[A-Za-z0-9_][A-Za-z0-9_-]*\.[A-Za-z][A-Za-z0-9]+`)

	// allowedFileExts — the explicit extension allowlist a bare file
	// name (and a slash-separated token's final segment) must end in to
	// count as a file reference at all. Anything else — "Issues",
	// "Unmarshal", "qwen3.8", "8" — is prose, not a path.
	allowedFileExts = map[string]bool{
		"go": true, "md": true, "js": true, "ts": true, "tsx": true,
		"jsx": true, "json": true, "yaml": true, "yml": true, "sh": true,
		"py": true, "html": true, "css": true, "txt": true, "toml": true,
		"sql": true, "mod": true, "sum": true, "proto": true, "svg": true,
		"png": true, "log": true, "tf": true, "mjs": true, "cfg": true,
		"conf": true, "ini": true, "xml": true,
	}

	// runtimeFileExts — runtime artifact extensions (output.log,
	// *.pid, *.tmp, *.out-style scratch files) that are almost never
	// tracked in the repo: a token with one of these finals is a path
	// candidate but is ignored (no finding) whenever it is not present
	// in the tree.
	runtimeFileExts = map[string]bool{
		"log": true, "pid": true, "tmp": true, "out": true,
	}

	// skippedTreeDirs — directories excluded from the lazy base-name
	// walk that resolves bare file names anywhere under the base dir.
	skippedTreeDirs = map[string]bool{
		".git": true, "node_modules": true, "vendor": true, ".datawatch": true,
	}

	// trackerIDRefRe — a tracker id: BL followed by one or more digits,
	// case-insensitive ("BL124", "bl9"). Per the structural rule this
	// is a plain containment match on task titles and generated names.
	trackerIDRefRe = regexp.MustCompile(`(?i)bl[0-9]+`)

	// planWriteTaskVerbs — the leading title verbs that mark a task as
	// one that writes files. Rule 7 matches a task title's first word
	// against this list, case-insensitively.
	planWriteTaskVerbs = []string{
		"Write", "Add", "Update", "Create", "Fix", "Bump", "Implement",
		"Document", "Register", "Wire", "Make", "Move", "Replace",
		"Rename", "Extend", "Remove",
	}

	// planGateTitlePhrases — phrases that mark a task as a gate or check
	// task rather than a file-writing one. Rule 7 matches them as whole
	// words, case-insensitively, against the task TITLE only: doc tasks
	// often mention install or a test suite in passing in their spec, and
	// matching the body would hide real misses.
	planGateTitlePhrases = []string{
		"final gate", "stability gate", "suite run", "eval", "install",
		"investigation",
	}

	// planGateTitleRe is planGateTitlePhrases compiled as one whole-word,
	// case-insensitive alternation; spaces in a phrase match any run of
	// whitespace.
	planGateTitleRe = func() *regexp.Regexp {
		alts := make([]string, len(planGateTitlePhrases))
		for i, p := range planGateTitlePhrases {
			alts[i] = strings.Join(strings.Fields(regexp.QuoteMeta(p)), `\s+`)
		}
		return regexp.MustCompile(`(?i)\b(?:` + strings.Join(alts, "|") + `)\b`)
	}()
)

// planReadOnlyMarker — a task whose spec's first non-empty line begins
// with this marker (case-insensitively) is read-only and exempt from
// rule 7. The decompose prompt quotes this marker, so the two stay in
// step: change one, change the other.
const planReadOnlyMarker = `READ-ONLY:`

// specIsReadOnly reports whether the first non-empty line of spec,
// trimmed, begins with planReadOnlyMarker, ignoring case. Only the first
// non-empty line counts; the marker on a later line does not exempt.
func specIsReadOnly(spec string) bool {
	for _, line := range strings.Split(spec, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		return len(line) >= len(planReadOnlyMarker) &&
			strings.EqualFold(line[:len(planReadOnlyMarker)], planReadOnlyMarker)
	}
	return false
}

// titleIsGateTask reports whether title contains a planGateTitlePhrases
// phrase as whole words, ignoring case.
func titleIsGateTask(title string) bool {
	return planGateTitleRe.MatchString(title)
}

// titleStartsWithWriteVerb reports whether the first word of title
// (after trimming) is one of planWriteTaskVerbs, ignoring case.
func titleStartsWithWriteVerb(title string) bool {
	_, ok := writeVerbOf(title)
	return ok
}

// writeVerbOf returns the planWriteTaskVerbs entry matching the first
// word of title, in its canonical spelling.
func writeVerbOf(title string) (string, bool) {
	fields := strings.Fields(title)
	if len(fields) == 0 {
		return "", false
	}
	for _, v := range planWriteTaskVerbs {
		if strings.EqualFold(fields[0], v) {
			return v, true
		}
	}
	return "", false
}

// CheckPlanStructure runs the structural rules above over the in-memory
// plan stories and returns the typed finding list with the zero options
// — every finding reported, none suppressed. It is
// deterministic: the same arguments always yield the same report.
// prd may be nil, in which case the project tree is the current
// directory. The only I/O is read-only os.Stat of candidate file
// paths.
func CheckPlanStructure(prd *PRD, stories []Story) *PlanStructureReport {
	return CheckPlanStructureWithOptions(prd, stories, PlanStructureOptions{})
}

// CheckPlanStructureWithOptions runs the same structural rules with the
// created-file allowance from opts applied to rule 3. The
// zero options (via CheckPlanStructure) report every finding, exactly
// as before; opts.SuppressCreatedFiles withholds the findings the plan
// self-satisfies and counts them in report.Suppressed.
func CheckPlanStructureWithOptions(prd *PRD, stories []Story, opts PlanStructureOptions) *PlanStructureReport {
	report := &PlanStructureReport{Findings: []StructuralFinding{}}
	// suppressedSeen dedupes the Suppressed count by the same identity
	// add() dedupes findings by (kind, story, task, detail), so a path
	// named twice in one task counts once.
	suppressedSeen := make(map[string]bool)
	add := func(f StructuralFinding) {
		for _, x := range report.Findings {
			if x.Kind == f.Kind && x.StoryID == f.StoryID &&
				x.TaskID == f.TaskID && x.Detail == f.Detail {
				return // already reported — keep findings deduplicated
			}
		}
		report.Findings = append(report.Findings, f)
	}
	defer func() { report.Pass = len(report.Findings) == 0 }()

	// Plan-order indexes used by rules 1, 2 and 3.
	storyIdx := make(map[string]int, len(stories))
	taskSlot := make(map[string]taskSlotT) // taskID -> (story, task) slot
	for si, s := range stories {
		storyIdx[s.ID] = si
		for ti := range s.Tasks {
			taskSlot[s.Tasks[ti].ID] = taskSlotT{si: si, ti: ti}
		}
	}

	// --- Rule 1: depends_on resolution + ordering. ---
	for si, s := range stories {
		for _, d := range s.DependsOn {
			tj, ok := storyIdx[d]
			if !ok {
				add(StructuralFinding{
					Kind:    FindingDanglingDependsOn,
					StoryID: s.ID,
					Detail:  "story " + s.ID + " depends_on references unknown story id " + strconv.Quote(d),
				})
				continue
			}
			if tj > si {
				add(StructuralFinding{
					Kind:    FindingForwardDependsOn,
					StoryID: s.ID,
					Detail: "story " + s.ID + " depends_on points to later story " +
						stories[tj].ID + " (" + strconv.Quote(d) +
						"); dependencies must point to an earlier or same-story target",
				})
			}
		}
		for _, t := range s.Tasks {
			for _, d := range t.DependsOn {
				pos, ok := taskSlot[d]
				if !ok {
					add(StructuralFinding{
						Kind:    FindingDanglingDependsOn,
						StoryID: s.ID,
						TaskID:  t.ID,
						Detail:  "task " + t.ID + " depends_on references unknown task id " + strconv.Quote(d),
					})
					continue
				}
				if pos.si > si {
					add(StructuralFinding{
						Kind:    FindingForwardDependsOn,
						StoryID: s.ID,
						TaskID:  t.ID,
						Detail: "task " + t.ID + " depends_on points to task " + d +
							" in later story " + stories[pos.si].ID +
							"; a task may only depend on an earlier or same-story task",
					})
				}
			}
		}
	}

	// --- Rule 2: cycles, over the combined story+task graph. ---
	edges := make(map[string][]string) // node -> in-plan successors
	nodeOrder := make([]string, 0, len(stories))
	for _, s := range stories {
		nodeOrder = append(nodeOrder, s.ID)
		for _, d := range s.DependsOn {
			if _, ok := storyIdx[d]; ok {
				edges[s.ID] = append(edges[s.ID], d)
			}
		}
	}
	for _, s := range stories {
		for _, t := range s.Tasks {
			nodeOrder = append(nodeOrder, t.ID)
			for _, d := range t.DependsOn {
				if _, ok := taskSlot[d]; ok {
					edges[t.ID] = append(edges[t.ID], d)
				}
			}
		}
	}
	// Classic three-color DFS; a back edge to a gray node closes a
	// cycle, recovered from the recursion stack.
	state := make(map[string]int, len(nodeOrder)) // 0 white, 1 gray, 2 black
	var stack []string
	cycleSeen := make(map[string]bool)
	var dfs func(node string)
	dfs = func(node string) {
		state[node] = 1
		stack = append(stack, node)
		for _, nx := range edges[node] {
			switch state[nx] {
			case 0:
				dfs(nx)
			case 1:
				i := 0
				for k, v := range stack {
					if v == nx {
						i = k
						break
					}
				}
				cycle := append(append([]string{}, stack[i:]...), nx)
				key := canonicalCycleKey(cycle)
				if !cycleSeen[key] {
					cycleSeen[key] = true
					add(StructuralFinding{
						Kind:   FindingDependencyCycle,
						Detail: "dependency cycle: " + strings.Join(cycle, " -> "),
					})
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[node] = 2
	}
	for _, node := range nodeOrder {
		if state[node] == 0 {
			dfs(node)
		}
	}

	// --- Rule 3: file provenance. ---
	baseDir := planStructureBaseDir(prd)
	existsInTree := func(p string) bool {
		if filepath.IsAbs(p) {
			_, err := os.Stat(p)
			return err == nil
		}
		_, err := os.Stat(filepath.Join(baseDir, p))
		return err == nil
	}
	// basenameInTree reports whether a file with base name name exists
	// anywhere under baseDir. The tree is walked lazily on first use
	// (once per CheckPlanStructure call) and the base-name set is
	// cached; .git, node_modules, vendor and .datawatch directories are
	// pruned from the walk.
	var baseNameSet map[string]bool
	var baseNameSetBuilt bool
	basenameInTree := func(name string) bool {
		if !baseNameSetBuilt {
			baseNameSetBuilt = true
			baseNameSet = make(map[string]bool)
			_ = filepath.WalkDir(baseDir, func(_ string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil // unreadable entries are simply skipped
				}
				if d.IsDir() {
					if skippedTreeDirs[d.Name()] {
						return filepath.SkipDir
					}
					return nil
				}
				baseNameSet[d.Name()] = true
				return nil
			})
		}
		return baseNameSet[name]
	}
	// generatesAtOrBefore reports whether p is declared as a generated
	// output at or before the (si, maxTI) point in plan order: the
	// referencing story's own FilesGenerated (a declared output of the
	// story, honored for both story-level and task-level references),
	// plus the FilesGenerated of the tasks at or before maxTI of the
	// referencing story and of every task of every earlier story.
	// maxTI == -1 covers the whole story (story-level references).
	// Entries match by exact path, and — when p is a bare file name with
	// no directory component — also by base name, so a spec naming
	// "helper.go" resolves against a task generating "pkg/helper.go".
	generatesAtOrBefore := func(si, maxTI int, p string) bool {
		bare := !strings.Contains(p, "/")
		matches := func(g string) bool {
			if g == p {
				return true
			}
			return bare && filepath.Base(g) == p
		}
		for i, s := range stories {
			if i > si {
				break
			}
			if i == si {
				for _, g := range s.FilesGenerated {
					if matches(g) {
						return true
					}
				}
			}
			last := len(s.Tasks)
			if i == si && maxTI >= 0 && maxTI < len(s.Tasks) {
				last = maxTI + 1
			}
			for j := 0; j < last; j++ {
				for _, g := range s.Tasks[j].FilesGenerated {
					if matches(g) {
						return true
					}
				}
			}
		}
		return false
	}
	// checkFileTokens flags any file-like path named in title/spec that
	// is neither in the tree nor produced by a task at or before the
	// point. ti == -1 marks a story-level reference. Tokens that are
	// prose rather than paths (no allowlisted extension, slash word
	// lists without a real directory head) are skipped entirely, and
	// bare names (no directories) pass when a file of the same base
	// name exists anywhere under the base dir. Runtime artifacts
	// (*.log, *.pid, *.tmp, *.out) are ignored when absent.
	checkFileTokens := func(where string, s *Story, si, ti int, texts ...string) {
		for _, p := range fileLikeTokens(strings.Join(texts, "\n")) {
			if !pathTokenCandidate(baseDir, p) {
				continue
			}
			if isRuntimeFile(p) {
				continue // absent runtime artifacts never count as misses
			}
			if existsInTree(p) || generatesAtOrBefore(si, ti, p) {
				continue
			}
			if !strings.Contains(p, "/") && basenameInTree(p) {
				continue // bare name resolving to a file somewhere in the tree
			}
			f := StructuralFinding{
				Kind:    FindingUnresolvedFile,
				StoryID: s.ID,
				TaskID:  taskIDAt(s, ti),
				Detail: where + " names file " + strconv.Quote(p) +
					" which exists neither in the project tree (" + baseDir +
					") nor in an earlier task's FilesGenerated",
			}
			// Created-file allowance: when the plan itself creates the
			// file (the referencing clause names it with un-negated
			// creation intent, or it is in a FilesPlanned list) and the
			// parent directory can be created, withhold the finding and
			// count it as suppressed instead.
			if opts.SuppressCreatedFiles &&
				(textCreatesFile(strings.Join(texts, "\n"), p) ||
					plannedNewFile(stories, p)) &&
				parentDirCreatable(baseDir, stories, p) {
				key := f.Kind + "\x00" + f.StoryID + "\x00" + f.TaskID + "\x00" + f.Detail
				if !suppressedSeen[key] {
					suppressedSeen[key] = true
					report.Suppressed++
				}
				continue
			}
			add(f)
		}
	}
	// Story FilesGenerated entries: they are declared outputs, so they
	// pass when produced by any task in the plan; if no task generates
	// the file (and it is not in the tree), flag it.
	for _, s := range stories {
		for _, g := range s.FilesGenerated {
			if existsInTree(g) || generatedByAnyTask(stories, g) {
				continue
			}
			add(StructuralFinding{
				Kind:    FindingUnresolvedFile,
				StoryID: s.ID,
				Detail: "story " + s.ID + " FilesGenerated entry " + strconv.Quote(g) +
					" is produced by no task in the plan and not in tree " + baseDir,
			})
		}
	}
	for si, s := range stories {
		checkFileTokens("story "+s.ID, &s, si, -1, s.Title, s.Description)
		for ti, t := range s.Tasks {
			if daemonRunsTask(t) {
				continue // daemon-mode template task: no per-task rule (daemon_mode_checks.go)
			}
			if t.DaemonAdded {
				continue
			}
			checkFileTokens("task "+t.ID, &s, si, ti, t.Title, t.Spec)
			// Task FilesGenerated entries are declared outputs by
			// construction (that list *is* the producer record);
			// references to them elsewhere satisfy rule 3 via
			// generatesAtOrBefore.
		}
	}

	// --- Rule 4: verification script OR explicit B124 reason. ---
	for _, s := range stories {
		for _, t := range s.Tasks {
			if daemonRunsTask(t) || t.DaemonAdded {
				continue
			}
			if t.VerificationScript == "" && t.VerificationScriptReason == "" {
				add(StructuralFinding{
					Kind:    FindingMissingVerification,
					StoryID: s.ID,
					TaskID:  t.ID,
					Detail: "task " + t.ID + " has neither verification_script nor " +
						"verification_script_reason; per B124 a task without a script must state an explicit exemption reason",
				})
			}
		}
	}

	// --- Rule 4b: a verification script must be an executable file. ---
	for _, s := range stories {
		for _, t := range s.Tasks {
			script := strings.TrimSpace(t.VerificationScript)
			if script == "" || daemonRunsTask(t) {
				continue
			}
			reason := ""
			if strings.ContainsAny(script, " \t\r\n") {
				reason = "verification script " + strconv.Quote(script) + " is a command string, not a script file"
			} else {
				generated := false
				for _, g := range t.FilesGenerated {
					if filepath.Clean(strings.TrimSpace(g)) == filepath.Clean(script) {
						generated = true
						break
					}
				}
				if generated {
					continue
				}
				if prd == nil || prd.ProjectDir == "" {
					continue // base directory unknown: a path cannot be checked
				}
				if res := CheckVerifierPrestart(baseDir, script); res.Outcome == PrestartProblem {
					reason = res.Reason
				}
			}
			if reason != "" {
				add(StructuralFinding{
					Kind:    FindingUnexecutableVerification,
					StoryID: s.ID,
					TaskID:  t.ID,
					Detail:  "task " + t.ID + " has an unexecutable verification script: " + reason,
				})
			}
		}
	}

	// --- Rule 5: no tracker ids in task titles / generated names. ---
	for _, s := range stories {
		if m := trackerIDRefRe.FindString(s.Title); m != "" {
			add(StructuralFinding{
				Kind:    FindingTrackerIDInName,
				StoryID: s.ID,
				Detail:  "story " + s.ID + " title " + strconv.Quote(s.Title) + " contains tracker id " + m + "; name by what it does, not by its tracker id (AGENT.md naming rule)",
			})
		}
		for _, t := range s.Tasks {
			if daemonRunsTask(t) {
				continue
			}
			names := append([]string{t.Title}, t.FilesGenerated...)
			names = append(names, s.FilesGenerated...) // story-level generated names
			for _, name := range names {
				if m := trackerIDRefRe.FindString(name); m != "" {
					add(StructuralFinding{
						Kind:    FindingTrackerIDInName,
						StoryID: s.ID,
						TaskID:  t.ID,
						Detail:  "task " + t.ID + " name " + strconv.Quote(name) + " contains tracker id " + m + "; name by what it does, not by its tracker id (AGENT.md naming rule)",
					})
				}
			}
		}
	}

	// --- Rule 7: a write-verb task must declare the files it changes. ---
	for _, s := range stories {
		for _, t := range s.Tasks {
			verb, ok := writeVerbOf(t.Title)
			if !ok || daemonRunsTask(t) || len(t.FilesPlanned) > 0 || specIsReadOnly(t.Spec) ||
				t.ReadOnly || t.ReportPath != "" ||
				t.Kind == TaskKindSmoke || t.Kind == TaskKindFinalGate ||
				titleIsGateTask(t.Title) {
				continue
			}
			add(StructuralFinding{
				Kind:    FindingWriteTaskWithoutFiles,
				StoryID: s.ID,
				TaskID:  t.ID,
				Detail: "task " + t.ID + " title " + strconv.Quote(t.Title) + " starts with write verb " + verb +
					" but declares no files; add the files it will change to its files list, declare a report_path under .datawatch/reports/, or make the first line of its spec READ-ONLY: <reason>",
			})
		}
	}

	// --- Rule 8: report_path is only valid on read-only tasks. ---
	for _, s := range stories {
		for _, t := range s.Tasks {
			if t.ReportPath == "" || t.ReadOnly || specIsReadOnly(t.Spec) || daemonRunsTask(t) {
				continue
			}
			add(StructuralFinding{
				Kind:    FindingReportPathOnWriterTask,
				StoryID: s.ID,
				TaskID:  t.ID,
				Detail: "task " + t.ID + " sets report_path " + strconv.Quote(t.ReportPath) +
					" but is not read-only; report_path is only valid on a read_only task (its report belongs under .datawatch/reports/)",
			})
		}
	}

	// --- Rule 9: a read-only task must be verifiable. ---
	// A read-only task (the read_only flag, or the READ-ONLY: marker
	// opening its spec) carries no changed files to inspect: when it
	// fails, the failure has to be provable by its own check
	// (verification_script) or by the report it writes under
	// .datawatch/reports/ (report_path — the only file a read-only task
	// may write). A read-only task with neither a verification script
	// nor a usable report path is unverifiable; no task kind is exempt.
	for _, s := range stories {
		for _, t := range s.Tasks {
			if (!t.ReadOnly && !specIsReadOnly(t.Spec)) || daemonRunsTask(t) {
				continue
			}
			if strings.TrimSpace(t.VerificationScript) != "" || taskHasUsableReportPath(t) {
				continue
			}
			add(StructuralFinding{
				Kind:    FindingReadOnlyUnverifiable,
				StoryID: s.ID,
				TaskID:  t.ID,
				Detail: "task " + t.ID + " (" + strconv.Quote(t.Title) +
					") is read-only and declares neither a verification script nor a report path; " +
					"either add a verification script, or write the report under .datawatch/reports/",
			})
		}
	}

	return report
}

// taskSlotT is a (story, task) slot in plan order, indexed by taskID in
// the CheckPlanStructure scope.
type taskSlotT struct{ si, ti int }

// taskIDAt resolves the referencing task's ID for a (story, ti) slot;
// ti == -1 means a story-level finding (no task).
func taskIDAt(s *Story, ti int) string {
	if s == nil || ti < 0 || ti >= len(s.Tasks) {
		return ""
	}
	return s.Tasks[ti].ID
}

// generatedByAnyTask reports whether some task in the plan lists p in
// its FilesGenerated.
func generatedByAnyTask(stories []Story, p string) bool {
	for _, s := range stories {
		for _, t := range s.Tasks {
			for _, g := range t.FilesGenerated {
				if g == p {
					return true
				}
			}
		}
	}
	return false
}

// planStructureBaseDir resolves the project tree root the file
// existence checks run against: PRD.ProjectDir when set (relative names
// resolved against the current directory), else the current tree.
func planStructureBaseDir(prd *PRD) string {
	if prd != nil && prd.ProjectDir != "" {
		if filepath.IsAbs(prd.ProjectDir) {
			return prd.ProjectDir
		}
		if abs, err := filepath.Abs(prd.ProjectDir); err == nil {
			return abs
		}
		return prd.ProjectDir
	}
	return "."
}

// fileLikeTokens returns the deduplicated, appearance-ordered file-like
// tokens in text (see planFileRefRe): slash-separated paths and bare
// names. A bare name must end in an allowlisted file extension to
// survive — dotted identifiers and version numbers do not. Pure-numeric
// tokens ("10.20.30") and traversal-looking paths are excluded. Slash
// tokens are kept here and adjudicated against the base directorium by
// pathTokenCandidate, since that rule needs the tree context.
func fileLikeTokens(text string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, tok := range planFileRefRe.FindAllString(text, -1) {
		if len(tok) < 4 || isPureNumeric(tok) || strings.Contains(tok, "..") {
			continue
		}
		if !strings.Contains(tok, "/") && !hasAllowedFileExt(tok) {
			continue
		}
		if seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	return out
}

// hasAllowedFileExt reports whether name ends in an extension from the
// explicit allowlist (case-insensitive). "store.go" / "README.MD" do;
// "GuardrailVerdict.Issues", "json.Unmarshal" and "qwen3.8" do not.
func hasAllowedFileExt(name string) bool {
	i := strings.LastIndex(name, ".")
	if i < 0 || i == len(name)-1 {
		return false
	}
	return allowedFileExts[strings.ToLower(name[i+1:])]
}

// isRuntimeFile reports whether name ends in a runtime-artifact
// extension (*.log, *.pid, *.tmp, *.out): such files are usually
// untracked, so an absent one must not surface as an unresolved-file
// miss — a present one still resolves exists normally.
func isRuntimeFile(name string) bool {
	i := strings.LastIndex(name, ".")
	if i < 0 || i == len(name)-1 {
		return false
	}
	return runtimeFileExts[strings.ToLower(name[i+1:])]
}

// pathTokenCandidate reports whether a bare or slash-separated token is
// a path reference at all against baseDir: a bare name (already
// allowlist-checked by fileLikeTokens) always is; a slash-separated
// token is one only if its last segment has an allowlisted extension,
// or its first segment names an existing directory under baseDir.
// Slash word lists like "absent/null/empty" or "task/story/PRD" meet
// neither bar and are prose, not paths.
func pathTokenCandidate(baseDir, p string) bool {
	if !strings.Contains(p, "/") {
		return true
	}
	last := p[strings.LastIndex(p, "/")+1:]
	if hasAllowedFileExt(last) {
		return true
	}
	first, _, _ := strings.Cut(p, "/")
	if first == "" {
		return false
	}
	fi, err := os.Stat(filepath.Join(baseDir, first))
	return err == nil && fi.IsDir()
}

// canonicalCycleKey is the dedup key for one discovered cycle: the
// least-lexicographic rotation of its node path (the repeated closing
// node stripped), so "a -> b -> a" and "b -> a -> b" share a key.
func canonicalCycleKey(cycle []string) string {
	nodes := cycle[:len(cycle)-1]
	if len(nodes) == 0 {
		nodes = []string{cycle[len(cycle)-1]}
	}
	best := 0
	for i := range nodes {
		if lessRotation(nodes, i, best) {
			best = i
		}
	}
	rot := make([]string, 0, len(nodes))
	rot = append(rot, nodes[best:]...)
	rot = append(rot, nodes[:best]...)
	return strings.Join(rot, "\x00")
}

// lessRotation reports whether the rotation of nodes starting at i is
// lexicographically smaller than the rotation starting at j.
func lessRotation(nodes []string, i, j int) bool {
	n := len(nodes)
	if i == j {
		return false
	}
	for k := 1; k <= n; k++ {
		a := nodes[(i+k-1)%n]
		b := nodes[(j+k-1)%n]
		if a != b {
			return a < b
		}
	}
	return false
}
