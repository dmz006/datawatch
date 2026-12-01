package session

// A shell datawatch itself started to run one command runs it and ends with the
// command's own result. Anything else that may have touched the shell makes it
// an open shell: the command is held with the reason, and never reads done.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/llm"
	"github.com/dmz006/datawatch/internal/llm/backends/shell"
)

const otTask = "make report > out.txt"

type otRig struct {
	m     *Manager
	f     *FakeTmux
	store *ScheduleStore
}

func newOTRig(t *testing.T) *otRig {
	t.Helper()
	t.Setenv("SHELL", "/bin/bash")
	m, f := newTestManagerWithFake(t)
	st, err := NewScheduleStore(filepath.Join(t.TempDir(), "schedule.json"))
	if err != nil {
		t.Fatal(err)
	}
	m.SetScheduleStore(st)
	m.SetOneTimeShellTiming(5*time.Millisecond, 1500*time.Millisecond)
	t.Cleanup(m.WaitBackground)
	return &otRig{m: m, f: f, store: st}
}

func otPrompt(dir string) string { return "datawatch:" + dir + "$ " }

func otLaunchLine(dir string) string {
	return "u@h:~$ cd '" + dir + "' && echo '# " + otTask + "' && PROMPT_COMMAND='' PS1='datawatch:\\w$ ' /bin/bash --norc"
}

func otProbe(dir string, after ...string) ShellProbe {
	lines := append([]string{otLaunchLine(dir), "# " + otTask}, after...)
	return ShellProbe{Width: 80, CursorX: len(otPrompt(dir)) % 80, Text: strings.Join(lines, "\n") + "\n\n\n"}
}

// otLog is the recorded output up to and including the fresh prompt.
func otLog(dir string) string {
	return otLaunchLine(dir) + "\r\n# " + otTask + "\r\n\x1b[?2004h" + otPrompt(dir)
}

// start opens a shell session whose prompt is not on the screen yet.
func (r *otRig) start(t *testing.T, opt StartOptions, backend llm.Backend) *Session {
	t.Helper()
	opt.Backend = "shell"
	if backend == nil {
		backend = shell.New("")
	}
	opt.BackendObj = backend
	opt.LaunchFn = func(_ context.Context, _, tmuxSession, projectDir, logFile string) error {
		r.f.SetShell(tmuxSession, otProbe(projectDir))
		return os.WriteFile(logFile, []byte(otLaunchLine(projectDir)+"\r\n"), 0o600)
	}
	sess, err := r.m.Start(context.Background(), otTask, "", t.TempDir(), &opt)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = r.m.Delete(sess.FullID, false) })
	return sess
}

func (r *otRig) oneShot(t *testing.T) *Session {
	return r.start(t, StartOptions{OneShot: true}, nil)
}

// showPrompt puts the new shell's prompt on screen and in the record.
func (r *otRig) showPrompt(t *testing.T, sess *Session) {
	t.Helper()
	r.f.SetShell(sess.TmuxSession, otProbe(sess.ProjectDir, otPrompt(sess.ProjectDir)))
	r.writeLog(t, sess, otLog(sess.ProjectDir))
}

