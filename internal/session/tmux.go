package session

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TmuxAPI is the subset of tmux operations the session Manager depends
// on. Extracted (BL89) so tests can substitute a FakeTmux without
// spawning real tmux server processes.
type TmuxAPI interface {
	NewSessionWithSize(name string, cols, rows int) error
	SessionExists(name string) bool
	SendKeys(session, keys string) error
	SendKeysWithSettle(session, keys string, settle time.Duration) error
	SendKeysLiteral(session, data string) error
	SendEnter(session string) error // a single Enter keypress, no text
	ResizePane(session string, cols, rows int) error
	WindowSize(session string) (cols, rows int, err error) // v8.37.3 — lets ResizeTmux skip a no-op resize
	CapturePaneVisible(session string) (string, error)
	CapturePaneLiveTail(session string) (string, error)              // v5.27.6 — state detection
	CapturePaneScrollback(session string, lines int) (string, error) // v8.20.11 — scrollback for one-shot completion
	CapturePaneANSI(session string) (string, error)
	PipeOutput(session, logFile string) error
	RepipeOutput(session, logFile string) error // BL263 / v6.11.9 — re-establish after daemon restart
	KillSession(name string) error
	SetEnvironment(session string, env map[string]string) error
	PaneTTY(session string) string
	PaneCommand(session string) string // foreground command of the pane — "" when unknown
	ListSessions(prefix string) ([]string, error)
	DisableAlternateScreen(session string) error
	PaneScreenState(session string) (alternateOn, inMode bool, err error)
	EnterCopyMode(session string) error
	SendPaneKeys(session string, keys ...string) error
	SendTrustPromptAccept(session string) error
}

// TmuxManager wraps tmux operations used by the session manager.
type TmuxManager struct {
	// enterChecks holds, by session, the check run on the live screen just
	// before an Enter is pressed there (startup_dialog_timing.go).
	enterChecks sync.Map
}

// NewSession creates a new detached tmux session with the given name.
// Starts at a conservative 80x24 default; the web client sends a resize_term
// message once xterm.js FitAddon computes the actual container dimensions.
// Starting wider than the web terminal causes escape-sequence content to wrap
// incorrectly when replayed in xterm.js (the #1 rendering bug).
// Returns an error if the session already exists or tmux fails.
func (t *TmuxManager) NewSession(name string) error {
	return t.NewSessionWithSize(name, 80, 24)
}

// NewSessionWithSize creates a detached tmux session at the given column/row size.
// aggressive-resize prevents tmux from inheriting attached client dimensions.
func (t *TmuxManager) NewSessionWithSize(name string, cols, rows int) error {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	return t.NewSessionWithPaneCommand(name, cols, rows, nil)
}

// PaneLauncher is the optional TmuxAPI extension the manager uses to start a
// session whose pane runs a given command (the scope-wrapped pane shell)
// instead of tmux's default shell.
type PaneLauncher interface {
	NewSessionWithPaneCommand(name string, cols, rows int, paneCmd []string) error
}

// PanePIDer is the optional TmuxAPI extension that reports a pane's PID, used
// by the watchdog fallback to find the process group to watch.
type PanePIDer interface {
	PanePID(session string) int
}

