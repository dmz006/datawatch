package mergepipeline

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/deploy"
	"github.com/dmz006/datawatch/internal/genartifacts"
	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/ownership"
)

// Defaults for the Runner's project layout. They match the layout the merge
// helper script uses; a project with another layout sets the Runner fields.
const (
	DefaultMainBranch    = "main"
	DefaultChangelogFile = "CHANGELOG.md"
	DefaultScriptDir     = "scripts"
	// DefaultStepTimeout applies to a step that sets no timeout.
	DefaultStepTimeout = 10 * time.Minute
	notRunNote         = "not run: "
	unreleasedHeading  = "## [Unreleased]"
	checkVersionScript = "check-merge-version.sh"
	// maxMainMovedRedos bounds how many times a run starts over from the
	// rebase step after the push finds the remote's main moved.
	maxMainMovedRedos = 3
)

// ShipRunner does the steps that leave the machine or change what runs on it:
// tag, push, deploy and the post-ship hook. They only ever run through this
// interface, and only when the pipeline lists them; tests use a fake so no
// test reaches a real remote.
type ShipRunner interface {
	// Tag tags HEAD in dir.
	Tag(ctx context.Context, dir, tag, message string) error
	// Push pushes branch and tag to the project's remote.
	Push(ctx context.Context, dir, branch, tag string) error
	// Deploy runs the deploy sequence for the new build. The result says
	// whether it was done, skipped, deferred or failed.
	Deploy(ctx context.Context, dir string) (ShipResult, error)
	// Hook runs a post-ship (or other leaving-the-machine) command step.
	Hook(ctx context.Context, dir string, step Step) (string, error)
	// FileIssue files an issue in repo with title and body, through gh
	// with an argument list (never a shell string) and a --body-file from
	// a temporary file.
	FileIssue(ctx context.Context, dir, repo, title, body string) error
}

// MergeLocker keeps two merge runs from shipping into the same repository at
// once. *autonomous.MergeLocks is the production one.
type MergeLocker interface {
	// Acquire takes the lock for repo. It refuses, with an error and the
	// holder's status, when another run owns the repository.
	Acquire(repo string, h autonomous.MergeLockHolder) (autonomous.MergeLockStatus, error)
	// Release frees repo when runID holds it.
	Release(repo, runID string) error
}

// ShipStatus is how a ship action ended.
type ShipStatus string

// The ship statuses.
const (
	ShipDone     ShipStatus = "done"
	ShipSkipped  ShipStatus = "skipped"
	ShipDeferred ShipStatus = "deferred"
	ShipFailed   ShipStatus = "failed"
)

// ShipResult is what a ship action that can be skipped or deferred returns.
// Note is the plain-language account recorded on the step.
type ShipResult struct {
	Status ShipStatus
	Note   string
}

// RunRequest is one merge to run.
type RunRequest struct {
	// Title is the plain-language title of the release.
	Title string
	// Branches are merged in order.
	Branches    []string
	AutomatonID string
}

// RunResult is the outcome of a run.
type RunResult struct {
	Run autonomous.MergePipelineRun
	// Pushed says a push-release step really ran (not held or skipped).
	Pushed bool
}

// Runner runs a merge through the pipeline the Resolver picks for the
// project. With no project file and no record the pipeline is the built-in
// default, which reproduces the merge helper script step for step.
type Runner struct {
	// Dir is the project directory: the repository root.
	Dir     string
	Project string
	// Resolver picks the pipeline; nil uses the built-in default.
	Resolver *Resolver
	// Conflict wiring, handed to the Merger of each run.
	ConflictSettings func() ConflictSettings
	Model            ConflictModel
	Questions        QuestionRaiser
	// Counter counts applied model resolutions per project and Pending holds
	// proposals awaiting the operator's confirmation; both are handed to the
	// Merger of each run. Nil Counter means no count is kept, so a proposal
	// that needs confirmation is always asked about.
	Counter ConflictCounterStore
	Pending *ConfirmStore
	// Ship runs tag, push, deploy and hook steps. Nil means those steps fail
	// rather than run.
	Ship ShipRunner
	// Recorder receives the run after every step; nil records nothing.
	Recorder autonomous.MergeRunRecorder
	// Release gate wiring, set by the caller from the release approval
	// settings (config.MergePipelineConfig.EffectiveReleaseApproval). With
	// ReleaseApproval empty the gate is not wired and the run ships as
	// before.
	//
	// ReleaseSize is the size of this release: patch, minor, or major. The
	// caller sets it from the place the release-version step learns the
	// version (VersionFiles); empty means the size could not be read and the
	// effective approval resolves to ask rather than shipping.
	ReleaseSize string
	// ReleaseApproval is the effective approval mode for a release of this
	// size: auto, ask, or manual.
	ReleaseApproval string
	// ReleaseAnswers reads the operator's answer to the release question;
	// nil means no answer is readable and an ask-mode run holds until one
	// is.
	ReleaseAnswers ReleaseAnswerReader
	// Locks holds the repository lock for the length of a run; nil means no
	// lock is taken.
	Locks MergeLocker

	MainBranch string // default main
	// PostShip is the operator's autonomous.merge_pipeline.post_ship block.
	// When Enabled is set and the pipeline's push-release step succeeded, its
	// enabled hooks run after the pipeline's own steps, in list order, and
	// never change the run's result.
	PostShip PostShipSettings
	// PlanRecords receives the registry_row built-in's shipped row when
	// PostShip.WriteThrough is set; nil keeps the registry file path.
	PlanRecords RecordWriter
	// Notifier receives the notify built-in's message; nil makes that hook
	// fail rather than drop the notification.
	Notifier Notifier
	// Completer marks the Automaton Completed for the mark_completed
	// built-in; nil makes that hook fail rather than skip silently.
	Completer Completer
	// Selection is the daemon's merge selection rule. When set, a run merges
	// only what it selects, pinned to the exact commit selected.
	Selection Selection
	// Landing records the Automaton landed after a push, once the remote is
	// confirmed to contain the merge commit.
	Landing Landing
	// VersionFiles carry `var Version = "X.Y.Z"`; they come from the
	// operator's autonomous.merge_pipeline.version_files setting. None means
	// the release-version step fails rather than guess at a path.
	VersionFiles  []string
	ChangelogFile string // default CHANGELOG.md
	ReadmeFile    string // default README.md; read by validate-release-bump
	ScriptDir     string // relative to Dir; default scripts
	Now           func() time.Time
	// Hosts are the configured git.hosts entries and RemoteURL is the
	// project's remote. When RemoteURL resolves to one of Hosts, the steps
	// that file issues go through the git host facade. Empty means the
	// existing ShipRunner (gh) path.
	Hosts     []git.GitHostConfig
	RemoteURL string

	// Isolate builds the merge in a scratch worktree on a temporary branch.
	// The main branch and the merged branches of the project move only after
	// the remote is confirmed to hold the pushed commit, and a run that
	// fails or is held leaves them as they were. The daemon always sets it.
	Isolate bool
	// ScratchRoot is the folder scratch worktrees are made in; empty means
	// the system temporary folder.
	ScratchRoot string
	// Shadow makes a full run that changes and sends nothing: it implies
	// Isolate, and the push step records what it would send.
	Shadow bool
	// ReleaseFor reports the release facts of the run's Automaton. When it
	// is set and answers ok, its size and approval replace ReleaseSize and
	// ReleaseApproval.
	ReleaseFor func(automatonID string) (ReleaseFacts, bool)
	// StillAllowed is asked just before an isolated run pushes; an error
	// stops the push.
	StillAllowed func(ctx context.Context) error
	// BeforeDeploy runs just before the deploy step and returns once nothing
	// else may run; its done is called when the step ends. Nil means no wait.
	BeforeDeploy func(ctx context.Context) (done func(), err error)
}

// ReleaseFacts is the release one Automaton's merge makes.
type ReleaseFacts struct {
	// Size is patch, minor, major or none.
	Size string
	// Approval is the release approval mode for this release.
	Approval string
}

// configuredHost returns the configured git host the project's remote belongs
// to. ResolveProjectHost's built-in github.com and gitlab.com fallbacks do not
// count: only an entry in Hosts selects the facade, and the entry returned is
// the configured one, so its base_url and kind are the operator's.
func (r *Runner) configuredHost() (git.GitHostConfig, bool) {
	if len(r.Hosts) == 0 || strings.TrimSpace(r.RemoteURL) == "" {
		return git.GitHostConfig{}, false
	}
	resolved, ok := git.ResolveProjectHost(r.Hosts, r.RemoteURL)
	if !ok {
		return git.GitHostConfig{}, false
	}
	for _, h := range r.Hosts {
		if h.Name == resolved.Name {
			return h, true
		}
	}
	return git.GitHostConfig{}, false
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *Runner) mainBranch() string {
	if r.MainBranch != "" {
		return r.MainBranch
	}
	return DefaultMainBranch
}

func (r *Runner) versionFiles() []string { return r.VersionFiles }

var errNoVersionFiles = errors.New("no version files are configured (autonomous.merge_pipeline.version_files)")

func (r *Runner) changelog() string {
	if r.ChangelogFile != "" {
		return r.ChangelogFile
	}
	return DefaultChangelogFile
}

func (r *Runner) readme() string {
	if r.ReadmeFile != "" {
		return r.ReadmeFile
	}
	return defaultReadmeFile
}

func (r *Runner) scriptDir() string {
	d := r.ScriptDir
	if d == "" {
		d = DefaultScriptDir
	}
	return filepath.Join(r.Dir, d)
}