func (r *otRig) writeLog(t *testing.T, sess *Session, s string) {
	t.Helper()
	if err := os.WriteFile(sess.LogFile, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

// typed lists what was typed into the session's terminal.
func (r *otRig) typed(sess *Session) (texts []string, enters int) {
	for _, c := range r.f.CallsSnapshot() {
		if c.Session != sess.TmuxSession {
			continue
		}
		switch c.Op {
		case "send-keys", "send-keys-settle", "send-keys-literal":
			if strings.Contains(c.Args[0], otTask) {
				texts = append(texts, c.Args[0])
			}
		case "enter":
			enters++
		}
	}
	return texts, enters
}

func (r *otRig) snap(sess *Session) Session {
	cur, _ := r.m.store.Get(sess.FullID)
	return r.m.store.Snapshot(cur)
}

func (r *otRig) held(sess *Session) []ScheduledCommand {
	var out []ScheduledCommand
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	for _, sc := range r.store.entries {
		if sc.SessionID == sess.FullID && sc.HeldSource == heldTaskSource {
			out = append(out, *sc)
		}
	}
	return out
}

func otWait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (r *otRig) waitTyped(t *testing.T, sess *Session) {
	t.Helper()
	otWait(t, "the command to be typed", func() bool {
		s := r.snap(sess)
		return s.OneTimeShell != nil && s.OneTimeShell.TypedAt != nil
	})
}

// assertHeld waits for the held entry and checks that nothing of the command
// was typed and run.
func (r *otRig) assertHeld(t *testing.T, sess *Session, reason string) ScheduledCommand {
	t.Helper()
	otWait(t, "the command to be held", func() bool { return len(r.held(sess)) > 0 })
	h := r.held(sess)[0]
	if h.State != SchedPending || h.RearmState != RearmStateWaitingInputBox || h.Command != otTask {
		t.Fatalf("held entry = %+v", h)
	}
	if !strings.Contains(h.LastError, reason) {
		t.Fatalf("held reason %q does not say %q", h.LastError, reason)
	}
	if texts, enters := r.typed(sess); len(texts) != 0 || enters != 0 {
		t.Fatalf("held, yet typed %q with %d Enter", texts, enters)
	}
	if st := r.snap(sess).State; st == StateComplete {
		t.Fatal("a command that has not run reads complete")
	}
	return h
}

func TestOneTimeShellRunsItsCommandOnce(t *testing.T) {
	r := newOTRig(t)
	sess := r.oneShot(t)
	time.Sleep(40 * time.Millisecond)
	if texts, _ := r.typed(sess); len(texts) != 0 {
		t.Fatalf("typed before the prompt was up: %q", texts)
	}
	r.showPrompt(t, sess)
	r.waitTyped(t, sess)
	time.Sleep(60 * time.Millisecond)
	texts, enters := r.typed(sess)
	if len(texts) != 1 || enters != 1 {
		t.Fatalf("typed %d times with %d Enter: %q", len(texts), enters, texts)
	}
	tok := r.snap(sess).OneTimeShell.Token
	if tok == "" || !strings.Contains(texts[0], tok) || !strings.Contains(texts[0], "/bin/bash") {
		t.Fatalf("typed line lacks this run's verdict: %q", texts[0])
	}
	if strings.Contains(texts[0], "DATAWATCH_FINISH_FILE") || strings.Contains(texts[0], "When you have fully completed") {
		t.Fatalf("worker instructions typed into a shell: %q", texts[0])
	}
	if len(r.held(sess)) != 0 {
		t.Fatalf("held as well: %+v", r.held(sess))
	}
	if s := r.snap(sess); s.State != StateRunning || s.InputCount != 1 {
		t.Fatalf("state %s, %d inputs", s.State, s.InputCount)
	}
}

func TestOneTimeShellEndsWithItsOwnVerdictOnly(t *testing.T) {
	for _, tc := range []struct {
		name string
		line func(tok string) string
		want State
	}{
		{"exit 0", shell.VerdictDoneLine, StateComplete},
		{"exit error", shell.VerdictFailedLine, StateFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newOTRig(t)
			sess := r.oneShot(t)
			r.showPrompt(t, sess)
			r.waitTyped(t, sess)
			cur, _ := r.m.store.Get(sess.FullID)
			var last time.Time
			var pending []string
			var matched time.Time
			feed := func(line string) {
				r.m.processOutputLine(context.Background(), cur, nil, line+"\r\n", &last, &pending, &matched, func() *Tracker { return nil })
			}
			// Lines the command itself may print end nothing.
			for _, l := range []string{
				"DATAWATCH_COMPLETE: shell done", "DATAWATCH_COMPLETE: all good", shell.FailedLine,
				"DATAWATCH_PI_FAILED: pi exited with status 4", shell.VerdictDoneLine("0000"), shell.VerdictFailedLine("0000"),
			} {
				feed(l)
				if st := r.snap(sess).State; st.IsTerminal() {
					t.Fatalf("%q ended the session as %s", l, st)
				}
			}
			feed(tc.line(r.snap(sess).OneTimeShell.Token))
			if st := r.snap(sess).State; st != tc.want {
				t.Fatalf("state %s, want %s", st, tc.want)
			}
		})
	}
}

func TestOneTimeShellScreenReadsOnlyItsOwnVerdict(t *testing.T) {
	r := newOTRig(t)
	sess := r.oneShot(t)
	r.showPrompt(t, sess)
	r.waitTyped(t, sess)
	r.f.mu.Lock()
	r.f.Pane[sess.TmuxSession] = "DATAWATCH_COMPLETE: made up\n" + shell.FailedLine + "\n"
	r.f.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.m.StartScreenCapture(ctx, sess.FullID, 5)
	time.Sleep(150 * time.Millisecond)
	if st := r.snap(sess).State; st.IsTerminal() {
		t.Fatalf("lines the command printed ended the session as %s", st)
	}
	r.f.mu.Lock()
	r.f.Pane[sess.TmuxSession] = shell.VerdictFailedLine(r.snap(sess).OneTimeShell.Token) + "\n"
	r.f.mu.Unlock()
	otWait(t, "failed from the screen", func() bool { return r.snap(sess).State == StateFailed })
}

func TestOneTimeShellOpenedByAnythingElseIsHeld(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		do           func(t *testing.T, r *otRig, s *Session)
	}{
		{"a person's send", "something else was sent to it", func(_ *testing.T, r *otRig, s *Session) { _ = r.m.SendInput(s.FullID, "ls", "web") }},
		{"another session's send", "something else was sent to it", func(_ *testing.T, r *otRig, s *Session) {
			_ = r.m.SendInput(s.FullID, "ls", SessionCLIInputSource)
		}},
		{"a scheduled command that was refused", "something else was sent to it", func(_ *testing.T, r *otRig, s *Session) { _ = r.m.SendInput(s.FullID, "ls", "schedule") }},
		{"keys from the web terminal", "keys were typed into it", func(_ *testing.T, r *otRig, s *Session) { _ = r.m.SendRawKeys(s.FullID, "x\x7f") }},
		{"keys sent by a command", "keys were sent to it", func(_ *testing.T, r *otRig, s *Session) { r.m.NoteOutsideInput(s.FullID, "keys were sent to it") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newOTRig(t)
			sess := r.oneShot(t)
			tc.do(t, r, sess)
			r.showPrompt(t, sess)
			r.assertHeld(t, sess, tc.reason)
		})
	}
}