// NewSessionWithPaneCommand creates a detached tmux session like
// NewSessionWithSize. A non-empty paneCmd becomes the pane's command, built as
// one shell-quoted string after the tmux flags. Only the pane program is
// wrapped by the caller; the tmux invocation itself, and so the tmux server,
// is never placed inside a scope.
func (t *TmuxManager) NewSessionWithPaneCommand(name string, cols, rows int, paneCmd []string) error {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	colStr := fmt.Sprintf("%d", cols)
	rowStr := fmt.Sprintf("%d", rows)
	out, err := TmuxCommand(newSessionArgs(name, colStr, rowStr, paneCmd)...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if r := []rune(msg); len(r) > 500 {
			msg = string(r[:500])
		}
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	TmuxCommand("set-option", "-t", name, "aggressive-resize", "on").Run()     //nolint:errcheck
	TmuxCommand("resize-window", "-t", name, "-x", colStr, "-y", rowStr).Run() //nolint:errcheck
	return nil
}

// newSessionArgs builds the tmux new-session argument list.
func newSessionArgs(name, cols, rows string, paneCmd []string) []string {
	args := []string{"new-session", "-d", "-s", name, "-x", cols, "-y", rows}
	if len(paneCmd) > 0 {
		args = append(args, shellJoin(paneCmd))
	}
	return args
}

// shellJoin quotes each word for a POSIX shell and joins them with spaces.
func shellJoin(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}

// PanePID returns the PID of the first pane's process, or 0 on any error.
func (t *TmuxManager) PanePID(session string) int {
	out, err := TmuxCommand("list-panes", "-t", session, "-F", "#{pane_pid}").Output()
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0]))
	return pid
}

// SendTrustPromptAccept accepts Claude Code's workspace-trust TUI dialog.
// claude renders the preselected option with the ❯ cursor on the same line.
// In some builds the accept option is preselected, where a plain Enter confirms
// it and "Down Enter" exits claude; in others, 2.1.332 among them, "No, exit"
// is preselected and a Down is needed first. The live screen is read to see
// which, and Enter is pressed only while it shows the cursor staying on the
// accept option: a dialog that has just appeared is drawn again with the
// cursor back where it began, undoing a Down sent too early. Nothing is typed
// when the trust dialog is not on the screen.
func (t *TmuxManager) SendTrustPromptAccept(session string) error {
	read := func() (startupScreen, bool) {
		pane, err := t.CapturePaneLiveTail(session)
		if err != nil {
			return startupScreen{}, false
		}
		d, ok := readStartupScreen(pane)
		return d, ok && d.action.Kind == StartupDialogTrustFolder
	}
	// stays reports that the cursor is on the accept option at every reading
	// for the hold time, the last one just before the return.
	stays := func() bool {
		for end := time.Now().Add(startupCursorHold); ; time.Sleep(startupSettlePoll) {
			if d, ok := read(); !ok || !cursorAccepts(d) {
				return false
			}
			if !time.Now().Before(end) {
				return true
			}
		}
	}
	d, shown := read()
	if !shown {
		return errStartupNotSettled
	}
	if cursorAccepts(d) {
		if !stays() {
			return errStartupEnterHeld
		}
		return TmuxCommand("send-keys", "-t", session, "Enter").Run()
	}
	if err := TmuxCommand("send-keys", "-t", session, "Down").Run(); err != nil {
		return err
	}
	for end := time.Now().Add(startupCursorWait); ; time.Sleep(startupSettlePoll) {
		if d, ok := read(); ok && cursorAccepts(d) {
			break
		}
		if !time.Now().Before(end) {
			return errStartupEnterHeld
		}
	}
	if !stays() {
		return errStartupEnterHeld
	}
	return TmuxCommand("send-keys", "-t", session, "Enter").Run()
}

// DisableAlternateScreen turns off tmux's alternate-screen feature for a session's
// window. This prevents programs (like TUI apps) from entering the alternate screen
// buffer, so all output lands on the main screen and tmux scrollback works normally.
// Used for opencode sessions where the TUI would otherwise hide output from scrollback.
func (t *TmuxManager) DisableAlternateScreen(session string) error {
	return TmuxCommand("set-window-option", "-t", session, "alternate-screen", "off").Run()
}

func (t *TmuxManager) PaneScreenState(session string) (alternateOn, inMode bool, err error) {
	out, err := TmuxCommand("display-message", "-p", "-t", session, "#{alternate_on} #{pane_in_mode}").Output()
	if err != nil {
		return false, false, err
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		return false, false, fmt.Errorf("tmux screen state: unexpected answer %q", strings.TrimSpace(string(out)))
	}
	return fields[0] == "1", fields[1] == "1", nil
}