// runState is one run in progress.
type runState struct {
	// base is the run's context without its cancellation, for the reads made
	// where no context is passed: it keeps what that context carries.
	base   context.Context
	r      *Runner
	m      *Merger
	req    RunRequest
	source string
	run    autonomous.MergePipelineRun
	// pushReleaseOK is set when a step with Action ActionPushRelease
	// reported ok; the post-ship hooks run only when it is set.
	pushReleaseOK bool
	// failedSteps counts the steps that failed; a failed check never ships
	// in any mode.
	failedSteps int
	// gate and gateSet hold the release gate verdict, decided at most once,
	// before the first step that leaves the machine.
	gate    gateVerdict
	gateSet bool
	// baseHead is the local main head the current attempt starts from: the
	// head recorded when the lock was acquired, then the head each redo
	// brings local main up to.
	baseHead string
	// observedMain is main's head as the run last saw it. ownCommits holds
	// every commit this run added to main; foreignMain is set when main moved
	// in a way the run did not make (not a fast-forward of what it saw).
	observedMain string
	ownCommits   map[string]bool
	foreignMain  bool
	// tagMade is the local tag this run created, empty when it made none.
	tagMade string
	// redos counts the redos this run has made.
	redos int
	// nothingNew is set when the merge step found every branch already in
	// main. The release steps after it are then skipped: nothing new is
	// released.
	nothingNew bool
	// skipped is set by a step that ended as skipped or deferred.
	skipped bool
	// pushed is set once a push-release step really ran.
	pushed bool
	// pins holds each selected branch to the commit it must point at.
	pins map[string]string
	// iso is the scratch side of an isolated run; nil for an in-place run.
	iso *isolation
	// tagForPush is the tag the tag step left on the commit being released,
	// and tagLeftOut says the step was limited to other release sizes.
	tagForPush string
	tagLeftOut bool
	// pushedCommit is the commit an isolated run pushed.
	pushedCommit string
	// noRelease is set when the Automaton's release size is none: the work is
	// merged and pushed with no version, changelog or tag.
	noRelease bool
}

// releaseNone is the release size of work that makes no release.
const releaseNone = "none"

// noReleaseNote is the detail on a release step such a run skips.
const noReleaseNote = "this Automaton's work makes no release, so there is no version, changelog or tag"

// applyReleaseFacts takes the release size and approval from the run's
// Automaton. It works on a copy of the Runner, never the caller's.
func (s *runState) applyReleaseFacts() {
	if s.r.ReleaseFor == nil || s.req.AutomatonID == "" {
		return
	}
	facts, ok := s.r.ReleaseFor(s.req.AutomatonID)
	if !ok {
		return
	}
	inner := *s.r
	inner.ReleaseSize = facts.Size
	if inner.ReleaseApproval != "" && facts.Approval != "" {
		inner.ReleaseApproval = facts.Approval
	}
	s.r = &inner
	s.noRelease = facts.Size == releaseNone
}

// releaseSteps are the actions a run with nothing new to merge skips. They
// release, or leave the machine with, a version nobody asked for. The
// deploy step is not listed: it is a daemon restart, not a release.
var releaseSteps = map[string]bool{
	ActionSetReleaseVersion:    true,
	ActionInsertChangelog:      true,
	ActionSetReadmeReleaseLine: true,
	ActionCommitReleaseBump:    true,
	ActionTagRelease:           true,
	ActionValidateReleaseBump:  true,
	ActionPushRelease:          true,
}

// nothingNewNote is the detail recorded on a release step a run skipped.
const nothingNewNote = "nothing new was released: every branch was already merged into main"

func newRunID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("run-%d", time.Now().UnixNano())
	}
	return "run-" + hex.EncodeToString(b)
}

func (r *Runner) resolve() (Resolution, error) {
	if r.Resolver == nil {
		return Resolution{Definition: DefaultDefinition(), Source: SourceDefault, Reason: "no resolver configured; using the built-in pipeline"}, nil
	}
	return r.Resolver.Resolve(r.Project)
}

func (s *runState) record() {
	if s.r.Recorder != nil {
		s.r.Recorder.RecordMergeRun(s.run)
	}
}

// Run merges req.Branches through the resolved pipeline. A failing step stops
// the run unless its on_failure is continue. The returned error is non-nil
// when the run could not start or a step failed and stopped it; the result
// always carries the steps that ran.
func (r *Runner) Run(ctx context.Context, req RunRequest) (RunResult, error) {
	res, rerr := r.resolve()
	st := &runState{base: context.WithoutCancel(ctx), r: r, req: req, source: string(res.Source)}
	st.run = autonomous.MergePipelineRun{
		ID: newRunID(), Project: r.Project, Branches: append([]string{}, req.Branches...),
		Source: st.source, Reason: redact(res.Reason), Start: r.now(),
		Result: autonomous.MergeRunRunning, Steps: []autonomous.MergeStepRun{},
	}
	finish := func(result string, err error) (RunResult, error) {
		end := r.now()
		st.run.End, st.run.Result = &end, result
		st.record()
		return RunResult{Run: st.run, Pushed: st.pushed}, err
	}
	if rerr != nil {
		st.run.Reason = redact(rerr.Error())
		return finish(autonomous.MergeRunFailed, fmt.Errorf("no merge pipeline could be chosen: %w", rerr))
	}
	if strings.TrimSpace(req.Title) == "" {
		return finish(autonomous.MergeRunFailed, errors.New("the title must not be empty"))
	}
	if len(req.Branches) == 0 {
		return finish(autonomous.MergeRunFailed, errors.New("at least one branch is required"))
	}
	if err := readsAsOption("main branch name", r.mainBranch()); err != nil {
		return finish(autonomous.MergeRunFailed, err)
	}
	if r.Locks != nil {
		holder := autonomous.MergeLockHolder{RunID: st.run.ID, AutomatonID: req.AutomatonID, Branches: req.Branches}
		status, err := r.Locks.Acquire(r.Dir, holder)
		if err != nil {
			st.run.Reason = redact(lockRefusal(status, err))
			return finish(autonomous.MergeRunFailed, fmt.Errorf("merge refused: %w", err))
		}
		defer func() {
			if rerr := r.Locks.Release(r.Dir, st.run.ID); rerr != nil {
				log.Printf("[merge-pipeline] release the merge lock on %s: %v", r.Dir, rerr)
			}
		}()
	}
	if r.Isolate && !r.Shadow {
		// What an earlier run pushed is accounted for before anything is
		// selected.
		if err := st.reconcileBeforeRun(ctx); err != nil {
			st.run.Reason = redact(err.Error())
			return finish(autonomous.MergeRunFailed, err)
		}
	}
	if err := st.applySelection(ctx); err != nil {
		st.run.Reason = redact(err.Error())
		return finish(autonomous.MergeRunFailed, err)
	}
	st.run.AutomatonID = st.req.AutomatonID
	st.applyReleaseFacts()
	st.m = &Merger{
		Dir: r.Dir, Pipeline: res.Definition, Settings: r.ConflictSettings, Model: r.Model, Questions: r.Questions,
		VersionFiles: r.VersionFiles, Project: r.Project, Counter: r.Counter, Pending: r.Pending,
	}
	if r.Isolate || r.Shadow {
		st.run.Shadow = r.Shadow
		// The project's checkout must be on main and clean, so it can be
		// brought up to what was pushed.
		if err := st.preflight(ctx); err != nil {
			st.run.Reason = redact(err.Error())
			return finish(autonomous.MergeRunFailed, err)
		}
		defer st.closeIsolation(ctx)
		if err := st.openIsolation(ctx); err != nil {
			st.run.Reason = redact(err.Error())
			return finish(autonomous.MergeRunFailed, err)
		}
	}
	if err := st.startTracking(ctx); err != nil {
		st.run.Reason = redact(err.Error())
		return finish(autonomous.MergeRunFailed, err)
	}
	st.record()
	if !st.isolated() {
		if err := st.preflight(ctx); err != nil {
			st.run.Reason = redact(err.Error())
			return finish(autonomous.MergeRunFailed, err)
		}
	}

	steps := res.Definition.Steps
	restart := rebaseStepIndex(steps)
	failures := 0
	for i := 0; i < len(steps); {
		step := steps[i]
		skip := ""
		switch {
		case st.nothingNew && releaseSteps[step.Action]:
			skip = nothingNewNote
		case st.noRelease && releaseSteps[step.Action] && step.Action != ActionPushRelease:
			skip = noReleaseNote
		}
		if skip != "" {
			_, _, _ = st.recordStep(ctx, st.source, step, DefaultStepTimeout, func(context.Context) (string, string, error) {
				return autonomous.MergeStepSkipped, skip, nil
			})
			i++
			continue
		}
		ok, err := st.runStep(ctx, step)
		if oerr := st.observeMain(ctx); oerr != nil {
			st.run.Reason = redact(oerr.Error())
			return finish(autonomous.MergeRunFailed, oerr)
		}
		if ok {
			// A held or skipped push is not a release: no hook, no landing.
			if step.Action == ActionPushRelease && st.lastStepOK() {
				confirmed, moveFailed := true, false
				// What was pushed is recorded even if the caller gives up now.
				after := context.WithoutCancel(ctx)
				if st.isolated() {
					confirmed, moveFailed = st.promote(after)
					if moveFailed {
						failures++
					}
					if !confirmed && confirmsPush(st.r.Ship) {
						// Nothing is released on a push the remote does not
						// show; the journal keeps it until the remote says.
						err := errors.New("the push is not confirmed by the remote")
						st.run.Reason = redact(err.Error())
						return finish(autonomous.MergeRunFailed, err)
					}
				}
				// Post-ship hooks follow only a push that is confirmed.
				st.pushReleaseOK = true
				st.pushed = confirmed
				landed := st.recordLanding(after, step)
				if st.isolated() && confirmed && !moveFailed && landed {
					st.settleJournal(after)
				}
			}
			i++
			continue
		}
		if step.Action == ActionPushRelease && st.isolated() && st.reconcileFailedPush(context.WithoutCancel(ctx)) {
			// The push reported an error and arrived all the same: it is
			// recorded, and never made again.
			st.pushed = true
			st.run.Reason = redact("the push reported an error, but the remote holds the commit; it was recorded: " + err.Error())
			return finish(autonomous.MergeRunFailed, fmt.Errorf("step %s failed although the remote holds the commit: %w", step.Name, err))
		}
		if step.Action == ActionPushRelease && errors.Is(err, ErrMainMoved) {
			if st.redos >= maxMainMovedRedos {
				reason := fmt.Sprintf("main kept moving: the remote's main moved again after %d redos, so the run stopped", st.redos)
				st.run.Reason = redact(reason)
				return finish(autonomous.MergeRunFailed, fmt.Errorf("%s: %w", reason, err))
			}
			st.redos++
			if rerr := st.recordRedo(ctx, st.redos); rerr != nil {
				st.run.Reason = redact(rerr.Error())
				return finish(autonomous.MergeRunFailed, fmt.Errorf("redo %d of %d: %w", st.redos, maxMainMovedRedos, rerr))
			}
			i = restart
			continue
		}
		failures++
		st.failedSteps++
		// A makefile link out of the project stops the run whatever the step's
		// on_failure says; other failures follow on_failure.
		if step.EffectiveOnFailure() != OnFailureContinue || errors.Is(err, errMakefileLinksOut) {
			return finish(autonomous.MergeRunFailed, fmt.Errorf("step %s failed: %w", step.Name, err))
		}
		i++
	}
	// The run reached here, so it is ok or completed_with_failures: that is
	// when the configured post-ship hooks run. They record themselves as
	// steps but never change the result.
	st.runPostShipHooks(ctx)
	if failures > 0 {
		return finish(autonomous.MergeRunCompletedWithFailures, nil)
	}
	return finish(autonomous.MergeRunOK, nil)
}