func TestOneTimeShellNotProvenUntouchedIsHeld(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		set          func(p *ShellProbe, log *string, dir string)
	}{
		{"someone attached and left", "attached", func(p *ShellProbe, _ *string, _ string) { p.EverAttached = true }},
		{"unsent text", "unsent text", func(p *ShellProbe, _ *string, dir string) {
			*p = otProbe(dir, otPrompt(dir)+"rm -rf build")
		}},
		{"unsent text with the cursor at its start", "unsent text", func(p *ShellProbe, _ *string, dir string) {
			*p = otProbe(dir, otPrompt(dir)+"echo hi")
		}},
		{"unsent spaces", "unsent text", func(p *ShellProbe, _ *string, dir string) {
			*p = otProbe(dir, otPrompt(dir)+"   ")
		}},
		{"a command already ran", "unsent text, or something already ran", func(p *ShellProbe, _ *string, dir string) {
			*p = otProbe(dir, otPrompt(dir)+"ls", "a.txt", otPrompt(dir))
		}},
		{"typed and erased", "recorded output", func(_ *ShellProbe, log *string, _ string) { *log += "x\b\x1b[K" }},
		{"a command ran and the screen was cleared", "recorded output", func(_ *ShellProbe, log *string, dir string) {
			*log += "clear\r\n\x1b[H\x1b[2J\x1b[3J" + otPrompt(dir)
		}},
		{"Enter pressed", "recorded output", func(_ *ShellProbe, log *string, dir string) { *log += "\r\n" + otPrompt(dir) }},
		// While the new shell is still starting, the terminal itself echoes
		// what is typed, in front of the prompt that comes later.
		{"typed and erased before the prompt", "recorded output", func(_ *ShellProbe, log *string, dir string) {
			*log = otLaunchLine(dir) + "\r\n# " + otTask + "\r\nx\b \b\x1b[?2004h" + otPrompt(dir)
		}},
		{"typed and erased before the task note", "recorded output", func(_ *ShellProbe, log *string, dir string) {
			*log = otLaunchLine(dir) + "\r\nx\b \b# " + otTask + "\r\n\x1b[?2004h" + otPrompt(dir)
		}},
		{"typed before the prompt, still unsent", "unsent text", func(p *ShellProbe, _ *string, dir string) {
			*p = otProbe(dir, "half typed"+otPrompt(dir)+"half typed")
		}},
		{"the cursor is not after the prompt", "cursor", func(p *ShellProbe, _ *string, _ string) { p.CursorX = 3 }},
		{"copy mode", "copy mode", func(p *ShellProbe, _ *string, _ string) { p.InCopyMode = true }},
		{"no prompt", "no fresh shell prompt", func(p *ShellProbe, log *string, dir string) {
			*p, *log = otProbe(dir), otLaunchLine(dir)
		}},
		{"another prompt", "no fresh shell prompt", func(p *ShellProbe, _ *string, dir string) { *p = otProbe(dir, "sh-5.2$ ") }},
		{"the prompt is not in the record", "recorded output", func(_ *ShellProbe, log *string, _ string) { *log = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newOTRig(t)
			sess := r.oneShot(t)
			p, log := otProbe(sess.ProjectDir, otPrompt(sess.ProjectDir)), otLog(sess.ProjectDir)
			tc.set(&p, &log, sess.ProjectDir)
			r.writeLog(t, sess, log)
			r.f.SetShell(sess.TmuxSession, p)
			r.assertHeld(t, sess, tc.reason)
		})
	}
}