func (t *TmuxManager) EnterCopyMode(session string) error {
	return TmuxCommand("copy-mode", "-t", session).Run()
}

func (t *TmuxManager) SendPaneKeys(session string, keys ...string) error {
	return TmuxCommand(append([]string{"send-keys", "-t", session}, keys...)...).Run()
}

// SessionExists reports whether a tmux session with the given name exists.
func (t *TmuxManager) SessionExists(name string) bool {
	err := TmuxCommand("has-session", "-t", name).Run()
	return err == nil
}

// SessionGone reports true only when a running tmux server answers that the
// session does not exist. Any other failure (no server, wrong socket directory,
// tmux not runnable) is not evidence, and reports false.
func (t *TmuxManager) SessionGone(name string) bool {
	if name == "" {
		return false
	}
	out, err := TmuxCommand("has-session", "-t", name).CombinedOutput()
	return err != nil && strings.Contains(string(out), "can't find session")
}

// SocketPath returns the socket of the running tmux server these commands
// reach, as that server reports it, or "" when none answers.
func (t *TmuxManager) SocketPath() string {
	out, err := TmuxCommand("display-message", "-p", "#{socket_path}").Output()
	if err != nil {
		return ""
	}
	path := strings.TrimSpace(string(out))
	if !filepath.IsAbs(path) {
		return ""
	}
	return path
}

