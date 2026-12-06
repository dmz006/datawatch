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

const verifierOutputGlob = ".verify-output-*.json"

func wireVerifierResume(amgr *autonomouspkg.Manager, cfg *config.Config) {
	amgr.SetVerifierReattachFn(func(prdID, taskID, sessionID string) {
		go reattachVerifierWaiter(amgr, cfg, prdID, taskID, sessionID)
	})
	amgr.SetVerifierResultReader(func(prdID, taskID string) (*autonomouspkg.VerificationResult, bool) {
		return readPersistedVerifierVerdict(amgr, prdID, taskID)
	})
}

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

// A verdict file older than the task's current run belongs to an earlier attempt.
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

func readPersistedVerifierVerdict(amgr *autonomouspkg.Manager, prdID, taskID string) (*autonomouspkg.VerificationResult, bool) {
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
	res, ok := verdictFromVerifierReply(content)
	if !ok {
		return nil, false
	}
	return &res, true
}

func verdictFromVerifierReply(content string) (autonomouspkg.VerificationResult, bool) {
	parsed, err := parseVerifierReply(content)
	if err != nil {
		return autonomouspkg.VerificationResult{
			OK:         false,
			Severity:   "medium",
			Summary:    fmt.Sprintf("verifier judge returned %d bytes — its response could not be parsed as a verdict: %v", len(content), err),
			VerifiedAt: time.Now(),
			Category:   "invalid-response",
			RawJudge:   truncate(content, 16*1024),
		}, false
	}
	parsed.RawJudge = truncate(content, 16*1024)
	parsed.VerifiedAt = time.Now()
	return parsed, true
}

// No readable verdict must not leave the task verifying, so it becomes the live run's infra or invalid verdict.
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
	} else {
		verdict, _ = verdictFromVerifierReply(content)
	}
	if !amgr.ConsumeVerifierResult(prdID, taskID, verdict) {
		fmt.Printf("[%s] prd=%s task=%s verdict not applied (task no longer verifying)\n", name, prdID, taskID)
	}
}