func TestOneTimeShellRedrawnPromptStillRuns(t *testing.T) {
	r := newOTRig(t)
	sess := r.oneShot(t)
	r.f.SetShell(sess.TmuxSession, otProbe(sess.ProjectDir, otPrompt(sess.ProjectDir)))
	// What bash writes when its window is resized.
	r.writeLog(t, sess, otLog(sess.ProjectDir)+"\r\x1b[K\r"+otPrompt(sess.ProjectDir)+"\x1b]0;title\x07")
	r.waitTyped(t, sess)
}

func TestOneTimeShellHeldWhereItCannotTell(t *testing.T) {
	t.Run("a pane shell that is not bash", func(t *testing.T) {
		r := newOTRig(t)
		t.Setenv("SHELL", "/usr/bin/zsh")
		sess := r.oneShot(t)
		r.showPrompt(t, sess)
		r.assertHeld(t, sess, "not bash")
	})
	t.Run("an encrypted record", func(t *testing.T) {
		r := newOTRig(t)
		r.m.encKey = make([]byte, 32)
		sess := r.oneShot(t)
		r.f.SetShell(sess.TmuxSession, otProbe(sess.ProjectDir, otPrompt(sess.ProjectDir)))
		r.assertHeld(t, sess, "--secure")
	})
	t.Run("a terminal that cannot be read", func(t *testing.T) {
		r := newOTRig(t)
		sess := r.oneShot(t)
		r.f.mu.Lock()
		delete(r.f.Shell, sess.TmuxSession)
		r.f.mu.Unlock()
		r.assertHeld(t, sess, "could not be read")
	})
}

// Text that turns up while the line is being typed stops the Enter.
func TestOneTimeShellOtherTextWhileTypingGetsNoEnter(t *testing.T) {
	r := newOTRig(t)
	sess := r.oneShot(t)
	r.f.NoEcho = true // the screen does not show exactly what was typed
	r.showPrompt(t, sess)
	otWait(t, "the command to be held", func() bool { return len(r.held(sess)) > 0 })
	if _, enters := r.typed(sess); enters != 0 {
		t.Fatalf("Enter pressed %d times", enters)
	}
	if h := r.held(sess)[0]; !strings.Contains(h.LastError, "Enter was not pressed") || h.State != SchedPending {
		t.Fatalf("held entry = %+v", h)
	}
}

func TestOneTimeShellHeldKeepsItsReasonAndIsNeverTyped(t *testing.T) {
	r := newOTRig(t)
	sess := r.oneShot(t)
	_ = r.m.SendRawKeys(sess.FullID, "x")
	r.showPrompt(t, sess)
	h := r.assertHeld(t, sess, "keys were typed into it")
	for i := 0; i < 3; i++ {
		sc, _ := r.store.Get(h.ID)
		if sent, _ := r.m.FireScheduled(r.store, sess.FullID, sc); sent {
			t.Fatal("a held command was typed")
		}
	}
	if got := r.assertHeld(t, sess, "keys were typed into it"); got.LastError != h.LastError {
		t.Fatalf("reason changed from %q to %q", h.LastError, got.LastError)
	}
}

