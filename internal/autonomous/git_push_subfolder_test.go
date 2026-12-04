package autonomous

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/git"
)

func TestAutomatonCompletionPushesNeedARealTop(t *testing.T) {
	paths := []struct {
		name string
		run  func(t *testing.T, m *Manager, prd *PRD) string
	}{
		{"push on complete", func(t *testing.T, m *Manager, prd *PRD) string {
			m.SetGitPushSettings(func() (string, string) { return "branch", "origin" })
			m.pushValidatedWork(prd, true)
			saved, ok := m.store.GetPRD(prd.ID)
			if !ok {
				t.Fatal("Automaton not stored")
			}
			return saved.Git.PushWarning
		}},
		{"pull request push", func(_ *testing.T, m *Manager, prd *PRD) string {
			provider := &fakeOpenPRProvider{}
			m.gitProviderFn = func(string) git.Provider { return provider }
			prd.Git.AutoPR, prd.Git.Provider, prd.Git.URL = true, "github", "https://github.com/o/r.git"
			m.handleWorktreeCompletion(prd)
			notes := []string{}
			for _, d := range prd.Decisions {
				if d.Kind == "git_pr_failed" {
					notes = append(notes, d.Note)
				}
			}
			if len(notes) > 0 && len(provider.calls) > 0 {
				t.Errorf("a pull request was opened after a refused push: %+v", provider.calls)
			}
			return strings.Join(notes, "\n")
		}},
		{"ship step", func(_ *testing.T, _ *Manager, prd *PRD) string {
			r := RunShipStep(context.Background(), prd.ProjectDir, prd.Git.Branch, ShipPolicy{
				Push: config.ChecksModeOn, Tag: config.ChecksModeOff, Remote: "origin", AtCompletion: true})
			if r.Err != nil {
				return r.Err.Error()
			}
			return ""
		}},
	}
	for _, p := range paths {
		for _, where := range []string{"Automaton work copy top", "plain subfolder"} {
			t.Run(p.name+"/"+where, func(t *testing.T) {
				top, branch, remote := gitCompletionFixture(t)
				sgit(t, top, "commit", "-q", "--allow-empty", "-m", "finished work")
				head := gitPushIn(t, top, "rev-parse", "HEAD")
				dir := top
				if where == "plain subfolder" {
					dir = filepath.Join(top, "child")
					if err := os.Mkdir(dir, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				m, err := NewManager(t.TempDir(), DefaultConfig(), nil)
				if err != nil {
					t.Fatal(err)
				}
				prd, err := m.CreatePRD("push from "+where, dir, "", "", "")
				if err != nil {
					t.Fatal(err)
				}
				prd.Git.Branch = branch
				if err := m.store.SavePRD(prd); err != nil {
					t.Fatal(err)
				}
				before := bareRefs(t, remote)

				recorded := p.run(t, m, prd)

				if where == "plain subfolder" {
					if after := bareRefs(t, remote); after != before {
						t.Errorf("the parent's branch was sent:\nbefore %q\nafter  %q", before, after)
					}
					if !strings.Contains(recorded, "push refused") || !strings.Contains(recorded, "is a subfolder") {
						t.Errorf("recorded %q, want the subfolder refusal", recorded)
					}
					return
				}
				if got := gitPushIn(t, remote, "rev-parse", "--verify", "refs/heads/"+branch); got != head {
					t.Errorf("remote branch %q, want %q", got, head)
				}
				if strings.Contains(recorded, "refused") {
					t.Errorf("refused at a real top: %q", recorded)
				}
			})
		}
	}
}