// lockRefusal is the plain-language reason a run was refused its repository
// lock. When the refusal names a holder, the reason names its run and
// Automaton, so the record shows who is shipping.
func lockRefusal(holder autonomous.MergeLockStatus, err error) string {
	if errors.Is(err, autonomous.ErrMergeLockLeftovers) {
		return "another merge holds this repository: " + err.Error()
	}
	if holder.RunID != "" || holder.AutomatonID != "" {
		return fmt.Sprintf("another merge holds this repository: run %s (Automaton %s)", holder.RunID, holder.AutomatonID)
	}
	return "the merge lock could not be taken: " + err.Error()
}

// preflight requires the main branch checked out and a clean tree, as the
// merge helper script does before it touches anything.
func (s *runState) preflight(ctx context.Context) error {
	out, err := s.m.gitOK(ctx, s.r.Dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return err
	}
	if cur := strings.TrimSpace(out); cur != s.r.mainBranch() {
		return fmt.Errorf("current branch is %q; it must be %q to merge into it", cur, s.r.mainBranch())
	}
	out, err = s.m.gitOK(ctx, s.r.Dir, "status", "--porcelain")
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != "" {
		return errors.New("working tree is not clean; commit or stash your changes first")
	}
	return nil
}

// runStep runs one step, records it and reports whether it did not fail.
func (s *runState) runStep(ctx context.Context, step Step) (bool, error) {
	timeout := step.Timeout
	if timeout <= 0 {
		timeout = DefaultStepTimeout
	}
	result, detail, err := s.recordStep(ctx, s.source, step, timeout, func(c context.Context) (string, string, error) {
		return s.execute(c, step)
	})
	if result == autonomous.MergeStepFailed {
		log.Printf("[merge-pipeline] step %s failed: %s", step.Name, firstLine(detail))
		if err == nil {
			err = errors.New(firstLine(detail))
		}
		return false, err
	}
	return true, nil
}

