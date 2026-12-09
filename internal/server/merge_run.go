// Merge run route: POST /api/autonomous/merge/run.
//
// It is the daemon's entry point to the merge pipeline. The route builds a
// mergepipeline.Runner for the project's work area, with the Manager
// as the recorder, so every step lands in "pipeline_runs" of
// GET /api/autonomous/merge. With no pipeline file and no daemon record the
// built-in default pipeline runs, which reproduces the merge helper script.
// The Runner lives in package mergepipeline because that package imports
// autonomous, so autonomous cannot import it back.

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/deploy"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/mergepipeline"
	"github.com/dmz006/datawatch/internal/workarea"
)

// mergeRunTimeout bounds one whole merge run. Each step has its own limit;
// this one leaves room for a project's checks, a long release test among them.
const mergeRunTimeout = 3 * time.Hour

// mergeLockSource is the optional Manager surface that supplies the
// repository merge lock. A Manager without it runs with no lock.
type mergeLockSource interface {
	MergeLocks() (*autonomous.MergeLocks, error)
}

// unavailableMergeLocks refuses every lock request when the lock store cannot
// be opened, so a run never proceeds unlocked because its store is broken.
type unavailableMergeLocks struct{ err error }

// Acquire implements mergepipeline.MergeLocker by refusing the lock.
func (u unavailableMergeLocks) Acquire(string, autonomous.MergeLockHolder) (autonomous.MergeLockStatus, error) {
	return autonomous.MergeLockStatus{}, fmt.Errorf("merge lock store unavailable: %w", u.err)
}

// Release implements mergepipeline.MergeLocker; nothing is ever held.
func (unavailableMergeLocks) Release(string, string) error { return nil }

// mergeCompleter adapts the confirmed landing record to
// mergepipeline.Completer, so the mark_completed hook records nothing the
// remote does not contain. It exposes no cancel or session call.
type mergeCompleter struct{ m mergepipeline.Landing }

// MarkCompleted implements mergepipeline.Completer. Recording a landing
// already recorded is a no-op.
func (c mergeCompleter) MarkCompleted(ctx context.Context, id, release, commit string, mergedAt time.Time) error {
	_, err := c.m.RecordMergeLanding(ctx, id, release, commit, mergedAt)
	return err
}

// The daemon's own Manager and API must carry the selection rule and the
// confirmed landing: newMergeRunner finds them by interface, and these lines
// stop the build if either loses one.
var (
	_ mergepipeline.Selection = (*autonomous.Manager)(nil)
	_ mergepipeline.Selection = (*autonomous.API)(nil)
	_ mergepipeline.Landing   = (*autonomous.Manager)(nil)
	_ mergepipeline.Landing   = (*autonomous.API)(nil)
	_ mergeAreaSource         = (*autonomous.Manager)(nil)
	_ mergeAreaSource         = (*autonomous.API)(nil)
)

type mergeAreaSource interface{ Areas() workarea.Areas }

func mergeArea(ctx context.Context, src interface{ MergeBaseRepo() string }, project string) (workarea.Area, error) {
	if a, ok := src.(mergeAreaSource); ok {
		return a.Areas().ForProject(ctx, project)
	}
	return mergeAreaAt(src.MergeBaseRepo(), project), nil
}

// mergeProjectOf is the project an Automaton belongs to; with none named, or
// none set on it, the project is the daemon's own repository.
func mergeProjectOf(src any, automaton, repo string) string {
	var p *autonomous.PRD
	switch st := src.(type) {
	case interface{ Store() *autonomous.Store }:
		p, _ = st.Store().GetPRD(automaton)
	case interface{ GetPRD(string) (any, bool) }:
		if raw, ok := st.GetPRD(automaton); ok && !isNilPRD(raw) {
			p, _ = toPRD(raw)
		}
	}
	if automaton != "" && p != nil && strings.TrimSpace(p.ProjectProfile) != "" {
		return strings.TrimSpace(p.ProjectProfile)
	}
	return filepath.Base(repo)
}

