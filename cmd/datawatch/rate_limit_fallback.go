// The rate-limit fallback: when a session hits a rate limit, start the same
// work on the next profile in session.fallback_chain.

package main

import (
	"fmt"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/spendledger"
)

// fallbackSessions is how the fallback starts and saves the new session.
type fallbackSessions struct {
	start func(task, projectDir string, opts *session.StartOptions) (*session.Session, error)
	save  func(*session.Session) error
}

// rateLimitFallback is the manager's rate-limit fallback callback. reg reads the
// live LLM registry (nil before it is built: the kind defaults then apply);
// alert tells the operator about a session that was not moved.
func rateLimitFallback(cfg *config.Config, chain []string, reg useRegistry,
	alert func(sessionID string, n alertspkg.Notice), sessions fallbackSessions) func(*session.Session) {
	return func(sess *session.Session) {
		// Find which profile to use next
		currentProfile := sess.Profile
		nextIdx := 0
		if currentProfile != "" {
			for i, p := range chain {
				if p == currentProfile {
					nextIdx = i + 1
					break
				}
			}
		}
		if nextIdx >= len(chain) {
			fmt.Printf("[fallback] no more profiles in chain for session %s (exhausted %d profiles)\n", sess.ID, len(chain))
			return
		}
		profileName := chain[nextIdx]
		profile, ok := cfg.Profiles[profileName]
		if !ok {
			fmt.Printf("[fallback] profile %q not found in config\n", profileName)
			return
		}
		use := fallbackSessionUse(sess)
		if use != "" {
			ref := profile.Backend
			if ref == "" {
				ref = cfg.Session.LLMBackend
			}
			if ref == "" {
				ref = string(inference.KindClaudeCode)
			}
			if err := inference.CheckUse(reg(), ref, use); err != nil {
				msg := fmt.Sprintf("session %s was not moved to profile %q: %v", sess.ID, profileName, err)
				fmt.Printf("[fallback] %s\n", msg)
				alert(sess.FullID, alertspkg.ExternalNotice(alertspkg.LevelWarn, "Rate-limit fallback not started", msg))
				return
			}
		}
		fmt.Printf("[fallback] rate limit on %s, falling back to profile %q (backend: %s)\n", sess.ID, profileName, profile.Backend)
		// Start a new session with the fallback profile
		opts := &session.StartOptions{
			Backend: profile.Backend,
			Name:    sess.Name,
			Env:     profile.Env,
			OneShot: sess.OneShot, // inherit one-shot mode from the original session
			// Inherit the write scope too, so the fallback session's
			// automatic commit stays staged to the same directories
			// (auto-commit leak fix) instead of widening to `git add -A`.
			WriteScope: sess.WriteScope,
			// Retry/resume start keeps the original session's owner.
			PRDID:       sess.PRDID,
			TaskID:      sess.TaskID,
			StoryID:     sess.StoryID,
			AutomatonID: sess.AutomatonID,
			SpendRole:   sess.SpendRole,
			LaunchRole:  sess.LaunchRole,
			// The new session's own rate limit is checked the same way.
			ModelUse: string(use),
		}
		// A worker keeps the worker class and re-enters the queue at the head.
		opts.AdmitClass, opts.AdmitRestart = session.RestartAdmission(sess)
		newSess, err := sessions.start(sess.Task, sess.ProjectDir, opts)
		if err != nil {
			fmt.Printf("[fallback] failed to start fallback session: %v\n", err)
			return
		}
		newSess.FallbackOf = sess.FullID
		newSess.Profile = profileName
		_ = sessions.save(newSess)
		fmt.Printf("[fallback] started fallback session %s (profile: %s, backend: %s)\n", newSess.ID, profileName, profile.Backend)
	}
}

// fallbackSessionUse is the automated work sess was started for, or "" for an
// operator's own session. A record written before the use was stored says it by
// its spend role.
func fallbackSessionUse(sess *session.Session) inference.Use {
	if sess.ModelUse != "" {
		return inference.Use(sess.ModelUse)
	}
	switch sess.SpendRole {
	case spendledger.RoleWorker:
		return inference.UseTask
	case spendledger.RoleDecompose:
		return inference.UsePlan
	case spendledger.RoleVerification, spendledger.RoleGuardrail, spendledger.RoleRulesReview:
		return inference.UseCheck
	}
	return ""
}