// recordStep appends the step's running record, runs do under the timeout
// and finishes the record with the outcome. Pipeline steps and post-ship
// hook steps share this path.
func (s *runState) recordStep(ctx context.Context, source string, step Step, timeout time.Duration, do func(context.Context) (string, string, error)) (string, string, error) {
	rec := autonomous.MergeStepRun{
		Step: step.Name, Kind: string(step.Kind), Start: s.r.now(), Result: autonomous.MergeStepRunning,
		Source: source, OnFailure: string(step.EffectiveOnFailure()),
	}
	s.run.Steps = append(s.run.Steps, rec)
	idx := len(s.run.Steps) - 1
	s.record()

	hctx, cancel := context.WithTimeout(ctx, timeout)
	result, detail, err := do(hctx)
	cancel()

	end := s.r.now()
	rec.End, rec.Result, rec.Detail = &end, result, redact(detail)
	s.run.Steps[idx] = rec
	s.record()
	return result, rec.Detail, err
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// postShipStepSource is recorded on every post-ship hook step.
const postShipStepSource = "post_ship"

// Built-in post-ship hook names, matching the setting vocabulary in
// internal/config.
const (
	builtinRegistryRow   = "registry_row"
	builtinParityIssue   = "parity_issue"
	builtinTag           = "tag"
	builtinNotify        = "notify"
	builtinMarkCompleted = "mark_completed"
)

// registryRowRetiredNote is the step note of the retired registry_row
// built-in; the name stays valid so a stored hook list still loads.
const registryRowRetiredNote = "the registry_row built-in is retired: shipped work is recorded by release, so no registry row was written"

// runPostShipHooks runs the configured post-ship hooks when the block is on
// and the push-release step succeeded. Each enabled hook is one step run
// through the existing runStep path (kind post_ship_hook, source post_ship,
// on_failure continue): the hook's own on_failure is ignored, a hook failure
// is recorded on its step with its detail redacted, the run result keeps the
// value the pipeline's steps set it, and later hooks still run. Disabled
// hooks produce no step at all.
func (s *runState) runPostShipHooks(ctx context.Context) {
	cfg := s.r.PostShip
	if !cfg.Enabled || !s.pushReleaseOK || len(cfg.Hooks) == 0 {
		return
	}
	version, verr := s.releaseVersionOf()
	for _, hk := range cfg.Hooks {
		if !hk.Enabled {
			continue
		}
		step := Step{Name: hk.Name, Kind: KindPostShipHook, Command: hk.Command, OnFailure: OnFailureContinue}
		var do func(context.Context) (string, string, error)
		if hk.Builtin != "" {
			name := hk.Builtin
			do = func(c context.Context) (string, string, error) {
				if name == builtinRegistryRow {
					return autonomous.MergeStepSkipped, registryRowRetiredNote, nil
				}
				detail, err := s.builtinPostShipHook(c, name, version, verr, cfg)
				return hookOutcome(detail, err)
			}
		} else {
			do = func(c context.Context) (string, string, error) { return hookOutcome(s.hook(c, step)) }
		}
		_, _, _ = s.recordStep(ctx, postShipStepSource, step, DefaultStepTimeout, do)
	}
}

// hookOutcome turns a hook's (detail, err) into a step outcome: an error
// keeps the detail on the failed step.
func hookOutcome(detail string, err error) (string, string, error) {
	if err != nil {
		if detail == "" {
			detail = err.Error()
		}
		return autonomous.MergeStepFailed, detail, err
	}
	return autonomous.MergeStepOK, detail, nil
}

// builtinPostShipHook dispatches one built-in hook to the function in
// posthook_builtins.go. A built-in fails when the release version it renders
// cannot be read or its wiring (ship runner, notifier) is missing, rather
// than guess.
func (s *runState) builtinPostShipHook(ctx context.Context, builtin, version string, verr error, cfg PostShipSettings) (string, error) {
	if verr != nil {
		return "", builtinErr("the %s hook cannot run: %s", builtin, verr)
	}
	dir := s.r.Dir
	project := s.r.Project
	switch builtin {
	case builtinParityIssue:
		if host, ok := s.r.configuredHost(); ok {
			return RunParityIssueOnHost(ctx, host, project, version, cfg)
		}
		return RunParityIssue(ctx, s.r.Ship, dir, project, version, cfg)
	case builtinTag:
		return RunTag(ctx, s.r.Ship, dir, version)
	case builtinNotify:
		return RunNotify(ctx, s.r.Notifier, project, version, cfg)
	case builtinMarkCompleted:
		return s.runMarkCompleted(ctx, version)
	}
	return "", builtinErr("unknown built-in post-ship hook %q", builtin)
}

// noMakeTargetNote begins the account of a step left out for a missing make
// target.
const noMakeTargetNote = "the project's Makefile has no "

// execute performs the step and returns its result and a short account. The
// caller bounds it with the step's timeout.
func (s *runState) execute(ctx context.Context, step Step) (string, string, error) {
	if step.RequiresMakeTarget != "" {
		// A makefile link out of the project fails the step; it is not
		// skipped as a missing target would be.
		if name, out := makefileLinksOut(s.r.Dir); out {
			note := makefileLinkNote(name, step.RequiresMakeTarget)
			return autonomous.MergeStepFailed, note, fmt.Errorf("%w: %s", errMakefileLinksOut, note)
		}
		if !makefileHasTarget(s.r.Dir, step.RequiresMakeTarget) {
			return autonomous.MergeStepSkipped, noMakeTargetNote + step.RequiresMakeTarget + " target", nil
		}
	}
	// The release gate applies to every step that leaves the machine, and
	// only to those: it is decided at most once per run, before the first
	// such step runs, and its verdict, in the run's plain wording, is
	// recorded on the steps it holds back.
	gate, gerr := gateVerdict{}, error(nil)
	applies := stepLeavesMachine(step)
	if s.shadow() {
		// A shadow run asks nobody and runs nothing that leaves the machine;
		// its tag and push actions only record what they would send.
		ownReport := step.Action == ActionTagRelease || step.Action == ActionPushRelease
		if (applies && !ownReport) || (step.Action == "" && !shadowRuns(step.Kind)) {
			return autonomous.MergeStepSkipped, "shadow run: this step was not run", nil
		}
		applies = false
	}
	if applies {
		gate, gerr = s.gateForLeaving()
		if gerr != nil {
			// Asking the release decision failed; guessing is not an
			// option, so the step fails and the run stops short of the
			// ship.
			return autonomous.MergeStepFailed, "the release gate could not be applied: " + gerr.Error(), gerr
		}
		if gate.holds {
			return autonomous.MergeStepSkipped, gate.skipNote, nil
		}
	}
	if s.awaitsConfirmedPush(ctx, step) {
		return autonomous.MergeStepSkipped, "held: the remote has not confirmed a push by this run, so nothing is released", nil
	}
	var detail string
	var err error
	s.skipped = false
	switch {
	case step.Action != "":
		detail, err = s.action(ctx, step)
	case leavesTheMachine(step.Kind):
		detail, err = s.hook(ctx, step)
	default:
		detail, err = s.guardCandidate(ctx, step, func() (string, error) { return s.command(ctx, step) })
	}
	if err != nil {
		if detail == "" {
			detail = err.Error()
		}
		return autonomous.MergeStepFailed, detail, err
	}
	if s.skipped {
		return autonomous.MergeStepSkipped, detail, nil
	}
	if applies && gate.approvedNote != "" {
		detail = gate.approvedNote + "; " + detail
	}
	return autonomous.MergeStepOK, detail, nil
}

// awaitsConfirmedPush reports a release step (a deploy, or the pipeline's own
// tag, deploy or post-ship command) that may not run yet: in an isolated run
// nothing is released before the remote confirms the exact pushed commit,
// wherever the step is listed and whatever on_failure says. A run with nothing
// new deploys only when the remote's main is the commit it stands on.
func (s *runState) awaitsConfirmedPush(ctx context.Context, step Step) bool {
	release := step.Action == ActionDeployLatest || (step.Action == "" && leavesTheMachine(step.Kind))
	if !release || !s.isolated() || s.shadow() || !confirmsPush(s.r.Ship) || s.iso.confirmed {
		return false
	}
	if s.nothingNew && s.iso.remote != "" {
		head, err := s.mainHead(ctx)
		if err == nil {
			held, herr := s.iso.remoteMainHead(ctx)
			return herr != nil || held != head
		}
	}
	return true
}

// stepLeavesMachine reports whether the step runs through the ShipRunner:
// the ship actions, or one of the ship kinds. These are the steps the
// release gate decides about.
func stepLeavesMachine(step Step) bool {
	switch step.Action {
	case ActionTagRelease, ActionPushRelease, ActionDeployLatest:
		return true
	}
	return leavesTheMachine(step.Kind)
}

// leavesTheMachine reports the kinds that only run through the ShipRunner.
func leavesTheMachine(k Kind) bool {
	return k == KindTag || k == KindDeploy || k == KindPostShipHook
}

func (s *runState) stepDir(step Step) (string, error) {
	if step.Dir == "" {
		return s.r.Dir, nil
	}
	if err := checkDir(step.Dir); err != nil {
		return "", err
	}
	return filepath.Join(s.r.Dir, filepath.FromSlash(step.Dir)), nil
}

// command runs a shell command step in the project, with the operator's tmux
// variables removed.
func (s *runState) command(ctx context.Context, step Step) (string, error) {
	if CallsUnscopedTmuxKill(step.Command) {
		return "", errors.New("the command calls an unscoped tmux kill and was not run")
	}
	dir, err := s.stepDir(step)
	if err != nil {
		return "", err
	}
	res, err := s.m.runCheck(ctx, dir, "sh", "-c", step.Command)
	if err != nil {
		return tail(res.Out, 2000), fmt.Errorf("did not finish: %w", err)
	}
	if res.Limit != "" {
		return res.Limit + "\n" + tail(res.Out, 2000), errors.New(res.Limit)
	}
	if res.Code != 0 {
		return fmt.Sprintf("exit %d\n%s", res.Code, tail(res.Out, 2000)), fmt.Errorf("exit %d", res.Code)
	}
	return tail(res.Out, 500), nil
}

// hook runs a tag, deploy or post-ship command step through the ShipRunner.
func (s *runState) hook(ctx context.Context, step Step) (string, error) {
	if s.r.Ship == nil {
		return "", errors.New("no ship runner is wired, so the step was not run")
	}
	if CallsUnscopedTmuxKill(step.Command) {
		return "", errors.New("the command calls an unscoped tmux kill and was not run")
	}
	dir, err := s.stepDir(step)
	if err != nil {
		return "", err
	}
	if step.Kind == KindDeploy {
		done, err := s.beforeDeploy(ctx)
		if err != nil {
			return "", err
		}
		defer done()
	}
	return s.r.Ship.Hook(ctx, dir, step)
}

// action runs a built-in action.
func (s *runState) action(ctx context.Context, step Step) (string, error) {
	switch step.Action {
	case ActionRebaseOntoMain:
		return s.rebaseOntoMain(ctx)
	case ActionCheckBranchVersions:
		return s.checkBranchVersions(ctx)
	case ActionMergeBranches:
		return s.mergeBranches(ctx)
	case ActionSetReleaseVersion:
		return s.setReleaseVersion()
	case ActionInsertChangelog:
		v, err := s.releaseVersionOf()
		if err != nil {
			return "", err
		}
		if note, err := s.changelogNotKept(ctx); note != "" || err != nil {
			s.skipped = note != ""
			return note, err
		}
		return s.insertReleaseEntry(v)
	case ActionSetReadmeReleaseLine:
		if note, err := s.readmeLineNotKept(ctx); note != "" || err != nil {
			s.skipped = note != ""
			return note, err
		}
		return s.setReadmeReleaseLine()
	case ActionCommitReleaseBump:
		return s.commitBump(ctx)
	case ActionValidateReleaseBump:
		return s.validateReleaseBump(ctx)
	case ActionTagRelease:
		if s.r.Ship == nil && !s.shadow() {
			return s.ship(ctx, step.Action) // refuses: no ship runner
		}
		return s.tagStep(ctx, step.TagSizes)
	case ActionPushRelease, ActionDeployLatest:
		return s.ship(ctx, step.Action)
	}
	return "", fmt.Errorf("unknown action %q", step.Action)
}

// rebaseOntoMain brings each requested branch onto the local main. The main
// branch is fetched first when the project has a remote; the fetch only
// updates the remote-tracking data and never touches a local branch. Each
// branch not already based on main is rebased in a throwaway worktree and
// then moved to the result. A conflict aborts that rebase, leaves the branch
// where it was and fails the step; branches rebased before it stay rebased.
func (s *runState) rebaseOntoMain(ctx context.Context) (string, error) {
	if s.scratch() {
		return s.rebaseCandidates(ctx)
	}
	main := s.r.mainBranch()
	var notes []string
	remote, err := s.fetchMain(ctx, main)
	if err != nil {
		return "", err
	}
	if remote == "" {
		notes = append(notes, "no remote; the main branch was not fetched")
	} else {
		notes = append(notes, "fetched "+main+" from "+remote)
	}
	// fail builds the step's failure: the failure line leads the detail, the
	// account of the fetch and of earlier branches follows it.
	fail := func(line string, err error) (string, error) {
		return strings.Join(append([]string{line}, notes...), "\n"), err
	}
	var rebased, onMain []string
	for _, b := range s.req.Branches {
		if strings.HasPrefix(b, "-") {
			return fail(fmt.Sprintf("invalid branch name %q; nothing was rebased", b), fmt.Errorf("invalid branch name %q", b))
		}
		ref := "refs/heads/" + b
		old, err := s.m.revParse(ctx, s.r.Dir, ref)
		if err != nil {
			return fail(fmt.Sprintf("branch %q does not exist", b), fmt.Errorf("branch %q does not exist: %w", b, err))
		}
		if err := s.checkPin(b, old); err != nil {
			return fail(err.Error()+"; nothing was merged", err)
		}
		anc, err := s.m.git(ctx, s.r.Dir, "merge-base", "--is-ancestor", "refs/heads/"+main, ref)
		if err != nil {
			return fail(fmt.Sprintf("checking whether %q is on %s failed", b, main), err)
		}
		if anc.Code == 0 {
			onMain = append(onMain, b)
			continue
		}
		if err := s.rebaseBranch(ctx, b, old, main); err != nil {
			line := fmt.Sprintf("rebase of %q onto %s stopped; that branch was left untouched: %s", b, main, firstLine(err.Error()))
			if len(rebased) > 0 {
				notes = append(notes, "already rebased and left in place: "+strings.Join(rebased, ", "))
			}
			return fail(line, fmt.Errorf("rebase of %q onto %s failed: %w", b, main, err))
		}
		rebased = append(rebased, b)
	}
	if len(rebased) > 0 {
		notes = append(notes, "rebased onto "+main+": "+strings.Join(rebased, ", "))
	}
	if len(onMain) > 0 {
		notes = append(notes, "already on "+main+": "+strings.Join(onMain, ", "))
	}
	return strings.Join(notes, "\n"), nil
}

// fetchMain fetches the main branch from the project's remote and returns the
// remote's name. It returns an empty name, and fetches nothing, when the
// project has no remote.
func (s *runState) fetchMain(ctx context.Context, main string) (string, error) {
	out, err := s.m.gitOK(ctx, s.r.Dir, "remote")
	if err != nil {
		return "", err
	}
	remote := pickRemote(out)
	if remote == "" {
		return "", nil
	}
	if _, err := s.m.gitOK(ctx, s.r.Dir, "fetch", "--quiet", remote, main); err != nil {
		return "", fmt.Errorf("fetch %s from %s: %w", main, remote, err)
	}
	return remote, nil
}

// rebaseBranch rebases branch onto the local main inside a throwaway
// worktree, then points the branch at the result, but only while it still
// names old. On any failure the rebase is aborted, nothing moves, and the
// worktree is removed.
func (s *runState) rebaseBranch(ctx context.Context, branch, old, main string) error {
	tmp, err := os.MkdirTemp(s.r.Dir, ".datawatch-rebase-")
	if err != nil {
		return err
	}
	defer func() {
		_, _ = s.m.git(context.WithoutCancel(ctx), s.r.Dir, "worktree", "remove", "--force", tmp)
		_ = os.RemoveAll(tmp)
		_, _ = s.m.git(context.WithoutCancel(ctx), s.r.Dir, "worktree", "prune")
	}()
	if _, err := s.m.gitOK(ctx, s.r.Dir, "worktree", "add", "--quiet", "--detach", tmp, old); err != nil {
		return err
	}
	res, err := s.m.git(ctx, tmp, "rebase", "refs/heads/"+main)
	if err != nil || res.Code != 0 {
		_, _ = s.m.git(context.WithoutCancel(ctx), tmp, "rebase", "--abort")
		if err != nil {
			return err
		}
		return fmt.Errorf("the rebase hit a conflict or failed (exit %d)", res.Code)
	}
	head, err := s.m.gitOK(ctx, tmp, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if _, err = s.m.gitOK(ctx, s.r.Dir, "update-ref", "refs/heads/"+branch, strings.TrimSpace(head), old); err != nil {
		return err
	}
	s.repin(branch, strings.TrimSpace(head)) // the run's own rewrite of the selected commit
	return nil
}

func (s *runState) checkBranchVersions(ctx context.Context) (string, error) {
	script := filepath.Join(s.r.scriptDir(), checkVersionScript)
	for _, b := range s.req.Branches {
		if strings.HasPrefix(b, "-") {
			return "", fmt.Errorf("invalid branch name %q", b)
		}
	}
	if note, err := s.versionScriptNotKept(ctx); note != "" || err != nil {
		s.skipped = note != ""
		return note, err
	}
	for _, b := range s.req.Branches {
		res, err := s.m.runCheck(ctx, s.r.Dir, "env", "MAIN_BRANCH="+s.r.mainBranch(), "bash", script, s.candidateRef(b))
		if err != nil {
			return tail(res.Out, 1500), fmt.Errorf("version check of %s did not finish: %w", b, err)
		}
		if res.Code != 0 {
			return fmt.Sprintf("version check failed for %q; nothing was merged\n%s", b, tail(res.Out, 1500)),
				fmt.Errorf("version check failed for %q", b)
		}
	}
	return fmt.Sprintf("%d branch(es) passed the version check", len(s.req.Branches)), nil
}

// notKept is why the built-in pipeline leaves out the work on rel: the commit the run builds
// on lacks the file, or what has looks for. It is "" for a project's own pipeline.
func (s *runState) notKept(ctx context.Context, rel, lacking string, has func(string) bool) (string, error) {
	if s.source != string(SourceDefault) || !filepath.IsLocal(rel) {
		return "", nil
	}
	parts := strings.Split(path.Clean(filepath.ToSlash(rel)), "/")
	entry := ""
	for i := range parts {
		// A link or submodule on the way is left to the step to judge.
		if i > 0 && !strings.HasPrefix(entry, "040000 ") {
			return "", nil
		}
		out, err := s.m.gitOK(ctx, s.r.Dir, "ls-tree", "--full-tree", s.baseHead, "--", strings.Join(parts[:i+1], "/"))
		if err != nil {
			return "", fmt.Errorf("look for %s at %s: %w", rel, shortSHA(s.baseHead), err)
		}
		if out == "" {
			return notRunNote + "the project has no " + rel, nil
		}
		entry = out
	}
	if has == nil || !strings.HasPrefix(entry, "100") {
		return "", nil
	}
	content, err := s.m.gitOK(ctx, s.r.Dir, "show", s.baseHead+":"+strings.Join(parts, "/"))
	if err != nil {
		return "", fmt.Errorf("read %s at %s: %w", rel, shortSHA(s.baseHead), err)
	}
	if has(content) {
		return "", nil
	}
	return notRunNote + rel + " has no " + lacking, nil
}

func (s *runState) versionScriptNotKept(ctx context.Context) (string, error) {
	dir, err := filepath.Rel(s.r.Dir, s.r.scriptDir())
	if err != nil {
		return "", err
	}
	return s.notKept(ctx, path.Join(filepath.ToSlash(dir), checkVersionScript), "", nil)
}

func (s *runState) changelogNotKept(ctx context.Context) (string, error) {
	return s.notKept(ctx, s.r.changelog(), fmt.Sprintf("%q line", unreleasedHeading), func(content string) bool {
		return slices.Contains(strings.Split(content, "\n"), unreleasedHeading)
	})
}

func (s *runState) readmeLineNotKept(ctx context.Context) (string, error) {
	return s.notKept(ctx, s.r.readme(), currentReleasePrefix+" text", func(content string) bool {
		return strings.Contains(content, currentReleasePrefix)
	})
}

// mergeBranches merges each branch in order. A branch the conflict policy
// could not settle stops the step; branches already merged stay in place.
func (s *runState) mergeBranches(ctx context.Context) (string, error) {
	var merged, already []string
	s.nothingNew = false
	for _, b := range s.req.Branches {
		if err := s.checkPinnedBranch(ctx, b); err != nil {
			return s.mergeStopNote(merged, b, err.Error()), err
		}
		ref := s.candidateRef(b)
		in, err := s.branchInMain(ctx, ref)
		if err != nil {
			return "", err
		}
		if in {
			already = append(already, b)
			continue
		}
		req := MergeRequest{Branch: b, AutomatonID: s.req.AutomatonID}
		if ref != b {
			// The rebased copy is merged; the branch's own commit identifies it.
			req.Ref = ref
			if req.Tip, err = s.m.revParse(ctx, s.r.Dir, "refs/heads/"+b); err != nil {
				return s.mergeStopNote(merged, b, err.Error()), err
			}
		}
		out, err := s.m.MergeBranch(ctx, req)
		if len(out.Files) > 0 {
			s.run.Conflicts = append(s.run.Conflicts, autonomous.MergeRunConflict{
				Branch: b, Files: append([]string(nil), out.Files...), Asked: out.Status == StatusAsked, Note: redact(out.Summary),
			})
		}
		if err != nil && s.shadow() && errors.Is(err, ErrNoQuestionChannel) {
			err = fmt.Errorf("shadow run: this conflict would be put to the operator. %s", out.Summary)
		}
		if err != nil {
			return s.mergeStopNote(merged, b, err.Error()), fmt.Errorf("merge of %q failed: %w", b, err)
		}
		switch out.Status {
		case StatusMerged, StatusResolvedMechanical, StatusResolvedByModel:
			merged = append(merged, b)
		default:
			note := out.Summary
			if out.QuestionID != "" {
				note += " (operator question " + out.QuestionID + ")"
			}
			return s.mergeStopNote(merged, b, note), fmt.Errorf("merge of %q hit a conflict that was not settled", b)
		}
	}
	if len(merged) == 0 && len(already) > 0 {
		s.nothingNew = true
		return "nothing new: already merged into " + s.r.mainBranch() + ": " + strings.Join(already, ", "), nil
	}
	note := "merged: " + strings.Join(merged, ", ")
	if len(already) > 0 {
		note += "\nalready merged into " + s.r.mainBranch() + ": " + strings.Join(already, ", ")
	}
	return note, nil
}

// branchInMain reports whether branch is already contained in the checked-out
// main: the merge would add nothing.
func (s *runState) branchInMain(ctx context.Context, branch string) (bool, error) {
	res, err := s.m.git(ctx, s.r.Dir, "merge-base", "--is-ancestor", "refs/heads/"+branch, "HEAD")
	if err != nil {
		return false, fmt.Errorf("checking whether %q is on %s failed: %w", branch, s.r.mainBranch(), err)
	}
	switch res.Code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	default:
		return false, fmt.Errorf("checking whether %q is on %s failed (exit %d)", branch, s.r.mainBranch(), res.Code)
	}
}

func (s *runState) mergeStopNote(merged []string, failed, why string) string {
	note := fmt.Sprintf("merge of %q stopped: %s", failed, why)
	if len(merged) > 0 {
		note += "\nalready merged and left in place: " + strings.Join(merged, ", ")
	}
	return note
}

func (s *runState) commitBump(ctx context.Context) (string, error) {
	v, err := s.releaseVersionOf()
	if err != nil {
		return "", err
	}
	args := append([]string{"add", "--"}, s.r.versionFiles()...)
	noChangelog, err := s.changelogNotKept(ctx)
	if err != nil {
		return "", err
	}
	if noChangelog == "" {
		args = append(args, s.r.changelog())
	}
	noReadmeLine, err := s.readmeLineNotKept(ctx)
	if err != nil {
		return "", err
	}
	// The README joins the bump when the project has one: its Current
	// release: line is rewritten by set-readme-release-line.
	if _, err := os.Stat(filepath.Join(s.r.Dir, filepath.FromSlash(s.r.readme()))); err == nil && noReadmeLine == "" {
		args = append(args, s.r.readme())
	}
	if _, err := s.m.gitOK(ctx, s.r.Dir, args...); err != nil {
		return "", err
	}
	res, err := s.m.git(ctx, s.r.Dir, "diff", "--cached", "--quiet")
	if err != nil {
		return "", err
	}
	if res.Code == 0 {
		return "nothing staged; no bump commit made", nil
	}
	msg := "chore(release): v" + v + " bump for merged branches"
	if _, err := s.m.gitOK(ctx, s.r.Dir, "commit", "-m", msg); err != nil {
		return "", err
	}
	return "committed " + msg, nil
}

// baseVersion reads the version the commit the run builds on carries.
func (s *runState) baseVersion(ctx context.Context) (string, error) {
	files := s.r.versionFiles()
	if len(files) == 0 {
		return "", errNoVersionFiles
	}
	out, err := s.m.gitOK(ctx, s.r.Dir, "show", s.baseHead+":"+files[0])
	if err != nil {
		return "", fmt.Errorf("read the version the release starts from: %w", err)
	}
	m := versionLine.FindStringSubmatch(out)
	if m == nil || !semver3.MatchString(m[1]) {
		return "", fmt.Errorf("could not read an X.Y.Z version from %s at %s", files[0], shortSHA(s.baseHead))
	}
	return m[1], nil
}

// validateReleaseBump runs the release-bump validator over the repository as
// the earlier steps left it: the bump is committed and the release tag is
// made, but nothing is pushed yet. The result is stored on the run record
// whether it passes or not. A failing check fails the step and names every
// check that failed, so the push step never runs.
func (s *runState) validateReleaseBump(ctx context.Context) (string, error) {
	exclude := ""
	if s.run.ReleaseVersion != "" {
		exclude = "v" + s.run.ReleaseVersion
	}
	// An isolated run measures the version from the commit it builds on: most
	// releases carry no tag, so the newest tag says nothing about it.
	baseVersion, remote := "", ""
	if s.isolated() {
		v, err := s.baseVersion(ctx)
		if err != nil {
			return "", err
		}
		baseVersion, remote = v, s.iso.remote
	}
	noChangelog, err := s.changelogNotKept(ctx)
	if err != nil {
		return "", err
	}
	noReadmeLine, err := s.readmeLineNotKept(ctx)
	if err != nil {
		return "", err
	}
	res := ValidateReleaseBump(ctx, ValidateInput{
		ChangelogNotRun: noChangelog,
		ReadmeNotRun:    noReadmeLine,

		Dir:           s.r.Dir,
		VersionFiles:  s.r.versionFiles(),
		ChangelogFile: s.r.changelog(),
		ReadmeFile:    s.r.readme(),
		ExcludeTag:    exclude,
		BaseVersion:   baseVersion,
		Remote:        remote,
	})
	s.run.Validator = &res
	var failed []string
	var lines []string
	for _, c := range res.Checks {
		if c.Pass {
			continue
		}
		failed = append(failed, c.Name)
		lines = append(lines, c.Name+": "+c.Detail)
	}
	if len(failed) > 0 {
		detail := "release bump validator failed; nothing was pushed\n" + strings.Join(lines, "\n")
		return detail, fmt.Errorf("release bump validator failed: %s", strings.Join(failed, ", "))
	}
	return fmt.Sprintf("release bump validated: all %d checks passed for v%s", len(res.Checks), res.Version), nil
}

func (s *runState) ship(ctx context.Context, action string) (string, error) {
	if s.r.Ship == nil && !s.shadow() {
		return "", errors.New("no ship runner is wired, so the step was not run")
	}
	if action == ActionDeployLatest {
		return s.deploy(ctx)
	}
	if action == ActionTagRelease {
		return s.tagStep(ctx, nil)
	}
	tag, err := s.tagToPush(ctx)
	if err != nil {
		return "", err
	}
	if s.scratch() {
		return s.pushCandidate(ctx, tag)
	}
	note := "pushed " + s.r.mainBranch()
	if tag != "" {
		note += " and " + tag
	}
	return doneOr(note, s.r.Ship.Push(ctx, s.r.Dir, s.r.mainBranch(), tag))
}

// tagStep tags the release unless the step is limited to other sizes.
func (s *runState) tagStep(ctx context.Context, sizes []string) (string, error) {
	if len(sizes) > 0 {
		size := s.r.ReleaseSize
		listed := false
		for _, want := range sizes {
			listed = listed || want == size
		}
		if !listed {
			if size == "" {
				size = "unread-size"
			}
			s.skipped, s.tagLeftOut = true, true
			return fmt.Sprintf("no tag: this is a %s release and only %s releases are tagged", size, strings.Join(sizes, ", ")), nil
		}
	}
	v, err := s.releaseVersionOf()
	if err != nil {
		return "", err
	}
	tag := "v" + v
	if s.shadow() {
		s.tagForPush, s.skipped = tag, true
		return "shadow run: no tag was made; the release would be tagged " + tag, nil
	}
	if s.scratch() {
		// Tags are shared with the project: mark the one about to be made, so
		// a run that is killed before its push does not leave it behind.
		if err := s.markTag(ctx, tag); err != nil {
			return "", err
		}
	}
	note, err := s.tagRelease(ctx, tag)
	if err == nil {
		s.tagForPush = tag
	}
	return note, err
}

// markTag records, before the tag exists, the commit this run is about to
// tag. A tag that already exists is not this run's, so it is not marked.
func (s *runState) markTag(ctx context.Context, tag string) error {
	res, err := s.m.git(ctx, s.r.Dir, "rev-parse", "--verify", "--quiet", "refs/tags/"+tag)
	if err != nil || res.Code == 0 {
		return err
	}
	head, err := s.m.revParse(ctx, s.r.Dir, "HEAD^{commit}")
	if err != nil {
		return err
	}
	row := addRunRow(s.run.ID, ownership.KindRef, s.iso.git.Dir, scratchTagMarks+tag)
	if _, err = s.m.gitOK(ctx, s.r.Dir, "update-ref", scratchTagMarks+tag, head); err != nil {
		_, _ = ownership.Default().NeverMade(row)
	}
	return err
}

// tagToPush is the tag that goes out with main: the one the tag step left on
// this release, or, for a pipeline that tags with its own command, the
// release's tag when it is on the commit being pushed. A pipeline that does
// not tag sends main only. A run that is not isolated names the release tag
// as it always has, unless its tag step was limited to other sizes.
func (s *runState) tagToPush(ctx context.Context) (string, error) {
	if s.tagForPush != "" {
		return s.tagForPush, nil
	}
	if !s.isolated() {
		if s.tagLeftOut {
			return "", nil
		}
		v, err := s.releaseVersionOf()
		if err != nil {
			return "", err
		}
		return "v" + v, nil
	}
	if s.noRelease {
		return "", nil
	}
	ownCommand := false
	for _, st := range s.pipelineSteps() {
		ownCommand = ownCommand || (st.Kind == KindTag && st.Action == "")
	}
	if !ownCommand {
		return "", nil
	}
	v, err := s.releaseVersionOf()
	if err != nil {
		return "", err
	}
	res, err := s.m.git(ctx, s.r.Dir, "rev-parse", "--verify", "--quiet", "refs/tags/v"+v+"^{commit}")
	if err != nil || res.Code != 0 {
		return "", err
	}
	head, err := s.m.revParse(ctx, s.r.Dir, "HEAD^{commit}")
	if err != nil || strings.TrimSpace(res.Out) != head {
		return "", err
	}
	return "v" + v, nil
}

func (s *runState) pipelineSteps() []Step {
	if s.m == nil {
		return nil
	}
	return s.m.Pipeline.Steps
}

// tagRelease makes the release tag on HEAD, unless it is already there. A tag
// that already points at HEAD is left alone and the step succeeds, so a step
// run twice changes nothing. A tag that points at another commit fails the
// step, naming the tag and that commit, because moving it could rewrite a
// release someone has already published. Only a tag this call creates is
// recorded in tagMade, so a redo never deletes a tag the run did not make.
func (s *runState) tagRelease(ctx context.Context, tag string) (string, error) {
	dir := s.r.Dir
	head, err := s.m.gitOK(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return "", fmt.Errorf("read HEAD before tagging %s: %w", tag, err)
	}
	head = strings.TrimSpace(head)
	res, err := s.m.git(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/tags/"+tag+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("check for tag %s: %w", tag, err)
	}
	if res.Code == 0 {
		at := strings.TrimSpace(res.Out)
		if at == head {
			return "already tagged " + tag + " at HEAD; nothing to do", nil
		}
		return "", fmt.Errorf("tag %s already exists on commit %s, not HEAD %s; refusing to move it", tag, at, head)
	}
	note, err := doneOr("tagged "+tag, s.r.Ship.Tag(ctx, dir, tag, "Release "+tag))
	if err != nil {
		return "", err
	}
	s.tagMade = tag
	return note, nil
}

// deploy runs the deploy step. Skipped and deferred are not failures: they
// are recorded as skipped steps with their note, and the run goes on.
func (s *runState) deploy(ctx context.Context) (string, error) {
	done, err := s.beforeDeploy(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	res, err := s.r.Ship.Deploy(ctx, s.r.Dir)
	if err != nil {
		return res.Note, err
	}
	switch res.Status {
	case ShipSkipped:
		s.skipped = true
		return res.Note, nil
	case ShipDeferred:
		s.skipped = true
		return res.Note, nil
	case ShipFailed:
		return res.Note, errors.New(firstLine(res.Note))
	}
	if res.Note == "" {
		return "deployed the new build", nil
	}
	return res.Note, nil
}

// beforeDeploy asks BeforeDeploy, which may be unset, before a deploy of
// either shape.
func (s *runState) beforeDeploy(ctx context.Context) (func(), error) {
	if s.r.BeforeDeploy == nil {
		return func() {}, nil
	}
	return s.r.BeforeDeploy(ctx)
}

// doneOr returns the success note, or no note with the error.
func doneOr(note string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return note, nil
}

// ---- main moved under the run ----

// rebaseStepIndex returns the index of the first rebase-onto-main step, the
// point a redo starts again from. A pipeline with no such step starts over
// from its first step.
func rebaseStepIndex(steps []Step) int {
	for i, s := range steps {
		if s.Action == ActionRebaseOntoMain {
			return i
		}
	}
	return 0
}

// mainHead returns the commit the local main branch points at.
func (s *runState) mainHead(ctx context.Context) (string, error) {
	return s.m.revParse(ctx, s.r.Dir, "refs/heads/"+s.r.mainBranch())
}

// startTracking records local main's head when the run takes the repository
// lock. That head is the base every attempt of the run is measured from.
func (s *runState) startTracking(ctx context.Context) error {
	head, err := s.mainHead(ctx)
	if err != nil {
		return fmt.Errorf("read %s before the run: %w", s.r.mainBranch(), err)
	}
	s.baseHead, s.observedMain = head, head
	s.ownCommits = map[string]bool{}
	return nil
}

// observeMain takes each commit main gained since the run last looked at it
// as this run's own. A move that does not extend the last head it saw marks
// main as moved outside the run, which a redo will not undo.
func (s *runState) observeMain(ctx context.Context) error {
	cur, err := s.mainHead(ctx)
	if err != nil {
		return err
	}
	if cur == s.observedMain {
		return nil
	}
	anc, err := s.m.git(ctx, s.r.Dir, "merge-base", "--is-ancestor", s.observedMain, cur)
	if err != nil {
		return err
	}
	if anc.Code != 0 {
		s.foreignMain = true
		s.observedMain = cur
		return nil
	}
	out, err := s.m.gitOK(ctx, s.r.Dir, "rev-list", s.observedMain+".."+cur)
	if err != nil {
		return err
	}
	for _, c := range strings.Fields(out) {
		s.ownCommits[c] = true
	}
	s.observedMain = cur
	return nil
}

// undoable reports whether local main can be reset to the base: every
// commit above the base must be one this run made.
func (s *runState) undoable(ctx context.Context) error {
	if s.foreignMain {
		return errors.New("main was moved by something other than this run")
	}
	out, err := s.m.gitOK(ctx, s.r.Dir, "rev-list", s.baseHead+"..refs/heads/"+s.r.mainBranch())
	if err != nil {
		return err
	}
	for _, c := range strings.Fields(out) {
		if !s.ownCommits[c] {
			return fmt.Errorf("commit %s on %s was not made by this run", c, s.r.mainBranch())
		}
	}
	return nil
}

// redoFromRebase undoes this run's local merge, bump and tag, brings local
// main up to the remote's main, and clears what the run computed from the old
// main, so the next attempt computes its version from the new one. It leaves
// the run with the synced head as its base.
func (s *runState) redoFromRebase(ctx context.Context) (string, error) {
	main := s.r.mainBranch()
	if err := s.observeMain(ctx); err != nil {
		return "", err
	}
	if err := s.undoable(ctx); err != nil {
		return "", fmt.Errorf("local %s cannot be reset to %s: %w", main, shortSHA(s.baseHead), err)
	}
	var notes []string
	if s.tagMade != "" {
		tag := s.tagMade
		if _, err := s.m.gitOK(ctx, s.r.Dir, "rev-parse", "--verify", "--quiet", "refs/tags/"+tag); err == nil {
			if _, err := s.m.gitOK(ctx, s.r.Dir, "tag", "-d", tag); err != nil {
				return "", fmt.Errorf("delete the local tag %s: %w", tag, err)
			}
		}
		notes = append(notes, "deleted the local tag "+tag)
		if s.isolated() {
			_, _ = s.m.git(ctx, s.r.Dir, "update-ref", "-d", scratchTagMarks+tag)
		}
		s.tagMade = ""
	}
	s.tagForPush = ""
	if s.scratch() {
		head, err := s.resetCandidate(ctx)
		if err != nil {
			return "", err
		}
		s.restartFrom(head)
		notes = append(notes, "moved the candidate to "+shortSHA(head)+", the remote's "+s.iso.project.mainBranch(),
			"the run starts again from the rebase step")
		return strings.Join(notes, "; "), nil
	}
	if _, err := s.m.gitOK(ctx, s.r.Dir, "reset", "--hard", "--quiet", s.baseHead); err != nil {
		return "", fmt.Errorf("reset %s to %s: %w", main, shortSHA(s.baseHead), err)
	}
	notes = append(notes, "reset "+main+" to "+shortSHA(s.baseHead))
	remote, err := s.fetchMain(ctx, main)
	if err != nil {
		return "", err
	}
	if remote == "" {
		return "", errors.New("the project has no remote to bring " + main + " up to")
	}
	if _, err := s.m.gitOK(ctx, s.r.Dir, "merge", "--ff-only", "--quiet", "refs/remotes/"+remote+"/"+main); err != nil {
		return "", fmt.Errorf("local %s cannot fast-forward to %s/%s: %w", main, remote, main, err)
	}
	head, err := s.mainHead(ctx)
	if err != nil {
		return "", err
	}
	s.restartFrom(head)
	notes = append(notes, "brought "+main+" up to "+remote+"/"+main+" at "+shortSHA(head),
		"the run starts again from the rebase step")
	return strings.Join(notes, "; "), nil
}

// restartFrom makes head the base of the next attempt and clears what the
// run computed from the old one.
func (s *runState) restartFrom(head string) {
	s.baseHead, s.observedMain = head, head
	s.ownCommits = map[string]bool{}
	s.foreignMain = false
	s.run.ReleaseVersion = ""
	s.run.Validator = nil
	s.pushReleaseOK = false
}

// recordRedo runs one redo as a recorded step, so the run record names every
// redo and what it did. A redo that cannot finish fails the run.
func (s *runState) recordRedo(ctx context.Context, n int) error {
	step := Step{Name: fmt.Sprintf("main-moved-redo-%d", n), Kind: KindCustom, OnFailure: OnFailureStop}
	result, _, err := s.recordStep(ctx, "redo", step, DefaultStepTimeout, func(c context.Context) (string, string, error) {
		note, err := s.redoFromRebase(c)
		if err != nil {
			return autonomous.MergeStepFailed, err.Error(), err
		}
		return autonomous.MergeStepOK, fmt.Sprintf("redo %d of %d: %s", n, maxMainMovedRedos, note), nil
	})
	if result == autonomous.MergeStepFailed {
		if err == nil {
			err = errors.New("the redo failed")
		}
		return err
	}
	return nil
}

// shortSHA shortens a commit id for a note.
func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// ---- version and changelog files ----

var versionLine = regexp.MustCompile(`(?m)^var Version = "([^"]*)"`)
var semver3 = regexp.MustCompile(`^([0-9]+)\.([0-9]+)\.([0-9]+)$`)

func (r *Runner) readInside(rel string) ([]byte, error) {
	if err := checkDir(rel); err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	return readFileInside(r.Dir, rel)
}

// writeInside writes the new text of a file readInside read.
func (r *Runner) writeInside(rel string, data []byte) error {
	return writeFileInside(r.Dir, rel, data, 0o644)
}

// currentVersion reads the version from the first version file.
func (r *Runner) currentVersion() (string, error) {
	if len(r.versionFiles()) == 0 {
		return "", errNoVersionFiles
	}
	data, err := r.readInside(r.versionFiles()[0])
	if err != nil {
		return "", err
	}
	m := versionLine.FindSubmatch(data)
	if m == nil || !semver3.Match(m[1]) {
		return "", fmt.Errorf("could not read an X.Y.Z version from %s", r.versionFiles()[0])
	}
	return string(m[1]), nil
}

// setReleaseVersion computes the run's release version from main's version
// as it stands now, after the rebase and merge steps, and writes it to every
// version file. It runs once per run; the result is stored on the run record
// and the later steps read it from there.
func (s *runState) setReleaseVersion() (string, error) {
	if s.run.ReleaseVersion != "" {
		// Already computed for this run: when the files carry it, there is
		// nothing to write, and the bytes stay as they are.
		ok, err := s.r.versionFilesCarry(s.run.ReleaseVersion)
		if err != nil {
			return "", err
		}
		if ok {
			return "already at " + s.run.ReleaseVersion + "; version files not written", nil
		}
		return "", fmt.Errorf("the release version was already set to %s for this run", s.run.ReleaseVersion)
	}
	cur, err := s.r.currentVersion()
	if err != nil {
		return "", err
	}
	next, err := NextVersion(cur, ReleaseSize(s.r.ReleaseSize))
	if err != nil {
		return "", err
	}
	if err := s.r.writeVersion(next); err != nil {
		return "", err
	}
	s.run.ReleaseVersion = next
	return fmt.Sprintf("version %s -> %s", cur, next), nil
}

// releaseVersionOf returns the version this run releases: the one the
// set-release-version step computed for the run. A pipeline with no such step
// has no run version, so it reads main's version as it stands, as before.
func (s *runState) releaseVersionOf() (string, error) {
	if s.run.ReleaseVersion != "" {
		return s.run.ReleaseVersion, nil
	}
	return s.r.currentVersion()
}

// versionFilesCarry reports whether every version file carries v on its
// version line. A file that cannot be read or has no version line is an
// error, not a miss.
func (r *Runner) versionFilesCarry(v string) (bool, error) {
	if len(r.versionFiles()) == 0 {
		return false, errNoVersionFiles
	}
	for _, f := range r.versionFiles() {
		data, err := r.readInside(f)
		if err != nil {
			return false, err
		}
		m := versionLine.FindSubmatch(data)
		if m == nil {
			return false, fmt.Errorf("no `var Version = \"...\"` line in %s", f)
		}
		if string(m[1]) != v {
			return false, nil
		}
	}
	return true, nil
}

// writeVersion sets the version line in every version file, writing none of
// them unless all carry the line.
func (r *Runner) writeVersion(v string) error {
	type pending struct {
		path string
		data []byte
	}
	var out []pending
	if len(r.versionFiles()) == 0 {
		return errNoVersionFiles
	}
	for _, f := range r.versionFiles() {
		data, err := r.readInside(f)
		if err != nil {
			return err
		}
		if !versionLine.Match(data) {
			return fmt.Errorf("no `var Version = \"...\"` line in %s; nothing changed", f)
		}
		out = append(out, pending{f, versionLine.ReplaceAll(data, []byte(`var Version = "`+v+`"`))})
	}
	for _, o := range out {
		if err := r.writeInside(o.path, o.data); err != nil {
			return err
		}
	}
	return nil
}

// insertChangelog adds `## vX.Y.Z — title` under the first unreleased heading
// unless a heading for that version is already there.
func (r *Runner) insertChangelog(version, title string) (string, error) {
	data, err := r.readInside(r.changelog())
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(data), "\n")
	prefix := "## v" + version + " "
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return "the changelog already has a heading for v" + version, nil
		}
	}
	at := -1
	for i, l := range lines {
		if l == unreleasedHeading {
			at = i
			break
		}
	}
	if at < 0 {
		return "", fmt.Errorf("no %q line in %s; nothing changed", unreleasedHeading, r.changelog())
	}
	ins := []string{"", "## v" + version + " — " + title, ""}
	lines = append(lines[:at+1], append(ins, lines[at+1:]...)...)
	if err := r.writeInside(r.changelog(), []byte(strings.Join(lines, "\n"))); err != nil {
		return "", err
	}
	return "inserted the heading for v" + version, nil
}

