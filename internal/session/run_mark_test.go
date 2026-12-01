// What a real launch of each backend prints is what datawatch takes as proof,
// and only with this run's own mark.

package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dmz006/datawatch/internal/llm"
	"github.com/dmz006/datawatch/internal/llm/backends/shell"
)

func TestOnlyThisRunsSuccessLineIsProof(t *testing.T) {
	pi := &Session{BackendFamily: "pi", RunToken: "feed0123"}
	script := &Session{BackendFamily: "shell", ScriptShell: true, RunToken: "feed0123"}
	for name, tc := range map[string]struct {
		sess             *Session
		line             string
		shown, succeeded bool
	}{
		"pi session ended, marked":     {pi, "DATAWATCH_COMPLETE: pi session ended [run feed0123]", true, true},
		"pi-prompt done, marked":       {pi, "DATAWATCH_COMPLETE: pi done [run feed0123]", true, true},
		"pi done, unmarked":            {pi, "DATAWATCH_COMPLETE: pi done", false, false},
		"pi done, another run's mark":  {pi, "DATAWATCH_COMPLETE: pi done [run 99]", false, false},
		"pi failed":                    {pi, "DATAWATCH_PI_FAILED: pi exited with status 4", true, false},
		"script done, marked":          {script, shell.VerdictDoneLine("feed0123"), true, true},
		"script failed, marked":        {script, shell.VerdictFailedLine("feed0123"), true, false},
		"script done, unmarked":        {script, "DATAWATCH_COMPLETE: shell done", false, false},
		"a pi started before upgrades": {&Session{BackendFamily: "pi-prompt"}, "DATAWATCH_COMPLETE: pi done", true, true},
	} {
		res, shown := resultIn(tc.sess, []string{tc.line})
		if shown != tc.shown || res.succeeded != tc.succeeded {
			t.Errorf("%s: shown=%v succeeded=%v, want %v %v", name, shown, res.succeeded, tc.shown, tc.succeeded)
		}
	}
	if got := ExtractCompletionSummary("DATAWATCH_COMPLETE: pi done [run feed0123]"); got != "pi done" {
		t.Errorf("summary %q, want the line without its run mark", got)
	}
}

// A folder with no record is judged from the session.json the launch left in
// it, so what proof needs must be in that file.
func TestASavedFolderReadsTheRunsOwnResult(t *testing.T) {
	mark := func(s Session) string { return llm.RunMark(s.RunToken) }
	runs := map[string]struct {
		backend string
		obj     llm.Backend
		result  func(live Session) string
		want    State
	}{
		"pi exit 0":        {"pi", nil, func(s Session) string { return "DATAWATCH_COMPLETE: pi session ended" + mark(s) }, StateComplete},
		"pi-prompt exit 4": {"pi-prompt", nil, func(Session) string { return piPromptFailOut }, StateFailed},
		"script exit 0": {"shell", shell.New("/opt/made-up/busy.sh"),
			func(s Session) string { return shell.VerdictDoneLine(s.RunToken) }, StateComplete},
		"typed shell exit 0": {"shell", shell.New(""),
			func(s Session) string { return shell.VerdictDoneLine(s.OneTimeShell.Token) }, StateComplete},
	}
	for name, run := range runs {
		t.Run(name, func(t *testing.T) {
			src, _, sess := startedRun(t, run.backend, StartOptions{OneShot: true, BackendObj: run.obj}, "working\r\n")
			live := src.store.Snapshot(sess)
			var saved Session
			if err := json.Unmarshal([]byte(readFolderFile(t, live.TrackingDir, "session.json")), &saved); err != nil {
				t.Fatal(err)
			}
			saved.LogFile, saved.TrackingDir = "", ""
			mgr, _ := newTestManagerWithFake(t)
			dir := seedFolder(t, mgr, saved, "working\r\n"+run.result(live)+"\r\n")
			finaliseFolders(t, mgr)
			if got := readFolderSession(t, dir); got.State != run.want {
				t.Fatalf("folder state=%s note=%q, want %s", got.State, got.EndNote, run.want)
			}
		})
	}
}