func mergeAreaAt(folder, project string) workarea.Area {
	return workarea.Area{Project: project, Place: workarea.Place{Machine: workarea.MachineLocal, Path: folder}}
}

// mergeRunner is the Manager surface the run route needs.
type mergeRunner interface {
	autonomous.MergeRunRecorder
	MergeBaseRepo() string
	MergeQuestionStore() *autonomous.QuestionStore
	// AppendTriageNote appends one annotation to the owning Automaton's
	// existing triage record, via the same note API the autonomous panel
	// already uses; the run route adds no note channel of its own.
	AppendTriageNote(prdID, source, text string) error
	// AlertSink is the daemon's operator alert callback, nil when the daemon
	// has not wired one — the same sender autonomous alerts use, so the
	// notify hook introduces no messaging channel of its own.
	AlertSink() alerts.Sink
}

// mergeRunBody is the POST body.
type mergeRunBody struct {
	// Project names the project for per-project settings; empty uses the
	// base name of the worktree base repo.
	Project  string   `json:"project"`
	Title    string   `json:"title"`
	Branches []string `json:"branches"`
	// Automaton names the Automaton the run belongs to (its PRD id). When
	// set, a failed post-ship hook is also written to that Automaton's
	// triage record as a triage note with source "post_ship"; when empty
	// the hook failures live on the merge run record alone.
	Automaton string `json:"automaton,omitempty"`
}

// mergeReconcileTimeout bounds one pass over the push journal.
const mergeReconcileTimeout = 5 * time.Minute

// newMergeRunner builds the Runner for one project from the operator's
// settings. Nothing here names a repository or path: the project directory is
// the work area's folder, and the version files, conflict policy
// and pipeline sources are autonomous.merge_pipeline settings. dataDir is the
// daemon data directory the record store lives under, resolved by the caller
// (Server.statePath on the request path).
func newMergeRunner(mr mergeRunner, cfg config.MergePipelineConfig, area workarea.Area, dataDir string, ship mergepipeline.ShipRunner, opts ...mergeRunnerOption) *mergepipeline.Runner {
	repo, project := area.Place.Path, area.Project
	var records *mergepipeline.RecordStore
	if rs, err := mergepipeline.NewRecordStore(dataDir); err == nil {
		records = rs
	}
	resolver := &mergepipeline.Resolver{
		Records:    records,
		ProjectDir: func(string) (string, bool) { return repo, true },
		Settings: func(p string) mergepipeline.Settings {
			return mergepipeline.Settings{
				FileName:          cfg.EffectiveFileName(p),
				SourceOrder:       cfg.EffectiveSourceOrder(p),
				FallbackOnBadFile: cfg.EffectiveFallbackOnBadFile(p),
			}
		},
	}
	runner := &mergepipeline.Runner{
		Dir: repo, Project: project, Resolver: resolver,
		VersionFiles: cfg.EffectiveVersionFiles(project),
		Ship:         ship,
		Recorder:     mr,
		PostShip:     postShipSettings(cfg),
		// The notify built-in delivers through the daemon's alert callback —
		// the same sender autonomous alerts use — not a new channel.
		Notifier: &mergeNotifier{sink: mr.AlertSink(), project: project},
		ConflictSettings: func() mergepipeline.ConflictSettings {
			s := mergepipeline.DefaultConflictSettings()
			// The same registry the settings view reads, so the view and a
			// run agree on whether the model policy can be used.
			policy, _, _ := cfg.ResolveConflictPolicy(project, mergeModelLookup(mr))
			s.Policy = mergepipeline.ConflictPolicy(policy)
			s.Mode = cfg.EffectiveConflictMode(project)
			s.ConfirmFirstN = cfg.EffectiveConflictConfirmFirstN(project)
			return s
		},
	}
	if sel, ok := mr.(mergepipeline.Selection); ok {
		runner.Selection = sel
	}
	if l, ok := mr.(mergepipeline.Landing); ok {
		runner.Landing = l
		runner.Completer = mergeCompleter{m: l}
	}
	if name := cfg.EffectiveConflictModel(project); name != "" {
		runner.Model = newConflictModel(mr, name)
	}
	// The counter and the pending confirmations live under the daemon data
	// directory. If either file cannot be read, it is left unwired: the count
	// reads as zero and a proposal that needs confirmation is asked about.
	if counter, err := mergepipeline.NewConflictCounter(dataDir); err != nil {
		log.Printf("[merge-pipeline] conflict counter unavailable, confirmations will be asked: %v", err)
	} else {
		runner.Counter = counter
	}
	if pending, err := mergepipeline.NewConfirmStore(dataDir); err != nil {
		log.Printf("[merge-pipeline] pending confirmations unavailable: %v", err)
	} else {
		runner.Pending = pending
	}
	if q := mr.MergeQuestionStore(); q != nil {
		runner.Questions = q
		// The gate reads the operator's answer through the same store that
		// raises its question, so an ask-mode run finds a yes it already
		// raised rather than raising a second one.
		runner.ReleaseAnswers = q
	}
	// Release gate wiring for this runner: the effective approval mode for
	// this release's size, resolved by the caller's settings. The size comes
	// from the same place the release-version step learns the version:
	// the pipeline bumps a patch, so a readable version is a patch release;
	// with no version file the size is unknown and the approval resolves to
	// ask rather than shipping.
	size := config.ReleaseSizePatch
	if len(runner.VersionFiles) == 0 {
		size = ""
	}
	runner.ReleaseSize = size
	runner.ReleaseApproval = cfg.EffectiveReleaseApproval(project, size)
	if src, ok := mr.(mergeLockSource); ok {
		if locks, err := src.MergeLocks(); err != nil {
			runner.Locks = unavailableMergeLocks{err: err}
		} else {
			runner.Locks = locks
		}
	}
	makeMergeRunSafe(runner, mr, cfg, project, dataDir)
	for _, o := range opts {
		if o == nil {
			continue
		}
		o(runner)
	}
	return runner
}