// The record is read only when the draft file is absent: falling back from a refused file would
// put generated text in place of what a person may have written.
func (s *runState) changelogDraft() string {
	id := s.req.AutomatonID
	if !automatonFileID.MatchString(id) {
		return ""
	}
	rel := strings.ReplaceAll(genartifacts.DefaultPaths()[genartifacts.ChangelogDraft], genartifacts.IDPlaceholder, id)
	data, err := s.r.readInside(rel)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = s.recordedChangelogDraft(id), nil
	}
	if err != nil || len(data) > maxChangelogDraftBytes {
		return ""
	}
	body := strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n"))
	if strings.HasPrefix(body, "## ") {
		_, body, _ = strings.Cut(body, "\n")
		body = strings.TrimSpace(body)
	}
	// A second release heading would be a second release.
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, "## ") {
			return ""
		}
	}
	return body
}

var automatonFileID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

const maxChangelogDraftBytes = 64 << 10

// insertReleaseEntry writes the release's changelog heading and, under it, the
// Automaton's drafted entry when the candidate holds one.
func (s *runState) insertReleaseEntry(version string) (string, error) {
	note, err := s.r.insertChangelog(version, s.req.Title)
	if err != nil || !strings.HasPrefix(note, "inserted") {
		return note, err
	}
	body := s.changelogDraft()
	if body == "" {
		return note + "; no changelog draft was found, so it has no text", nil
	}
	data, err := s.r.readInside(s.r.changelog())
	if err != nil {
		return "", err
	}
	head := "## v" + version + " — " + s.req.Title + "\n"
	// The entry sits as one block: a blank line before it and one before
	// the next release.
	gap := "\n\n"
	if !strings.Contains(string(data), head+gap) {
		return "", fmt.Errorf("the heading for v%s was not found to put the drafted entry under", version)
	}
	if strings.Contains(string(data), head+"\n\n\n") {
		gap = "\n\n\n"
	}
	text := strings.Replace(string(data), head+gap, head+"\n"+body+"\n\n", 1)
	if err := s.r.writeInside(s.r.changelog(), []byte(text)); err != nil {
		return "", err
	}
	return note + " with the Automaton's drafted entry", nil
}