func TestASubprocessFolderSaysItIsOne(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	sess, err := mgr.Start(context.Background(), "exit 0", "", t.TempDir(), &StartOptions{Subprocess: true, OneShot: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := sess.TrackingDir
	otWait(t, "the subprocess to end", func() bool {
		s, ok := mgr.GetSession(sess.FullID)
		return ok && mgr.store.Snapshot(s).State == StateComplete
	})
	mgr.WaitBackground()
	if saved := readFolderSession(t, dir); !saved.Subprocess || saved.BackendFamily != "subprocess" {
		t.Fatalf("session.json: subprocess=%v family=%q", saved.Subprocess, saved.BackendFamily)
	}
}

// A restart can give an older record its run mark; its folder must hold it too.
func TestARestartSavesTheRunMarkInTheFolder(t *testing.T) {
	mgr, fake, sess := startedRun(t, "pi", StartOptions{OneShot: true}, "working\r\n")
	mgr.store.Mutate(func() { sess.RunToken = "" })
	if err := mgr.getTracker(sess.FullID).writeSessionJSON(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.EndSession(sess.FullID, EndReason{Caller: "test", Reason: "before a restart"}); err != nil {
		t.Fatal(err)
	}
	mgr.SetLLMBackend("pi", func(_ context.Context, _, tmuxSession, _, _ string) error {
		return fake.NewSessionWithSize(tmuxSession, 80, 24)
	})
	again, err := mgr.Restart(context.Background(), sess.FullID)
	if err != nil {
		t.Fatalf("Restart: %v", err)
	}
	t.Cleanup(mgr.WaitBackground)
	live := mgr.store.Snapshot(again)
	if saved := readFolderSession(t, live.TrackingDir); live.RunToken == "" || saved.RunToken != live.RunToken {
		t.Fatalf("record token %q, folder token %q", live.RunToken, saved.RunToken)
	}
}

// Records that had already ended before the upgrade carry no proof and keep
// their state when they are loaded.
func TestACompleteRecordLoadsAsItWas(t *testing.T) {
	mgr, _ := newTestManagerWithFake(t)
	path := filepath.Join(t.TempDir(), "sessions.json")
	old := `[{"id":"aa01","full_id":"testhost-aa01","state":"complete","backend_family":"pi"}]`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := mgr.Close(); err != nil {
		t.Fatal(err)
	}
	mgr.store = store
	got, ok := mgr.store.Get("testhost-aa01")
	if !ok || got.State != StateComplete {
		t.Fatalf("found=%v state=%v, want it left complete", ok, got)
	}
	if err := store.Save(got); err != nil || got.State != StateComplete {
		t.Fatalf("saved again: state=%s err=%v", got.State, err)
	}
}

func TestARestartMarksAnOlderScriptShell(t *testing.T) {
	script := shell.New("/opt/made-up/busy.sh")
	older := &Session{BackendFamily: "shell", OneShot: true, Task: "made-up task"}
	if proofRequired(older) {
		t.Fatal("an unmarked script shell keeps the earlier rule")
	}
	armRunResult(older, script)
	if !proofRequired(older) || older.RunToken == "" {
		t.Fatalf("script_shell=%v token=%q after a launch", older.ScriptShell, older.RunToken)
	}
}

func TestAPrintedLineCountsWhenTheProcessListCannotBeRead(t *testing.T) {
	mgr, sess := piPane(t, "pi-prompt", piMadeUpReport+"\n", piMadeUpReport+"\r\n", nil)
	mgr.paneProcsFn = func(string) (int, string, []paneProc, bool) { return 0, "", nil, false }
	mgr.ReapFinishedOneShots()
	if got := mgr.store.Snapshot(sess); got.State != StateComplete {
		t.Fatalf("state=%s, want complete", got.State)
	}
}