// withGitHosts gives the Runner the configured git.hosts and the repository's
// origin URL. When the origin belongs to one of the hosts, the post-ship steps
// that leave the machine (the parity issue) go through the git host facade;
// with no hosts configured, or no origin, the Runner is left exactly as built
// and keeps the ShipRunner (gh) path.
func withGitHosts(hosts []config.GitHostConfig) mergeRunnerOption {
	return func(r *mergepipeline.Runner) {
		if len(hosts) == 0 {
			return
		}
		out, err := git.Run(context.Background(), r.Dir, "remote", "get-url", "origin")
		remote := strings.TrimSpace(out)
		if err != nil || remote == "" {
			return
		}
		mirror := make([]git.GitHostConfig, 0, len(hosts))
		for _, h := range hosts {
			mirror = append(mirror, toGitHostCheckConfig(h))
		}
		r.Hosts = mirror
		r.RemoteURL = remote
	}
}

// gitHostsOption is the option for a request-path run.
func (s *Server) gitHostsOption() mergeRunnerOption {
	return withGitHosts(s.configuredGitHosts())
}

// handleAutonomousMergeRun serves POST /api/autonomous/merge/run. It runs the
// merge synchronously and answers with the recorded run. While
// autonomous.merge_deploy_run_enabled is off it answers 403 and does nothing. A step that fails
// answers 200 with "result":"failed" and the steps that ran, so the caller
// sees the record; only a request that could not start is an error status.
func (s *Server) handleAutonomousMergeRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.autonomousMgr == nil {
		http.Error(w, "autonomous disabled", http.StatusServiceUnavailable)
		return
	}
	if !s.fedCap(w, r, federation.CapAutonomousWrite) {
		return
	}
	if s.refuseMergeDeployRun(w, r, mergeRunSubject) {
		return
	}
	mr, ok := s.autonomousMgr.(mergeRunner)
	if !ok {
		http.Error(w, "Automaton merge unavailable", http.StatusServiceUnavailable)
		return
	}
	var body mergeRunBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	repo := mr.MergeBaseRepo()
	if repo == "" {
		http.Error(w, autonomous.ErrMergeNoBaseRepo.Error(), http.StatusServiceUnavailable)
		return
	}
	if b, paused := s.operatorPauseBlock(repo); paused {
		http.Error(w, b.Message(), http.StatusConflict)
		return
	}
	project := body.Project
	if project == "" {
		project = mergeProjectOf(mr, body.Automaton, repo)
	}
	area, err := mergeArea(r.Context(), mr, project)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	if area.Place.Path != repo {
		if b, paused := s.operatorPauseBlock(area.Place.Path); paused {
			http.Error(w, b.Message(), http.StatusConflict)
			return
		}
	}
	hold, err := daemonLandingGate.Shared(r.Context())
	if err != nil {
		http.Error(w, "gave up waiting for a deploy to finish: "+err.Error(), http.StatusConflict)
		return
	}
	defer hold.Release()

	ctx, cancel := context.WithTimeout(r.Context(), mergeRunTimeout)
	defer cancel()
	res, err := newMergeRunner(mr, s.mergePipelineConfig(), area, s.statePath(), s.mergeShipRunner(), s.planRecordsOption(), s.gitHostsOption(),
		withMergeSwitch(func() bool { return s.cfg != nil && s.cfg.Autonomous.MergeDeployRunEnabled }),
		withDeployAfterLanding(hold)).Run(ctx, mergepipeline.RunRequest{
		Title: body.Title, Branches: body.Branches, AutomatonID: body.Automaton,
	})
	if errors.Is(err, autonomous.ErrMergeLockHeld) {
		http.Error(w, res.Run.Reason, http.StatusConflict)
		return
	}
	if err == nil && body.Automaton != "" {
		writePostShipTriageNotes(mr, body.Automaton, res.Run)
	}
	out := map[string]any{"run": res.Run}
	if err != nil {
		out["error"] = err.Error()
	}
	writeJSONOK(w, out)
}