func TestOneTimeShellTerminalGone(t *testing.T) {
	gone := func(r *otRig, s *Session) {
		_ = r.f.KillSession(s.TmuxSession)
		r.f.mu.Lock()
		delete(r.f.Pane, s.TmuxSession)
		r.f.mu.Unlock()
	}
	t.Run("held: failed, never complete", func(t *testing.T) {
		r := newOTRig(t)
		sess := r.oneShot(t)
		_ = r.m.SendRawKeys(sess.FullID, "x")
		r.showPrompt(t, sess)
		r.assertHeld(t, sess, "keys")
		gone(r, sess)
		r.m.reconcileSessions(context.Background())
		if s := r.snap(sess); s.State != StateFailed || !strings.Contains(s.EndNote, "never typed") {
			t.Fatalf("state %s, note %q", s.State, s.EndNote)
		}
		for _, h := range r.held(sess) {
			if h.State == SchedDone {
				t.Fatalf("held command reads done: %+v", h)
			}
		}
	})
	t.Run("typed, no result: failed", func(t *testing.T) {
		r := newOTRig(t)
		sess := r.oneShot(t)
		r.showPrompt(t, sess)
		r.waitTyped(t, sess)
		gone(r, sess)
		r.m.reconcileSessions(context.Background())
		if s := r.snap(sess); s.State != StateFailed || !strings.Contains(s.EndNote, "before the command reported") {
			t.Fatalf("state %s, note %q", s.State, s.EndNote)
		}
	})
	t.Run("result already recorded: that result", func(t *testing.T) {
		r := newOTRig(t)
		sess := r.oneShot(t)
		r.showPrompt(t, sess)
		r.waitTyped(t, sess)
		r.writeLog(t, sess, otLog(sess.ProjectDir)+"cmd\r\n"+shell.VerdictDoneLine(r.snap(sess).OneTimeShell.Token)+"\r\n")
		gone(r, sess)
		r.m.reconcileSessions(context.Background())
		if st := r.snap(sess).State; st != StateComplete {
			t.Fatalf("state %s", st)
		}
	})
}

// A result printed while datawatch was not looking is read from the record.
func TestOneTimeShellResultReadFromTheRecord(t *testing.T) {
	r := newOTRig(t)
	sess := r.oneShot(t)
	r.showPrompt(t, sess)
	r.waitTyped(t, sess)
	r.writeLog(t, sess, otLog(sess.ProjectDir)+"cmd\r\n"+shell.VerdictFailedLine(r.snap(sess).OneTimeShell.Token)+"\r\n")
	r.m.reconcileSessions(context.Background())
	if st := r.snap(sess).State; st != StateFailed {
		t.Fatalf("state %s", st)
	}
}

