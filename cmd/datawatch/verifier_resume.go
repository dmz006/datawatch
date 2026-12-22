package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/config"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// Tasks can share a project folder, so the verdict file name carries the task it belongs to.
func verifierOutputName(taskID, hash string) string {
	return ".verify-output-" + taskID + "-" + hash + ".json"
}

// The hash is matched at its exact width so task "a" never matches the files of a task "a-test".
func verifierOutputGlob(taskID string) string {
	return verifierOutputName(taskID, strings.Repeat("[0-9a-f]", 16))
}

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
				return amgr.TaskFolder(prd, t), since
			}
		}
	}
	return "", time.Time{}
}

// A verdict file older than the task's current run belongs to an earlier attempt.
func newestVerifierOutput(dir, taskID string, since time.Time) string {
	matches, _ := filepath.Glob(filepath.Join(dir, verifierOutputGlob(taskID)))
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
	name := newestVerifierOutput(dir, taskID, since)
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

// Unreadable is not a finding about the work: an empty category would start content auto-fix.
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
			Issues:     []string{fmt.Sprintf("raw judge output (%d bytes): %s", len(content), truncate(content, 400))},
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
	var readFrom string
	relocate := func() (string, bool) {
		f := newestVerifierOutput(dir, taskID, since)
		if f == "" {
			return "", false
		}
		content, ok := autonomouspkg.PeekProjectFile(dir, f)
		if ok {
			readFrom = filepath.Join(dir, f)
		}
		return content, ok
	}
	content, _, err := waitOneShotJSONSession(ctx, cfg, prdID, name, "", "", dir,
		filepath.Join(dir, verifierOutputGlob(taskID)), timeout, sessionID, time.Now(), relocate)
	var verdict autonomouspkg.VerificationResult
	if err != nil {
		verdict = verifierSessionInfraResult(err)
	} else {
		verdict, _ = verdictFromVerifierReply(content)
	}
	if !amgr.ConsumeVerifierResult(prdID, taskID, verdict) {
		fmt.Printf("[%s] prd=%s task=%s verdict not applied (task no longer verifying)\n", name, prdID, taskID)
		return
	}
	if readFrom != "" {
		if rerr := autonomouspkg.RemoveJudgeOutputFile(readFrom); rerr != nil {
			fmt.Printf("[%s] prd=%s task=%s verdict file not removed: %v\n", name, prdID, taskID, rerr)
		}
	}
}