// readmeReleaseShape matches the version and date on a Current release: line,
// such as "**Current release: v1.2.3 (2026-11-08).**". Groups are the version
// and the date.
var readmeReleaseShape = regexp.MustCompile(`Current release: v([0-9]+\.[0-9]+\.[0-9]+) \(([0-9]{4}-[0-9]{2}-[0-9]{2})\)`)

// setReadmeReleaseLine rewrites the version and date on the README's Current
// release: line to the run's release version and the runner's date. Nothing
// else in the line or the file changes. A line that already names the version
// is left alone, so a repeated run leaves the file as the earlier run did.
func (s *runState) setReadmeReleaseLine() (string, error) {
	v, err := s.releaseVersionOf()
	if err != nil {
		return "", err
	}
	name := s.r.readme()
	data, err := s.r.readInside(name)
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(data), "\n")
	at := -1
	for i, l := range lines {
		if _, ok := releaseLineRest(l); ok {
			at = i
			break
		}
	}
	if at < 0 {
		return "", fmt.Errorf("no %s line in %s; nothing changed", currentReleasePrefix, name)
	}
	loc := readmeReleaseShape.FindStringSubmatchIndex(lines[at])
	if loc == nil {
		return "", fmt.Errorf("the %s line in %s has no vX.Y.Z (YYYY-MM-DD) to rewrite; nothing changed", currentReleasePrefix, name)
	}
	line := lines[at]
	if line[loc[2]:loc[3]] == v {
		return "the " + currentReleasePrefix + " line in " + name + " already names v" + v, nil
	}
	date := s.r.now().Format("2006-01-02")
	lines[at] = line[:loc[2]] + v + line[loc[3]:loc[4]] + date + line[loc[5]:]
	if err := s.r.writeInside(name, []byte(strings.Join(lines, "\n"))); err != nil {
		return "", err
	}
	return "set the " + currentReleasePrefix + " line in " + name + " to v" + v + " (" + date + ")", nil
}