// mergeShipRunner is the Runner's Ship step for a run: the test override
// when set, the production runner otherwise.
func (s *Server) mergeShipRunner() mergepipeline.ShipRunner {
	if s.mergeShip != nil {
		return s.mergeShip
	}
	return deployShipRunner(s.statePath(), s.deployConfig(), s.restartSource())
}

// deployShipRunner is the production ShipRunner with the autonomous.deploy
// block wired in: an empty block skips the deploy step, a set one runs the
// deploy sequence with the daemon's session restart source.
func deployShipRunner(dataDir string, deployCfg config.DeployConfig, restart deploy.RestartSource) mergepipeline.ExecShipRunner {
	return mergepipeline.ExecShipRunner{
		DeployConfig: deployCfg,
		NewDeploy: func(dir string, c config.DeployConfig) *deploy.Runner {
			return newDeployRunner(dir, dataDir, c, restart)
		},
	}
}

// mergeNotifier delivers the notify built-in's message through the daemon's
// alert callback — the same sender autonomous alerts use — so the merge run
// route introduces no messaging channel of its own.
type mergeNotifier struct {
	sink    alerts.Sink
	project string
}

// Notify implements mergepipeline.Notifier.
func (n *mergeNotifier) Notify(_ context.Context, text string) error {
	if n.sink == nil {
		return errors.New("the daemon has no alert sink wired, so the notification was not sent")
	}
	n.sink(alerts.CodePipelineShipped.Notice(alerts.LevelInfo, n.project, text))
	return nil
}

