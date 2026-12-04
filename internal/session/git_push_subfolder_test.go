package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func unpushedBelow(t *testing.T, shape string) (bare, top, child string) {
	t.Helper()
	subfolderTestEnv(t)
	bare, top = setupBareClone(t)
	switch shape {
	case "home folder parent":
		t.Setenv("HOME", top)
	case "below a linked work copy":
		linked := filepath.Join(t.TempDir(), "linked")
		gitRunT(t, top, "worktree", "add", "-q", "--detach", linked)
		top = linked
	}
	addUnpushedWorkCommits(t, top)
	child = filepath.Join(top, "child")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	return bare, top, child
}

var plainSubfolderShapes = []string{"ordinary parent", "home folder parent", "below a linked work copy"}

func TestTeardownPushIsRefusedInAPlainSubfolder(t *testing.T) {
	for _, shape := range plainSubfolderShapes {
		t.Run(shape, func(t *testing.T) {
			bare, _, child := unpushedBelow(t, shape)
			mgr, sess, alerts := teardownManager(t, child)
			mgr.SetGitPushSettings(func() (string, string) { return "branch", "origin" })

			rep := mgr.pushUnpushedBeforeTeardown(sess)

			if rep.Attempted || rep.Pushed || !strings.Contains(rep.Reason, "push refused") || !strings.Contains(rep.Reason, "is a subfolder") {
				t.Errorf("report = %+v, want the subfolder refusal", rep)
			}
			if got := bareHead(t, bare, "work"); got != "" {
				t.Errorf("the parent's branch was sent: %q", got)
			}
			got, ok := mgr.store.Get(sess.FullID)
			if !ok || got.PushState != "not_pushed" || !strings.Contains(got.PushWarning, "is a subfolder") {
				t.Errorf("session = %+v, want not_pushed with the reason", got)
			}
			if len(*alerts) != 0 {
				t.Errorf("a deliberate refusal alerted: %q", *alerts)
			}
		})
	}
}

func TestPushOnCompleteIsRefusedInAPlainSubfolder(t *testing.T) {
	for _, shape := range plainSubfolderShapes {
		t.Run(shape, func(t *testing.T) {
			bare, top, child := unpushedBelow(t, shape)
			mgr, sess, alerts := teardownManager(t, child)
			mgr.SetGitPushSettings(func() (string, string) { return "branch", "origin" })

			mgr.pushAfterCommit(sess, localHead(t, top))

			if got := bareHead(t, bare, "work"); got != "" {
				t.Errorf("the parent's branch was sent: %q", got)
			}
			if sess.PushState != "not_pushed" || !strings.Contains(sess.PushWarning, "push refused") || !strings.Contains(sess.PushWarning, "is a subfolder") {
				t.Errorf("state %q, warning %q; want the subfolder refusal", sess.PushState, sess.PushWarning)
			}
			if len(*alerts) != 1 {
				t.Errorf("alerts = %q, want one", *alerts)
			}
		})
	}
}

func TestSubfolderWithNothingUnpushedStaysSilentAtTeardown(t *testing.T) {
	subfolderTestEnv(t)
	_, top := setupBareClone(t)
	child := filepath.Join(top, "child")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	mgr, sess, alerts := teardownManager(t, child)
	mgr.SetGitPushSettings(func() (string, string) { return "branch", "origin" })

	rep := mgr.pushUnpushedBeforeTeardown(sess)

	if rep != (PushReport{}) || sess.PushState != "" || sess.PushWarning != "" || len(*alerts) != 0 {
		t.Errorf("report %+v, state %q, warning %q, alerts %q; want nothing", rep, sess.PushState, sess.PushWarning, *alerts)
	}
}

func TestOneShotPushesFromAHomeFolderChosenAsTheTaskFolder(t *testing.T) {
	for _, path := range []string{"teardown", "push on complete"} {
		t.Run(path, func(t *testing.T) {
			subfolderTestEnv(t)
			bare, top := setupBareClone(t)
			t.Setenv("HOME", top)
			addUnpushedWorkCommits(t, top)
			mgr, sess, _ := teardownManager(t, top)
			mgr.SetGitPushSettings(func() (string, string) { return "branch", "origin" })

			if path == "teardown" {
				mgr.pushUnpushedBeforeTeardown(sess)
			} else {
				mgr.pushAfterCommit(sess, localHead(t, top))
			}

			if got, want := bareHead(t, bare, "work"), localHead(t, top); got != want || sess.PushState != "pushed" {
				t.Errorf("remote %q, state %q, warning %q; want %q pushed", got, sess.PushState, sess.PushWarning, want)
			}
		})
	}
}

// With the ceiling set git sees no repository below it, so teardown stays silent.
func TestTeardownPushHonoursGitCeiling(t *testing.T) {
	bare, top, child := unpushedBelow(t, "home folder parent")
	t.Setenv("GIT_CEILING_DIRECTORIES", top)
	mgr, sess, alerts := teardownManager(t, child)
	mgr.SetGitPushSettings(func() (string, string) { return "branch", "origin" })

	rep := mgr.pushUnpushedBeforeTeardown(sess)

	if got := bareHead(t, bare, "work"); got != "" {
		t.Errorf("the home repository's branch was sent: %q", got)
	}
	if rep.Attempted || sess.PushState != "" || len(*alerts) != 0 {
		t.Errorf("report %+v, state %q, alerts %q; want a silent skip", rep, sess.PushState, *alerts)
	}
}
