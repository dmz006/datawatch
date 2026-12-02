// The independent reviewer's runs: a fresh one-shot Claude session for each
// request, in a folder of its own, read only through the reply it writes.

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/acceptance"
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/session"
)

const (
	reviewerBackendName = "claude-code"
	reviewerRunTimeout  = 30 * time.Minute
	reviewerRunsDir     = "acceptance-reviewer-runs"
	// Claude writes its transcript a moment after the run, so the model that
	// answered is read with a short wait.
	reviewerTranscriptWait = 10 * time.Second
)

type reviewerStart struct {
	Name, Backend, Model, Dir, OutputFile, Task string
	Timeout                                     time.Duration
}

type reviewerBackendDeps struct {
	cfg      *config.Config
	registry useRegistry
	start    func(ctx context.Context, s reviewerStart) (output, sessionID string, err error)
	// answered lists the models the run's own transcript shows answering.
	answered      func(sessionID string) []string
	backoff       *autonomouspkg.Backoff
	budgetBlocked func(llm string) (bool, string)
}

type reviewerBackend struct{ reviewerBackendDeps }

func newReviewerBackend(d reviewerBackendDeps) *reviewerBackend { return &reviewerBackend{d} }

// newDaemonReviewerBackend runs reviewer sessions through the one-shot session
// start every verifier and judge uses, so use limits, capacity and the burn
// guard apply to them as to any other check.
func newDaemonReviewerBackend(cfg *config.Config, lookup func(id string) (*session.Session, bool), reg useRegistry) *reviewerBackend {
	locate := session.DefaultTranscriptLocator("")
	d := reviewerBackendDeps{
		cfg: cfg, registry: reg, backoff: autonomousBackoff,
		start: func(ctx context.Context, s reviewerStart) (string, string, error) {
			type result struct {
				out, id string
				err     error
			}
			ch := make(chan result, 1)
			go func() {
				out, id, err := runOneShotJSONSessionCaptureID(cfg, "acceptance-review", s.Dir, s.Backend, s.Model, "",
					s.Name, s.Task, s.OutputFile, s.Name+".txt", s.Timeout, launchTags{Role: "judge", Kind: "review"})
				ch <- result{out, id, err}
			}()
			select {
			case r := <-ch:
				return r.out, r.id, r.err
			case <-ctx.Done():
				return "", "", ctx.Err()
			}
		},
		answered: func(sessionID string) []string {
			deadline := time.Now().Add(reviewerTranscriptWait)
			for {
				if sess, ok := lookup(sessionID); ok {
					if models := transcriptModels(locate(*sess)); len(models) > 0 {
						return models
					}
				}
				if time.Now().After(deadline) {
					return nil
				}
				time.Sleep(250 * time.Millisecond)
			}
		},
		budgetBlocked: func(llm string) (bool, string) {
			if autonomousBudget == nil {
				return false, ""
			}
			return autonomousBudget.Blocked(llm)
		},
	}
	return newReviewerBackend(d)
}

func (b *reviewerBackend) setting() string {
	return strings.ToLower(strings.TrimSpace(b.cfg.Acceptance.ReviewerModel))
}

// Held reports a usage back-off (which is also how the burn guard holds work)
// or a spent budget on the reviewer's backend.
func (b *reviewerBackend) Held() (string, time.Time, bool) {
	model := b.setting()
	if b.backoff != nil {
		if blocked, why := b.backoff.BlockedModel(reviewerBackendName, model); blocked {
			var until time.Time
			for _, e := range b.backoff.Live() {
				if e.Backend == reviewerBackendName && e.HoldsModel(model) {
					until = e.Until
				}
			}
			return why, until, true
		}
	}
	if b.budgetBlocked != nil {
		if blocked, why := b.budgetBlocked(reviewerBackendName); blocked {
			return why, time.Time{}, true
		}
	}
	return "", time.Time{}, false
}

// Run starts one fresh session. It never reuses an earlier run or output, and
// the model it reports is the one the run's transcript shows, which is empty
// when the transcript names none or more than one.
func (b *reviewerBackend) Run(ctx context.Context, req acceptance.ModelRequest) (acceptance.ModelAnswer, error) {
	model := strings.ToLower(strings.TrimSpace(req.Model))
	if err := acceptance.ValidateReviewerModel(model); err != nil {
		return acceptance.ModelAnswer{}, err
	}
	if why, _, held := b.Held(); held {
		return acceptance.ModelAnswer{}, fmt.Errorf("held for usage: %s", why)
	}
	if err := inference.CheckUse(b.registry(), reviewerBackendName, inference.UseCheck); err != nil {
		return acceptance.ModelAnswer{}, err
	}
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return acceptance.ModelAnswer{}, err
	}
	runID := hex.EncodeToString(raw)
	dir := filepath.Join(expandHome(b.cfg.DataDir), reviewerRunsDir, runID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return acceptance.ModelAnswer{}, err
	}
	defer os.RemoveAll(dir) //nolint:errcheck
	out := filepath.Join(dir, "reply.json")
	text, sessionID, err := b.start(ctx, reviewerStart{
		Name: "acceptance-review-" + runID, Backend: reviewerBackendName, Model: model, Dir: dir, OutputFile: out,
		Task:    req.Prompt + "\n\nDo NOT reply in chat. Write ONLY your reply, the single JSON object with no fences and no commentary, to this file:\n" + out,
		Timeout: reviewerRunTimeout,
	})
	answer := acceptance.ModelAnswer{RunID: runID, SessionID: sessionID, Text: text}
	if err != nil {
		return answer, err
	}
	if sessionID != "" && b.answered != nil {
		if models := b.answered(sessionID); len(models) == 1 {
			answer.Model = models[0]
		}
	}
	return answer, nil
}

// transcriptModels lists, without repeats, the models that wrote the
// assistant lines of a Claude Code transcript.
func transcriptModels(path string) []string {
	if path == "" {
		return nil
	}
	f, err := os.Open(path) // #nosec G304 -- the path comes from the session record's own transcript locator
	if err != nil {
		return nil
	}
	defer f.Close() //nolint:errcheck
	var models []string
	dec := json.NewDecoder(f)
	for {
		var line struct {
			Type    string `json:"type"`
			Message struct {
				Model string `json:"model"`
			} `json:"message"`
		}
		if dec.Decode(&line) != nil {
			return models
		}
		m := line.Message.Model
		if line.Type == "assistant" && m != "" && m != "<synthetic>" && !slices.Contains(models, m) {
			models = append(models, m)
		}
	}
}