// trimTrailingNewlines strips trailing \r and \n bytes. Callers of
// tmux send-keys that follow text with an explicit "Enter" keypress
// must first strip any trailing newline in the payload itself,
// otherwise claude-code, ink, and other bracketed-paste TUIs see the
// trailing \n as a "newline inside input" (they stay in multi-line
// compose mode) and the following explicit Enter then adds a second
// blank line instead of submitting. The operator then has to press
// Enter again manually for execution to start.
func trimTrailingNewlines(s string) string {
	for len(s) > 0 {
		c := s[len(s)-1]
		if c != '\n' && c != '\r' {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}

// defaultSendSettle is the small delay between the -l literal text
// push and the explicit Enter keypress. Without it, bracketed-paste
// TUIs (claude-code, ink, opencode, any Textual app) often fold the
// Enter into the paste event and the operator has to press Enter a
// second time manually (bug B34, v4.0.4). The value is small enough
// to be imperceptible for interactive use but large enough to win
// the race against every TUI I've tested.
const defaultSendSettle = 120 * time.Millisecond

// tmuxSendChunk is the max bytes per send-keys -l call. tmux rejects
// commands above ~16 KB with "command too long"; 8 KB is a safe bound.
const tmuxSendChunk = 8192

// SendKeys sends keystrokes to a tmux session followed by Enter.
// Trailing newlines in `keys` are stripped before the explicit Enter
// is appended, and the push is always split into two tmux calls
// (literal text, then Enter) with a small settle between them so
// modern TUIs accept the Enter as "submit" rather than "newline
// inside input". Equivalent to SendKeysWithSettle(session, keys,
// defaultSendSettle).
func (t *TmuxManager) SendKeys(session, keys string) error {
	return t.SendKeysWithSettle(session, keys, defaultSendSettle)
}

// SendKeysWithSettle (B30) splits the text push and the Enter into
// two tmux calls with a settle delay between them. Fixes TUIs that
// start accepting input slightly after their prompt state transition
// fires, where the single-call form landed the text but the Enter
// was swallowed as part of the prompt's bracketed-paste/raw-mode
// setup.
//
// Trailing newlines in `keys` are stripped — the -l literal send
// would otherwise land the \n inside the TUI's input buffer, and the
// later explicit Enter would merely add a blank line.
//
// settle <= 0 is clamped to defaultSendSettle so the two-step pattern
// always runs; the previous "fall back to single-call" branch caused
// the B34 extra-Enter regression against modern TUIs.
// interChunkDelay is the pause between consecutive send-keys -l chunk
// calls for a multi-chunk payload. Found live 2026-10-11: a ~160KB
// decompose prompt (BL406's rules_file/context_file content, never
// this large before that fix) split into ~20 chunks at the old flat
// 10ms spacing corrupted claude-code's own input rendering (its
// bracketed-paste coalescing couldn't keep up with 20 back-to-back
// writes that close together) and the trailing Enter landed on a
// terminal state that wasn't actually ready to accept it as "submit" —
// the session sat forever showing ~13 unexpanded "[Pasted text #N]"
// placeholders on the input line instead of running. This chunking
// path had zero prior test coverage (every existing SendKeysWithSettle
// test uses a payload under one chunk).
const interChunkDelay = 30 * time.Millisecond

// maxTrailingSettle caps how long settleForChunks will ever wait, so a
// pathologically large payload doesn't stall session startup for an
// unreasonable amount of real time.
const maxTrailingSettle = 2 * time.Second

// settleForChunks scales the pre-Enter settle with how many chunks were
// actually sent: each additional chunk is one more burst of input the
// receiving TUI has to finish reconciling before a bare Enter can be
// trusted to mean "submit" rather than "still mid-paste." A single-chunk
// payload (the common case — every send before today's large rules/
// context injection) is untouched: it still gets exactly `settle`.
func settleForChunks(settle time.Duration, numChunks int) time.Duration {
	if numChunks <= 1 {
		return settle
	}
	extra := time.Duration(numChunks-1) * 60 * time.Millisecond
	total := settle + extra
	if total > maxTrailingSettle {
		return maxTrailingSettle
	}
	return total
}

func (t *TmuxManager) SendKeysWithSettle(session, keys string, settle time.Duration) error {
	return t.sendKeysSettled(session, keys, settle, nil)
}

// SendKeysGuarded is SendKeysWithSettle for input the daemon types on its
// own: after the text and before any Enter the pane is re-read, and when veto
// matches, Enter is not pressed and ErrPromptOnScreen is returned.
func (t *TmuxManager) SendKeysGuarded(session, keys string, settle time.Duration, veto func(pane string) bool) error {
	return t.sendKeysSettled(session, keys, settle, veto)
}

func (t *TmuxManager) sendKeysSettled(session, keys string, settle time.Duration, veto func(pane string) bool) error {
	if settle <= 0 {
		settle = defaultSendSettle
	}
	keys = trimTrailingNewlines(keys)
	sent := keys
	// Chunk large inputs: tmux rejects send-keys -l arguments above ~16 KB.
	numChunks := (len(keys) + tmuxSendChunk - 1) / tmuxSendChunk
	for len(keys) > 0 {
		chunk := keys
		if len(chunk) > tmuxSendChunk {
			chunk = keys[:tmuxSendChunk]
		}
		keys = keys[len(chunk):]
		if err := TmuxCommand("send-keys", "-t", session, "-l", chunk).Run(); err != nil {
			return err
		}
		if len(keys) > 0 {
			time.Sleep(interChunkDelay)
		}
	}
	time.Sleep(settleForChunks(settle, numChunks))
	return submitUnlessVetoed(t, session, sent, veto)
}

// SendEnter presses Enter once in the tmux session, with no text. While a
// check is set for the session, the live screen is read first and Enter is
// pressed only if the check passes.
func (t *TmuxManager) SendEnter(session string) error {
	if check, set := t.enterChecks.Load(session); set {
		pane, err := t.CapturePaneLiveTail(session)
		if err != nil || !check.(func(string) bool)(pane) {
			return errStartupEnterHeld
		}
	}
	return TmuxCommand("send-keys", "-t", session, "Enter").Run()
}

// SendText sends text to a tmux session without pressing Enter.
func (t *TmuxManager) SendText(session, text string) error {
	return TmuxCommand("send-keys", "-t", session, text, "").Run()
}

// ResizePane resizes a tmux pane to match the web terminal dimensions.
func (t *TmuxManager) ResizePane(session string, cols, rows int) error {
	return TmuxCommand("resize-window", "-t", session,
		"-x", fmt.Sprintf("%d", cols), "-y", fmt.Sprintf("%d", rows)).Run()
}

// WindowSize returns a tmux window's current width/height, so callers can
// skip a redundant ResizePane call. v8.37.3 — every client connection
// (PWA, Android/Android Auto) unconditionally sends resize_term on open
// with whatever size its own viewport fits to; ResizeTmux previously
// called ResizePane every time regardless of whether the size actually
// changed. tmux genuinely reflows pane content on ANY resize-window call
// (even a same-size one, since the TUI just sees a fresh SIGWINCH and
// repaints), and StartScreenCapture's next poll sees that reflow as
// "content changed" — incorrectly firing MarkChannelEvent(EventRunning)
// and flipping a WaitingInput session to Running purely from opening it
// on a device with (or without) a different screen size than whoever
// last viewed it.
func (t *TmuxManager) WindowSize(session string) (cols, rows int, err error) {
	out, err := TmuxCommand("display-message", "-t", session, "-p",
		"#{window_width} #{window_height}").Output()
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("unexpected tmux display-message output: %q", out)
	}
	cols, _ = strconv.Atoi(fields[0])
	rows, _ = strconv.Atoi(fields[1])
	return cols, rows, nil
}

// CapturePaneLiveTail (v5.27.6 — BL211) captures the live bottom of the
// pane regardless of tmux copy-mode (scrollback browsing). State
// detection MUST use this — operators scrolling up otherwise put the
// daemon's prompt/completion checks on stale content and the session
// stays in `running` even after claude prints "✻ Crunched for Xm" and
// waits.  PWA display continues using CapturePaneVisible because the
// operator-friendly scroll behaviour is the right shape for that path.
func (t *TmuxManager) CapturePaneLiveTail(session string) (string, error) {
	out, err := TmuxCommand("capture-pane", "-e", "-p", "-t", session).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// CapturePaneScrollback (v8.20.11) captures the last `lines` lines of pane
// output INCLUDING scrollback history. Used for DATAWATCH_COMPLETE: detection
// on one-shot TUI sessions where the completion marker may have been pushed
// above the visible area by a progress animation before the watcher fired.
func (t *TmuxManager) CapturePaneScrollback(session string, lines int) (string, error) {
	out, err := TmuxCommand("capture-pane", "-e", "-p", "-S", fmt.Sprintf("-%d", lines), "-t", session).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// CapturePaneVisible captures the visible pane content with ANSI escape sequences
// preserved. In tmux copy-mode (scrollback browsing), captures the scrolled view
// by using the scroll_position offset; otherwise captures the current visible pane.
func (t *TmuxManager) CapturePaneVisible(session string) (string, error) {
	// Check if pane is in copy-mode (scrollback browsing)
	modeOut, _ := TmuxCommand("display-message", "-t", session, "-p", "#{pane_in_mode} #{scroll_position} #{pane_height}").Output()
	fields := strings.Fields(string(modeOut))
	if len(fields) == 3 && fields[0] == "1" {
		// In copy-mode — capture the scrolled view using offset
		scrollPos := fields[1]
		height := fields[2]
		sp, _ := strconv.Atoi(scrollPos)
		h, _ := strconv.Atoi(height)
		if sp > 0 && h > 0 {
			start := fmt.Sprintf("%d", -sp)
			end := fmt.Sprintf("%d", -sp+h-1)
			out, err := TmuxCommand("capture-pane", "-e", "-p", "-S", start, "-E", end, "-t", session).Output()
			if err != nil {
				return "", err
			}
			return string(out), nil
		}
	}
	// Normal mode — capture visible pane
	out, err := TmuxCommand("capture-pane", "-e", "-p", "-t", session).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// CapturePaneANSI captures the full pane content including scrollback with ANSI preserved.
// Used for state detection and initial snapshot (includes all history).
func (t *TmuxManager) CapturePaneANSI(session string) (string, error) {
	out, err := TmuxCommand("capture-pane", "-e", "-p", "-t", session, "-S", "-").Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// SendKeysLiteral sends literal bytes to a tmux session using -l flag.
// This preserves special characters and doesn't append Enter.
func (t *TmuxManager) SendKeysLiteral(session, data string) error {
	return TmuxCommand("send-keys", "-t", session, "-l", data).Run()
}

// pipePaneCommand is the command tmux runs to append a pane's output to
// logFile. The path is one shell word, and '#' and '%' are doubled because
// tmux expands formats and time sequences in the command before the shell
// reads it. Any character in the path is taken literally.
func pipePaneCommand(logFile string) string {
	// tmux leaves '#' runs before '[' unexpanded, so doubling alone would not
	// round-trip there: split '#[' into two quoted pieces first.
	quoted := strings.ReplaceAll(shellSingleQuote(logFile), "#[", "#''[")
	quoted = strings.ReplaceAll(quoted, "#", "##")
	quoted = strings.ReplaceAll(quoted, "%", "%%")
	return "cat >> " + quoted
}

// PipeOutput configures the tmux session to pipe all output to a log file.
// Uses tmux pipe-pane to append to the file. Uses -o (toggle): only opens
// a pipe if no pipe is in effect, which is correct for the create path.
func (t *TmuxManager) PipeOutput(session, logFile string) error {
	cmd := pipePaneCommand(logFile)
	out, err := TmuxCommand("pipe-pane", "-o", "-t", session, cmd).CombinedOutput()
	if err != nil {
		if len(out) > 0 {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return err
	}
	return nil
}

// RepipeOutput re-establishes the pipe-pane bridge for a session whose
// tmux survived a daemon restart. Different from PipeOutput because it
// MUST replace any existing (orphaned) pipe-pane child the previous
// daemon left behind. Two-step:
//
//  1. `tmux pipe-pane -t SESS` with no command — closes any pipe in effect.
//  2. `tmux pipe-pane -t SESS "cat >> log"` — starts a fresh pipe.
//
// Without this, the pipe-pane child the previous daemon spawned either:
//   - died with the daemon (no pipe in effect — new daemon's PipeOutput
//     with -o would work) OR
//   - survived (writing to a closed FD — daemon receives nothing; -o on
//     PipeOutput would TOGGLE it CLOSED, making things worse)
//
// RepipeOutput handles both cases unconditionally (BL263 / v6.11.9).
func (t *TmuxManager) RepipeOutput(session, logFile string) error {
	// Close any existing pipe-pane (no-op if none in effect).
	_ = TmuxCommand("pipe-pane", "-t", session).Run()
	// Start a fresh pipe.
	cmd := pipePaneCommand(logFile)
	out, err := TmuxCommand("pipe-pane", "-t", session, cmd).CombinedOutput()
	if err != nil {
		if len(out) > 0 {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return err
	}
	return nil
}

// KillSession terminates a tmux session by name.
//
// Operator-flagged 2026-05-09 (CRITICAL): `tmux kill-session -t ""`
// without a target munches arbitrary tmux sessions — operator stopped
// a virtual council session (TmuxSession="") and tmux killed the
// operator's live claude session because the empty-target call
// matched something else. SAFETY: refuse to call tmux when name is
// empty/whitespace; return an error instead so the caller logs.
func (t *TmuxManager) KillSession(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("tmux KillSession: refusing to call with empty target (would kill arbitrary sessions)")
	}
	return TmuxCommand("kill-session", "-t", name).Run()
}

// ListSessions returns names of all tmux sessions matching a prefix.
func (t *TmuxManager) ListSessions(prefix string) ([]string, error) {
	out, err := TmuxCommand("list-sessions", "-F", "#{session_name}").Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("tmux list-sessions: %s: %w", strings.TrimSpace(string(ee.Stderr)), err)
		}
		return nil, fmt.Errorf("tmux list-sessions: %w", err)
	}
	var names []string
	for _, name := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if name != "" && strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	return names, nil
}

// ShowEnvironment captures all environment variables from a tmux session.
// Returns a map of key→value pairs. Only includes variables explicitly set
// in the tmux session environment (not inherited from the global environment).
func (t *TmuxManager) ShowEnvironment(session string) (map[string]string, error) {
	out, err := TmuxCommand("show-environment", "-t", session).Output()
	if err != nil {
		return nil, err
	}
	env := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-") {
			continue // skip removed vars (prefixed with -)
		}
		if idx := strings.IndexByte(line, '='); idx > 0 {
			env[line[:idx]] = line[idx+1:]
		}
	}
	return env, nil
}

// SetEnvironment sets environment variables in a tmux session.
func (t *TmuxManager) SetEnvironment(session string, env map[string]string) error {
	for k, v := range env {
		if err := TmuxCommand("set-environment", "-t", session, k, v).Run(); err != nil {
			return fmt.Errorf("set-environment %s: %w", k, err)
		}
	}
	return nil
}

// AttachCommand returns the shell command a user should run to attach to the session.
// dataDir is the daemon's configured data directory (already expanded).
func (t *TmuxManager) AttachCommand(session, dataDir string) string {
	return TmuxAttachCommand(session, dataDir)
}

// TmuxSocketDirFor returns the TMUX_TMPDIR datawatch sessions live under, or
// "" for tmux's default socket. The daemon gets it from its environment (set
// by the datawatch-tmux.service / datawatch.env pair so the session tmux
// server is owned by systemd rather than whichever login happened to start it
// first). CLI processes run from an operator shell don't inherit that, so
// fall back to the <dataDir>/tmux socket directory when its socket exists.
// dataDir is the daemon's configured, already-expanded data directory — the
// fallback is deliberately anchored there rather than to $HOME, so a custom
// data_dir config points at the socket its own tmux server actually owns.
func TmuxSocketDirFor(dataDir string) string {
	if d := os.Getenv("TMUX_TMPDIR"); d != "" {
		return d
	}
	d := filepath.Join(dataDir, "tmux")
	if _, err := os.Stat(filepath.Join(d, fmt.Sprintf("tmux-%d", os.Getuid()), "default")); err == nil {
		return d
	}
	return ""
}

// TmuxAttachCommand returns the operator-facing attach command for a tmux
// session, including TMUX_TMPDIR when sessions run on a dedicated socket.
// dataDir is the daemon's configured data directory (already expanded).
func TmuxAttachCommand(session, dataDir string) string {
	if d := TmuxSocketDirFor(dataDir); d != "" {
		return fmt.Sprintf("TMUX_TMPDIR=%s tmux attach -t %s", d, session)
	}
	return fmt.Sprintf("tmux attach -t %s", session)
}

// PaneTTY returns the TTY device path for the first pane of the given tmux
// session (e.g. "/dev/pts/7"). Returns "" on any error.
func (t *TmuxManager) PaneTTY(session string) string {
	out, err := TmuxCommand("list-panes", "-t", session, "-F", "#{pane_tty}").Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[0])
}

// AttachedClients returns how many tmux clients are attached to the session.
// Any failure is an error: the caller must not read it as "nobody".
func (t *TmuxManager) AttachedClients(session string) (int, error) {
	out, err := TmuxCommand("display-message", "-p", "-t", session, "#{session_attached}").Output()
	if err != nil {
		return 0, fmt.Errorf("tmux attached clients of %s: %w", session, err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("tmux attached clients of %s: %w", session, err)
	}
	return n, nil
}

// PaneCommand returns the foreground command name of the first pane of the
// given tmux session (e.g. "claude", "bash"). Returns "" on any error.
func (t *TmuxManager) PaneCommand(session string) string {
	out, err := TmuxCommand("list-panes", "-t", session, "-F", "#{pane_current_command}").Output()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(lines[0])
}
