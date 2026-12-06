// Verifier resume (daemon side): see wireVerifierResume.

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/dmz006/datawatch/internal/config"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// verifierOutputGlob matches the verdict file a verifier session writes in the task folder.
const verifierOutputGlob = ".verify-output-*.json"

// wireVerifierResume installs the verifier waiter and verdict reader, once at daemon start.
func wireVerifierResume(amgr *autonomouspkg.Manager, cfg *config.Config) {
	amgr.SetVerifierReattachFn(func(prdID, taskID, sessionID string) {
		go reattachVerifierWaiter(amgr, cfg, prdID, taskID, sessionID)
	})
	amgr.SetVerifierResultReader(func(prdID, taskID string) (*autonomouspkg.VerificationResult, bool) {
		return readPersistedVerifierVerdict(amgr, cfg, prdID, taskID)
	})
}

// verifyingTaskDir returns the task's folder and when its current run started (zero if unknown).
func verifyingTaskDir(amgr *autonomouspkg.Manager, prdID, taskID string) (string, time.Time) {
	prd, ok := amgr.Store().SnapshotPRD(prdID)
	if !ok {
		return "", time.Time{}
	}
	for i := range prd.Story {
		for j := range prd.Story[i].Tasks {
			if t := &prd.Story[i].Tasks[j]; t.ID == taskID {
				var since time.Time
				if t.StartedAt != nil {
					since = *t.StartedAt
				}
				return autonomouspkg.ResolveTaskProjectDir(prd, t), since
			}
		}
	}
	return "", time.Time{}
}

// newestVerifierOutput returns the newest verdict file in dir written at or after since, or "".
func newestVerifierOutput(dir string, since time.Time) string {
	matches, _ := filepath.Glob(filepath.Join(dir, verifierOutputGlob))
	var best string
	var bestAt time.Time
	for _, m := range matches {
		fi, err := os.Stat(m)
		if err != nil || fi.ModTime().Before(since) {
			continue
		}
		if best == "" || fi.ModTime().After(bestAt) {
			best, bestAt = filepath.Base(m), fi.ModTime()
		}
	}
	return best
}

// readPersistedVerifierVerdict reads the verdict file the task's verifier left; an older run's is skipped.
func readPersistedVerifierVerdict(amgr *autonomouspkg.Manager, cfg *config.Config, prdID, taskID string) (*autonomouspkg.VerificationResult, bool) {
	dir, since := verifyingTaskDir(amgr, prdID, taskID)
	if dir == "" {
		return nil, false
	}
	name := newestVerifierOutput(dir, since)
	if name == "" {
		return nil, false
	}
	content, ok := autonomouspkg.PeekProjectFile(dir, name)
	if !ok {
		return nil, false
	}
	res, err := parseVerifierReply(content)
	if err != nil {
		return nil, false
	}
	res.RawJudge = truncate(content, 16*1024)
	res.VerifiedAt = time.Now()
	return &res, true
}

// reattachVerifierWaiter waits for the surviving verifier session and applies its verdict; no
// readable verdict becomes the infra or invalid-response verdict a live run returns.
func reattachVerifierWaiter(amgr *autonomouspkg.Manager, cfg *config.Config, prdID, taskID, sessionID string) {
	dir, since := verifyingTaskDir(amgr, prdID, taskID)
	name := verifierSessionNamePrefix + ":" + taskID
	timeout := verificationSessionTimeout(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	fmt.Printf("[%s] prd=%s re-attached to verifier session %s\n", name, prdID, sessionID)
	relocate := func() (string, bool) {
		if f := newestVerifierOutput(dir, since); f != "" {
			return autonomouspkg.PeekProjectFile(dir, f)
		}
		return "", false
	}
	content, _, err := waitOneShotJSONSession(ctx, cfg, prdID, name, "", "", dir,
		filepath.Join(dir, verifierOutputGlob), timeout, sessionID, time.Now(), relocate)
	var verdict autonomouspkg.VerificationResult
	if err != nil {
		verdict = verifierSessionInfraResult(err)
	} else if parsed, perr := parseVerifierReply(content); perr != nil {
		verdict = autonomouspkg.VerificationResult{
			OK:         false,
			Severity:   "medium",
			Summary:    fmt.Sprintf("verifier judge returned %d bytes — its response could not be parsed as a verdict: %v", len(content), perr),
			VerifiedAt: time.Now(),
			Category:   "invalid-response",
			RawJudge:   truncate(content, 16*1024),
		}
	} else {
		parsed.RawJudge = truncate(content, 16*1024)
		parsed.VerifiedAt = time.Now()
		verdict = parsed
	}
	if !amgr.ConsumeVerifierResult(prdID, taskID, verdict) {
		fmt.Printf("[%s] prd=%s task=%s verdict not applied (task no longer verifying)\n", name, prdID, taskID)
	}
}