// ---- keeping secrets out of records and logs ----

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(authorization|token|secret|passw(or)?d|api[_-]?key|credential)(["']?\s*[:=]\s*|\s+)(bearer\s+)?[^\s"',;]+`),
	regexp.MustCompile(`(://)[^/\s:@]+:[^/\s@]+@`),
	regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16})\b`),
}

// redact removes anything that looks like a credential from s.
func redact(s string) string {
	s = secretPatterns[0].ReplaceAllString(s, "${1}${3}[redacted]")
	s = secretPatterns[1].ReplaceAllString(s, "${1}[redacted]@")
	s = secretPatterns[2].ReplaceAllString(s, "[redacted]")
	return s
}

// ---- the production ShipRunner ----

// ExecShipRunner is the production ShipRunner: it runs git and shell
// commands in the project with the operator's tmux variables removed. Deploy
// runs the autonomous.deploy sequence, and is skipped when none is set.
type ExecShipRunner struct {
	// Remote is the remote to push to; empty means origin.
	Remote string
	// DeployConfig is the autonomous.deploy block. When it is the zero value
	// Deploy reports a skipped step.
	DeployConfig config.DeployConfig
	// NewDeploy builds the deploy Runner for dir from DeployConfig; the
	// server supplies the drain, restart and state sources. Nil makes a
	// configured deploy fail rather than guess.
	NewDeploy func(dir string, cfg config.DeployConfig) *deploy.Runner
}

func (e ExecShipRunner) run(ctx context.Context, dir, name string, args ...string) (string, error) {
	m := &Merger{Dir: dir}
	res, err := m.run(ctx, dir, name, args...)
	if err != nil {
		return redact(tail(res.Out, 1500)), err
	}
	if res.Code != 0 {
		return redact(tail(res.Out, 1500)), fmt.Errorf("%s exited %d", name, res.Code)
	}
	return redact(tail(res.Out, 500)), nil
}

// readsAsOption is the refusal of a value git would get as an argument of its
// own and read as an option, because it starts with "-". It returns nil for
// any other value.
func readsAsOption(what, value string) error {
	if strings.HasPrefix(value, "-") {
		return fmt.Errorf("invalid %s %q: it starts with \"-\"", what, value)
	}
	return nil
}

// Tag implements ShipRunner.
func (e ExecShipRunner) Tag(ctx context.Context, dir, tag, message string) error {
	if err := readsAsOption("tag name", tag); err != nil {
		return err
	}
	_, err := e.run(ctx, dir, "git", "tag", "-a", tag, "-m", message)
	return err
}

// ErrMainMoved is returned by Push when the remote's branch has commits that
// HEAD does not contain. Nothing is pushed then: the push would have to
// rewrite the remote, and the merge run must be rebased onto the new head.
var ErrMainMoved = errors.New("remote main moved")

// Push implements ShipRunner. It fetches the remote's branch first and
// refuses with ErrMainMoved unless that branch is an ancestor of HEAD. The
// push goes through the outgoing check (internal/git), which refuses when the
// project's check or the secret scan does not pass, and sends the checked
// object ids of the branch and the tag in one atomic push. It never forces, so
// it can only fast-forward the remote. A project with no remote skips the
// guard and fails at the push.
func (e ExecShipRunner) Push(ctx context.Context, dir, branch, tag string) error {
	return e.push(ctx, dir, "refs/heads/"+branch, "HEAD", branch, tag)
}

// PushCommit pushes exactly commit to the remote's branch, with the same
// guard, outgoing check and atomic tag push as Push.
func (e ExecShipRunner) PushCommit(ctx context.Context, dir, commit, branch, tag string) error {
	return e.push(ctx, dir, commit, commit, branch, tag)
}

func (e ExecShipRunner) push(ctx context.Context, dir, src, headRev, branch, tag string) error {
	m := &Merger{Dir: dir}
	remote := e.Remote
	if remote == "" {
		remote = "origin"
	}
	if err := git.CheckRemoteName(remote); err != nil {
		return fmt.Errorf("push %s: %w", branch, err)
	}
	if err := errors.Join(readsAsOption("branch name", branch), readsAsOption("commit", headRev)); err != nil {
		return err
	}
	if hasRemote, err := e.hasRemotes(ctx, m, dir); err != nil {
		return err
	} else if hasRemote {
		if err := e.checkFastForward(ctx, m, dir, remote, branch, headRev); err != nil {
			return err
		}
	}
	refs := []git.OutgoingRef{{Src: src, Dst: "refs/heads/" + branch}}
	if tag != "" {
		refs = append(refs, git.OutgoingRef{Src: "refs/tags/" + tag, Dst: "refs/tags/" + tag})
	}
	if res := git.PushCheckedRefs(ctx, dir, remote, refs, git.EnforcedScanPolicy()); res.Kind != "" {
		return fmt.Errorf("push %s to %s: %s: %s", branch, remote, res.Kind, redact(res.Reason))
	}
	return nil
}

// hasRemotes reports whether the repository at dir has any remote.
func (e ExecShipRunner) hasRemotes(ctx context.Context, m *Merger, dir string) (bool, error) {
	out, err := m.gitOK(ctx, dir, "remote")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// checkFastForward fetches branch from remote and returns ErrMainMoved,
// naming both heads, unless the fetched head is an ancestor of HEAD. A
// remote with no such branch has nothing to overwrite, so it passes.
func (e ExecShipRunner) checkFastForward(ctx context.Context, m *Merger, dir, remote, branch, headRev string) error {
	ls, err := m.gitOK(ctx, dir, "ls-remote", "--heads", remote, "refs/heads/"+branch)
	if err != nil {
		return fmt.Errorf("list %s on %s: %w", branch, remote, err)
	}
	fields := strings.Fields(ls)
	if len(fields) == 0 {
		return nil
	}
	remoteHead := fields[0]
	if !git.IsObjectID(remoteHead) {
		return fmt.Errorf("list %s on %s: git's answer does not start with a commit id", branch, remote)
	}
	if _, err := m.gitOK(ctx, dir, "fetch", "--quiet", remote, branch); err != nil {
		return fmt.Errorf("fetch %s from %s: %w", branch, remote, err)
	}
	head, err := m.gitOK(ctx, dir, "rev-parse", headRev)
	if err != nil {
		return err
	}
	head = strings.TrimSpace(head)
	res, err := m.git(ctx, dir, "merge-base", "--is-ancestor", remoteHead, head)
	if err != nil {
		return err
	}
	switch res.Code {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("%w: %s on %s is at %s, which HEAD (%s) does not contain; nothing was pushed",
			ErrMainMoved, branch, remote, remoteHead, head)
	default:
		return fmt.Errorf("check %s against HEAD: exit %d: %s", branch, res.Code, strings.TrimSpace(tail(res.Out, 500)))
	}
}

// Deploy implements ShipRunner. With no deploy setting it is skipped; else
// it runs the deploy sequence.
func (e ExecShipRunner) Deploy(ctx context.Context, dir string) (ShipResult, error) {
	c := e.DeployConfig
	if c.IsZero() {
		return ShipResult{Status: ShipSkipped, Note: "deploy is not configured, so nothing was deployed"}, nil
	}
	for _, line := range []string{c.BuildCommand, c.InstallCommand, c.RestartCommand, c.HealthCheck} {
		if CallsUnscopedTmuxKill(line) {
			return ShipResult{Status: ShipFailed, Note: "a deploy command calls an unscoped tmux kill and was not run"}, nil
		}
	}
	if e.NewDeploy == nil {
		return ShipResult{Status: ShipFailed, Note: "deploy is configured but no deploy runner is wired"}, nil
	}
	res, err := e.NewDeploy(dir, c).Run(ctx)
	if err != nil {
		return ShipResult{Status: ShipFailed, Note: "deploy did not finish: " + redact(err.Error())}, nil
	}
	switch res.Status {
	case deploy.StatusDeferred:
		return ShipResult{Status: ShipDeferred, Note: "deploy deferred: " + res.Reason}, nil
	case deploy.StatusFailed:
		return ShipResult{Status: ShipFailed, Note: "deploy failed: " + res.Reason}, nil
	case deploy.StatusSkipped:
		return ShipResult{Status: ShipSkipped, Note: res.Reason}, nil
	}
	return ShipResult{Status: ShipDone, Note: "deploy started: the daemon is restarting on the new build"}, nil
}

// Hook implements ShipRunner.
func (e ExecShipRunner) Hook(ctx context.Context, dir string, step Step) (string, error) {
	return e.run(ctx, dir, "sh", "-c", step.Command)
}

// FileIssue implements ShipRunner. It runs `gh issue create` with an
// argument list, never a shell string, and passes the body through a
// temporary file with --body-file.
func (e ExecShipRunner) FileIssue(ctx context.Context, dir, repo, title, body string) error {
	tmp, err := os.CreateTemp(dir, "issue-body-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, werr := tmp.WriteString(body); werr != nil {
		_ = tmp.Close()
		return werr
	}
	if cerr := tmp.Close(); cerr != nil {
		return cerr
	}
	_, err = e.run(ctx, dir, "gh", "issue", "create", "--repo", repo, "--title", title, "--body-file", name) // #nosec G204 -- fixed binary, arguments built here
	return err
}