// postShipSettings copies the operator's post-ship hook block into the
// Runner's shape, hook order preserved.
func postShipSettings(cfg config.MergePipelineConfig) mergepipeline.PostShipSettings {
	ps := cfg.EffectivePostShip()
	hooks := make([]mergepipeline.PostShipHook, 0, len(ps.Hooks))
	for i := range ps.Hooks {
		h := &ps.Hooks[i]
		hooks = append(hooks, mergepipeline.PostShipHook{Name: h.Name, Builtin: h.Builtin, Command: h.Command, Enabled: h.Enabled})
	}
	return mergepipeline.PostShipSettings{
		Enabled:             ps.Enabled,
		Hooks:               hooks,
		RegistryFile:        ps.RegistryFile,
		RegistryRowPattern:  ps.RegistryRowPattern,
		CompanionRepository: ps.CompanionRepository,
		IssueTitleTemplate:  ps.IssueTitleTemplate,
		NotifyTemplate:      ps.NotifyTemplate,
	}
}

// postShipFailedSteps are the failed post-ship hooks of a run, in run order.
func postShipFailedSteps(run autonomous.MergePipelineRun) []autonomous.MergeStepRun {
	var failed []autonomous.MergeStepRun
	for _, step := range run.Steps {
		if step.Source == "post_ship" && step.Result == autonomous.MergeStepFailed {
			failed = append(failed, step)
		}
	}
	return failed
}

// writePostShipTriageNotes appends one triage note per failed post-ship hook
// to the owning Automaton's triage record, so whoever reads the Automaton
// sees which hooks failed without opening the merge run record. A note that
// cannot be written (no triage record yet, for instance) is logged and never
// fails the run: the ship itself is already done.
func writePostShipTriageNotes(mr mergeRunner, automaton string, run autonomous.MergePipelineRun) {
	for _, step := range postShipFailedSteps(run) {
		text := fmt.Sprintf("post-ship hook %q failed", step.Step)
		if d := step.Detail; d != "" {
			text += ": " + d
		}
		if err := mr.AppendTriageNote(automaton, "post_ship", text); err != nil {
			log.Printf("[autonomous] automaton %s: triage note for failed post-ship hook %s: %v", automaton, step.Step, err)
		}
	}
}

// mergePipelineConfig returns the operator's autonomous.merge_pipeline block.
func (s *Server) mergePipelineConfig() config.MergePipelineConfig {
	if s.cfg == nil {
		return config.MergePipelineConfig{}
	}
	return s.cfg.Autonomous.MergePipeline.Clone()
}

// deployConfig returns the operator's autonomous.deploy block.
func (s *Server) deployConfig() config.DeployConfig {
	if s.cfg == nil {
		return config.DeployConfig{}
	}
	return s.cfg.Autonomous.Deploy.Clone()
}

// noFinalGateDrain reports no running final-gate task: the daemon has no
// final-gate counter to read yet, so the drain wait never blocks.
type noFinalGateDrain struct{}

func (noFinalGateDrain) RunningFinalGate(context.Context) (int, error) { return 0, nil }

// noRestartRecord records nothing about sessions or leases before a restart.
type noRestartRecord struct{}

func (noRestartRecord) RunningSessionIDs(context.Context) ([]string, error) { return nil, nil }
func (noRestartRecord) HeldLeaseCount(context.Context) (int, error)         { return 0, nil }

// newDeployRunner builds the deploy sequence Runner for dir.
func newDeployRunner(dir, data string, cfg config.DeployConfig, restart deploy.RestartSource) *deploy.Runner {
	if restart == nil {
		restart = noRestartRecord{}
	}
	return &deploy.Runner{
		Config: cfg, Dir: dir, DataDir: data,
		Cmd:     deploy.ExecCommandRunner{},
		Drain:   noFinalGateDrain{},
		Clock:   deploy.SystemClock{},
		Store:   deploy.FileStore{Path: filepath.Join(data, "deploy", "state.json")},
		Restart: restart,
	}
}
