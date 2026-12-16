package autonomous

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func TestVerifyStable_HelperTextContent(t *testing.T) {
	got := VerificationScriptHelperText()
	for _, want := range []string{
		"git merge-base",
		"cumulative across stories",
		"the task's own files, the project's change log and documents, tests, and every file any story of the Automaton may touch",
		"gofmt",
		"whole package or directory",
		"#!/usr/bin/env bash",
		"run with bash",
		"CSS hex colours",
		"not to be preceded by `#`",
		"Never pipe into `grep -q`",
		"here-string",
		"only that story's own scripts",
		"single final_gate",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("helper text missing %q", want)
		}
	}
}

func TestVerifyStable_HelperTextBoundedAndGeneric(t *testing.T) {
	got := VerificationScriptHelperText()
	if verificationScriptHelperMaxBytes != 3200 {
		t.Errorf("helper size cap changed to %d; update this test with the reason", verificationScriptHelperMaxBytes)
	}
	if len(got) > verificationScriptHelperMaxBytes {
		t.Errorf("helper text %d bytes exceeds bound %d", len(got), verificationScriptHelperMaxBytes)
	}
	if regexp.MustCompile(`\bv?\d+\.\d+\.\d+\b`).MatchString(got) {
		t.Errorf("helper text must not contain a fixed release number: %q", got)
	}
	if regexp.MustCompile(`\b(BL|GH|SEC|HLLM)-?\d+\b|\bB\d{2,}\b`).MatchString(got) {
		t.Errorf("helper text must not contain a tracker id: %q", got)
	}
	for _, bad := range []string{"datawatch", "/home/", "dmz"} {
		if strings.Contains(strings.ToLower(got), bad) {
			t.Errorf("helper text must not name %q", bad)
		}
	}
}

// Source: docs/howto/automaton-verification-scripts.md, "1. The nine habits": the docs-sync habit is not in the planner's shared helper text.
func TestVerifyStable_HelperTextHasNoRulesOfOneProject(t *testing.T) {
	got := VerificationScriptHelperText()
	for _, bad := range []string{"sync-docs", "internal/server", "embedded", "how-to", "README", "locales", "parity", "registry", "HEAD main"} {
		if strings.Contains(got, bad) {
			t.Errorf("helper text given to every project contains %q", bad)
		}
	}
	var numbers []string
	for _, m := range regexp.MustCompile(`(?m)^(\d+)\. `).FindAllStringSubmatch(got, -1) {
		numbers = append(numbers, m[1])
	}
	if want := "6 7 8 9 10 11 12"; strings.Join(numbers, " ") != want {
		t.Errorf("helper rules are numbered %v, want %s", numbers, want)
	}
}

// Source: docs/howto/automaton-verification-scripts.md, "3. Compare against the merge base": `MAIN_BRANCH` when it is set, else the branch of `refs/remotes/origin/HEAD`, else `main`.
func TestVerifyStable_MergeBaseLinesUseTheProjectsDefaultBranch(t *testing.T) {
	m := &Manager{cfg: Config{}}
	prompt := m.verificationScriptSuffix(&PRD{ProjectDir: t.TempDir()})
	lines := regexp.MustCompile(`(?m)^b=.*\nbase=.*$`).FindString(prompt)
	if lines == "" {
		t.Fatalf("the planner prompt has no two shell lines that set the merge base:\n%s", prompt)
	}
	for _, tc := range []struct{ name, mainBranch, originHead, want string }{
		{"MAIN_BRANCH wins over origin HEAD", "release", "trunk", "release"},
		{"MAIN_BRANCH without a remote", "release", "", "release"},
		{"origin HEAD when MAIN_BRANCH is unset", "", "trunk", "trunk"},
		{"origin HEAD with a slash in the name", "", "team/stable", "team/stable"},
		{"main when neither is there", "", "", "main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			mbGit(t, dir, "init", "-q", "-b", "main")
			mbGit(t, dir, "commit", "-q", "--allow-empty", "-m", "on main")
			for _, b := range []string{"trunk", "team/stable", "release", "work"} {
				mbGit(t, dir, "checkout", "-q", "-b", b)
				mbGit(t, dir, "commit", "-q", "--allow-empty", "-m", "on "+b)
			}
			if tc.originHead != "" {
				mbGit(t, dir, "update-ref", "refs/remotes/origin/"+tc.originHead, tc.originHead)
				mbGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+tc.originHead)
			}
			c := exec.Command("bash", "-c", "set -euo pipefail\n"+lines+"\nprintf '%s' \"$base\"")
			c.Dir = dir
			for _, kv := range os.Environ() {
				if !strings.HasPrefix(kv, "MAIN_BRANCH=") {
					c.Env = append(c.Env, kv)
				}
			}
			if tc.mainBranch != "" {
				c.Env = append(c.Env, "MAIN_BRANCH="+tc.mainBranch)
			}
			out, err := c.CombinedOutput()
			if err != nil {
				t.Fatalf("the two lines failed: %v\n%s", err, out)
			}
			if want := mbGit(t, dir, "rev-parse", tc.want); string(out) != want {
				t.Errorf("merge base = %s, want %s (the tip of %s)", out, want, tc.want)
			}
		})
	}
}