func TestOneTimeShellAfterARestart(t *testing.T) {
	r := newOTRig(t)
	now := time.Now()
	add := func(id string, ot OneTimeShell) *Session {
		s := &Session{ID: id, FullID: "testhost-" + id, TmuxSession: "cs-" + id, Hostname: "testhost", Task: otTask,
			BackendFamily: "shell", OneShot: true, State: StateWaitingInput, UpdatedAt: now, OneTimeShell: &ot}
		if err := r.m.SaveSession(s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	never := add("aa01", OneTimeShell{Token: "t1"})
	mid := add("aa02", OneTimeShell{Token: "t2", TypingAt: &now})
	ran := add("aa03", OneTimeShell{Token: "t3", TypingAt: &now, TypedAt: &now})
	for i := 0; i < 2; i++ {
		r.m.holdUntypedOneTimeShells()
	}
	for s, want := range map[*Session]string{never: "restarted before the command was typed", mid: "may or may not have run"} {
		h := r.held(s)
		if len(h) != 1 || h[0].State != SchedPending || !strings.Contains(h[0].LastError, want) {
			t.Fatalf("%s: %+v, want %q", s.ID, h, want)
		}
	}
	if len(r.held(ran)) != 0 {
		t.Fatalf("a command that was typed is held: %+v", r.held(ran))
	}
}

func TestSessionsThatAreNotOneTimeShells(t *testing.T) {
	for _, tc := range []struct {
		name    string
		opt     StartOptions
		backend llm.Backend
	}{
		{"an interactive shell", StartOptions{}, nil},
		{"a configured script", StartOptions{OneShot: true}, shell.New("/opt/run-task.sh")},
		{"an Automaton worker", StartOptions{OneShot: true, PRDID: "p1", TaskID: "t1"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newOTRig(t)
			sess := r.start(t, tc.opt, tc.backend)
			r.showPrompt(t, sess)
			time.Sleep(80 * time.Millisecond)
			if texts, _ := r.typed(sess); len(texts) != 0 || r.snap(sess).OneTimeShell != nil {
				t.Fatalf("treated as a one-time shell: %q %+v", texts, r.snap(sess).OneTimeShell)
			}
		})
	}
}

// Commands into a shell that is already open stay held and never read done.
func TestOpenShellStillHoldsEveryCommand(t *testing.T) {
	r := newOTRig(t)
	sess := r.start(t, StartOptions{}, nil)
	r.showPrompt(t, sess)
	sc, err := r.store.AddFull(AddOptions{SessionID: sess.FullID, Command: otTask, RunAt: time.Now().Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	if sent, _ := r.m.FireScheduled(r.store, sess.FullID, sc); sent {
		t.Fatal("typed into an open shell")
	}
	got, _ := r.store.Get(sc.ID)
	if got.State != SchedPending || got.RearmState != RearmStateWaitingInputBox || !strings.Contains(got.LastError, "shell session") {
		t.Fatalf("entry = %+v", got)
	}
	if texts, _ := r.typed(sess); len(texts) != 0 {
		t.Fatalf("typed %q", texts)
	}
}

// The one-time shell's own session still refuses every other automated send.
func TestOneTimeShellRefusesOtherAutomatedSendsAfterTyping(t *testing.T) {
	r := newOTRig(t)
	sess := r.oneShot(t)
	r.showPrompt(t, sess)
	r.waitTyped(t, sess)
	if err := r.m.SendInput(sess.FullID, "echo more", "schedule"); err == nil {
		t.Fatal("a later scheduled command was typed into the shell")
	}
}

// What the shell and the system write while starting is not typing.
// testdata/one_time_shell/startup.rec is the record of a real start up to the
// first prompt (bash 5, tmux 3.6, names made up): the launch line with its
// several-line note, redrawn by the outer shell as it echoes it.
func TestOneTimeShellStartUpOutputStillRuns(t *testing.T) {
	real, err := os.ReadFile(filepath.Join("testdata", "one_time_shell", "startup.rec"))
	if err != nil {
		t.Fatal(err)
	}
	r := newOTRig(t)
	sess := r.oneShot(t)
	dir := sess.ProjectDir
	r.f.SetShell(sess.TmuxSession, otProbe(dir, otPrompt(dir)))
	r.writeLog(t, sess, strings.ReplaceAll(string(real), "@DIR@", dir))
	r.waitTyped(t, sess)
}

// The same real start with keys typed and erased just before the prompt.
func TestOneTimeShellRealStartWithErasedKeysIsHeld(t *testing.T) {
	real, err := os.ReadFile(filepath.Join("testdata", "one_time_shell", "startup.rec"))
	if err != nil {
		t.Fatal(err)
	}
	r := newOTRig(t)
	sess := r.oneShot(t)
	dir := sess.ProjectDir
	log := strings.ReplaceAll(string(real), "@DIR@", dir)
	at := strings.LastIndex(log, "\x1b[?2004h")
	r.f.SetShell(sess.TmuxSession, otProbe(dir, otPrompt(dir)))
	r.writeLog(t, sess, log[:at]+"x\b \b"+log[at:])
	r.assertHeld(t, sess, "while it was starting")
}

// A handler told of the state change may send into the session at once. That
// must not wait on the lock the command was typed under.
func TestOneTimeShellStateHandlerMaySendAtOnce(t *testing.T) {
	r := newOTRig(t)
	sess := r.oneShot(t)
	sent := make(chan struct{}, 1)
	r.m.SetStateChangeHandler(func(s *Session, old State) {
		if old == StateWaitingInput {
			_ = r.m.SendInput(s.FullID, "echo from a handler", "schedule")
			sent <- struct{}{}
		}
	})
	cur, _ := r.m.store.Get(sess.FullID)
	r.m.store.Mutate(func() { cur.State = StateWaitingInput })
	r.showPrompt(t, sess)
	select {
	case <-sent:
	case <-time.After(4 * time.Second):
		t.Fatal("the handler's send never returned")
	}
}

// The store writes late. A daemon killed in that time must still know a
// one-time shell for one, and must know that it had started typing.
func TestOneTimeShellMarkerSurvivesAKill(t *testing.T) {
	t.Run("the session folder has it before anything is launched", func(t *testing.T) {
		r := newOTRig(t)
		var atLaunch string
		sess, err := r.m.Start(context.Background(), otTask, "", t.TempDir(), &StartOptions{
			Backend: "shell", BackendObj: shell.New(""), OneShot: true,
			LaunchFn: func(_ context.Context, _, tmuxSession, projectDir, logFile string) error {
				b, _ := os.ReadFile(filepath.Join(filepath.Dir(logFile), "session.json"))
				atLaunch = string(b)
				r.f.SetShell(tmuxSession, otProbe(projectDir))
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.m.Delete(sess.FullID, false) })
		if !strings.Contains(atLaunch, `"one_time_shell"`) {
			t.Fatalf("session.json at launch: %s", atLaunch)
		}
	})
	t.Run("typing is on disk before the first key", func(t *testing.T) {
		r := newOTRig(t)
		r.m.SetFlushInterval(time.Hour)
		sess := r.oneShot(t)
		onDisk := func() string {
			var all strings.Builder
			files, _ := filepath.Glob(filepath.Join(r.m.store.recordsDir(), "*"+sess.FullID+"*"))
			for _, f := range files {
				b, _ := os.ReadFile(f)
				all.Write(b)
			}
			return all.String()
		}
		if !strings.Contains(onDisk(), `"one_time_shell"`) {
			t.Fatalf("after the start the stored record lacks the marker: %q", onDisk())
		}
		atKey := make(chan string, 1)
		r.f.mu.Lock()
		r.f.onLiteral = func() { atKey <- onDisk() }
		r.f.mu.Unlock()
		r.showPrompt(t, sess)
		select {
		case got := <-atKey:
			if !strings.Contains(got, `"typing_at"`) {
				t.Fatalf("at the first key the stored record was %q", got)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("nothing was typed")
		}
		r.waitTyped(t, sess)
		otWait(t, "the typed time on disk", func() bool { return strings.Contains(onDisk(), `"typed_at"`) })
	})
}

// The other places that can end a session never take a one-time shell's word
// from a printed line or from its terminal being gone.
func TestOneTimeShellOtherEndings(t *testing.T) {
	t.Run("the finished one-shot sweep ignores a printed completion line", func(t *testing.T) {
		r := newOTRig(t)
		sess := r.oneShot(t)
		r.showPrompt(t, sess)
		r.waitTyped(t, sess)
		r.f.mu.Lock()
		r.f.Pane[sess.TmuxSession] = "DATAWATCH_COMPLETE: made up\n"
		r.f.mu.Unlock()
		if ended := r.m.ReapFinishedOneShots(); len(ended) != 0 || r.snap(sess).State.IsTerminal() {
			t.Fatalf("ended %v, state %s", ended, r.snap(sess).State)
		}
	})
	t.Run("the reconnect pass ends a gone one-time shell failed", func(t *testing.T) {
		r := newOTRig(t)
		sess := r.oneShot(t)
		_ = r.m.SendRawKeys(sess.FullID, "x")
		r.showPrompt(t, sess)
		r.assertHeld(t, sess, "keys")
		cur, _ := r.m.store.Get(sess.FullID)
		r.m.store.Mutate(func() { cur.TrackingDir = t.TempDir() })
		_ = r.f.KillSession(sess.TmuxSession)
		r.f.mu.Lock()
		delete(r.f.Pane, sess.TmuxSession)
		r.f.mu.Unlock()
		r.m.ReconnectBackends(func(*Session, *BackendState) {})
		if st := r.snap(sess).State; st != StateFailed {
			t.Fatalf("state %s", st)
		}
	})
}
