// A one-time shell: a shell session datawatch has just started to run one
// command, typed once its first prompt is up. It is the one shell datawatch
// types a held-to-the-check message into (unsent_input.go), and only while it
// can show that nothing else has reached it:
//
//   - nothing was sent to it through datawatch since it started;
//   - nobody has ever attached to its terminal;
//   - its screen shows the fresh prompt and nothing after it, with the cursor
//     there and no earlier prompt;
//   - its recorded output holds nothing after that prompt but redraws of it.
//
// Where any of that cannot be shown, the command is held like any other
// message, with the reason, and the shell is treated as open from then on.
//
// The command runs in a child shell and the line prints a verdict that carries
// this run's token. Only that verdict ends the session: complete for exit 0,
// failed otherwise. A terminal that closes without one ends it failed.
//
// Input sent straight to tmux from outside datawatch is seen by what it leaves
// on the screen or in the record, not as it happens.

package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/dmz006/datawatch/internal/llm/backends/shell"
)

// OneTimeShell is what datawatch keeps about a shell it started to run one
// command. A value is replaced, never changed in place.
type OneTimeShell struct {
	// Token is in this run's verdict lines.
	Token string `json:"token"`
	// TypingAt is saved before the first key; TypedAt after Enter.
	TypingAt *time.Time `json:"typing_at,omitempty"`
	TypedAt  *time.Time `json:"typed_at,omitempty"`
	// ReportedAt is when the run's verdict was read.
	ReportedAt *time.Time `json:"reported_at,omitempty"`
	// Held is why datawatch did not run the command, or "".
	Held string `json:"held,omitempty"`
}

// ShellProbe is what the terminal can say about a shell.
type ShellProbe struct {
	// EverAttached: a client is attached, or was at some time.
	EverAttached bool
	InCopyMode   bool
	CursorX      int
	Width        int
	// Text is the history and the screen, wrapped lines joined.
	Text string
}

// shellProber is the part of the terminal layer a one-time shell needs.
// Without it datawatch cannot tell, and the command is held.
type shellProber interface {
	ProbeShell(session string) (ShellProbe, error)
}

var _ shellProber = (*TmuxManager)(nil)

// ProbeShell reads what a one-time shell's check needs. Any failure is an
// error: the caller must not read it as "untouched".
func (t *TmuxManager) ProbeShell(session string) (ShellProbe, error) {
	out, err := TmuxCommand("display-message", "-p", "-t", session,
		"#{session_attached}|#{session_last_attached}|#{pane_in_mode}|#{cursor_x}|#{pane_width}").Output()
	if err != nil {
		return ShellProbe{}, fmt.Errorf("tmux state of %s: %w", session, err)
	}
	f := strings.Split(strings.TrimSpace(string(out)), "|")
	if len(f) != 5 {
		return ShellProbe{}, fmt.Errorf("tmux state of %s: unexpected answer %q", session, out)
	}
	cx, err1 := strconv.Atoi(f[3])
	width, err2 := strconv.Atoi(f[4])
	attached, err3 := strconv.Atoi(f[0])
	if err := errors.Join(err1, err2, err3); err != nil {
		return ShellProbe{}, fmt.Errorf("tmux state of %s: %w", session, err)
	}
	text, err := TmuxCommand("capture-pane", "-p", "-J", "-t", session, "-S", "-", "-E", "-").Output()
	if err != nil {
		return ShellProbe{}, fmt.Errorf("tmux screen of %s: %w", session, err)
	}
	return ShellProbe{
		EverAttached: attached != 0 || (f[1] != "" && f[1] != "0"),
		InCopyMode:   f[2] != "0",
		CursorX:      cx, Width: width, Text: string(text),
	}, nil
}

const (
	oneTimeShellPoll = 200 * time.Millisecond
	// oneTimeShellRepeats: looks in a row that must agree before a screen is
	// called fresh, or touched; one look can catch a half-drawn line.
	oneTimeShellRepeats = 3
	// oneTimeShellEcho bounds the wait for the typed line to show.
	oneTimeShellEcho = 5 * time.Second
	// oneTimeShellLogMax bounds the record read before typing, and the tail
	// read for a verdict.
	oneTimeShellLogMax = 1 << 20
)

// shellWatch is this process's own record of a one-time shell it started. A
// shell with none (after a restart) is not typed into.
type shellWatch struct {
	// mu is held from the last look to the Enter, so a send through
	// datawatch cannot come between them.
	mu        sync.Mutex
	shellPath string
	// opened is why the shell is no longer untouched, or "".
	opened string
	typed  bool
}

type oneTimeShells struct {
	watches      sync.Map // full ID -> *shellWatch
	poll, window time.Duration
}

// SetOneTimeShellTiming sets how often a new shell is looked at and for how
// long datawatch waits for its fresh prompt (tests).
func (m *Manager) SetOneTimeShellTiming(poll, window time.Duration) {
	m.oneTime.poll, m.oneTime.window = poll, window
}

// armOneTimeShell marks a new session whose command is to be typed into the
// shell this start opens. It runs before the session is stored, so nothing can
// be sent to it unseen.
func (m *Manager) armOneTimeShell(sess *Session, backendObj interface{}, resumeID string) {
	// An Automaton worker's task is instructions, not a command.
	if sess.BackendFamily != "shell" || !sess.OneShot || strings.TrimSpace(sess.Task) == "" || resumeID != "" ||
		sess.PRDID != "" || sess.TaskID != "" || sess.TmuxSession == "" {
		return
	}
	b, ok := backendObj.(interface{ OneTimeShell() (string, bool) })
	if !ok {
		return
	}
	path, interactive := b.OneTimeShell()
	if !interactive {
		return
	}
	sess.OneTimeShell = &OneTimeShell{Token: newShellToken()}
	m.oneTime.watches.Store(sess.FullID, &shellWatch{shellPath: path})
}

func (m *Manager) disarmOneTimeShell(sess *Session) {
	sess.OneTimeShell = nil
	m.oneTime.watches.Delete(sess.FullID)
}

func newShellToken() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// NoteOutsideInput records that something other than datawatch's own one-time
// command reached, or tried to reach, the session's terminal. It waits for a
// command being typed right now.
func (m *Manager) NoteOutsideInput(fullID, what string) {
	v, ok := m.oneTime.watches.Load(fullID)
	if !ok {
		return
	}
	w := v.(*shellWatch)
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.typed && w.opened == "" {
		w.opened = what
	}
}

// oneTimeRecord is a copy of the session's one-time record, or nil.
func (m *Manager) oneTimeRecord(fullID string) (Session, *OneTimeShell) {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return Session{}, nil
	}
	snap := m.store.Snapshot(sess)
	return snap, snap.OneTimeShell
}

// changeOneTime replaces the session's one-time record and writes it to disk
// before returning: what is typed next relies on it after a kill.
func (m *Manager) changeOneTime(fullID string, change func(*OneTimeShell)) error {
	sess, ok := m.store.Get(fullID)
	if !ok {
		return fmt.Errorf("session %s not found", fullID)
	}
	m.store.Mutate(func() {
		if sess.OneTimeShell == nil {
			return
		}
		next := *sess.OneTimeShell
		change(&next)
		sess.OneTimeShell = &next
	})
	if err := m.store.Save(sess); err != nil {
		return err
	}
	return m.store.FlushIfDirty()
}

// isOneTimeShell reports a session started to run one command.
func (m *Manager) isOneTimeShell(fullID string) bool {
	_, rec := m.oneTimeRecord(fullID)
	return rec != nil
}

// shellLook is one look at a one-time shell.
type shellLook struct {
	// ready: everything shows an untouched shell at its first prompt.
	ready bool
	// open: it has been touched; certain at once, else once it repeats.
	open, certain bool
	why           string
}

func waiting(why string) shellLook { return shellLook{why: why} }
func opened(why string) shellLook  { return shellLook{open: true, why: why} }
func never(why string) shellLook   { return shellLook{open: true, certain: true, why: why} }

func untouchedUnknown(why string) string {
	return "this one-time shell is not known to be untouched: " + why + ", so datawatch treats it as an open shell and does not type into it"
}

// oneTimePrompt is the prompt the shell backend sets, as bash draws it in dir.
func oneTimePrompt(dir, home string) string {
	if home != "" && home != "/" {
		if dir == home {
			dir = "~"
		} else if rest, ok := strings.CutPrefix(dir, home+"/"); ok {
			dir = "~/" + rest
		}
	}
	return "datawatch:" + dir + "$ "
}

// screenLines are the probe's lines without the blank rows below them.
func screenLines(text string) []string {
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func freshScreen(p ShellProbe, prompt string) shellLook {
	if p.EverAttached {
		return never("someone has attached to its terminal")
	}
	lines := screenLines(p.Text)
	head := strings.TrimRight(prompt, " ")
	prompts := 0
	for _, l := range lines {
		// Keys echoed while the shell was starting share the prompt's row.
		if strings.Contains(l, head) {
			prompts++
		}
	}
	if prompts == 0 {
		return waiting("no fresh shell prompt appeared on its screen")
	}
	if last := lines[len(lines)-1]; prompts > 1 || last != prompt {
		if prompts == 1 && last == head {
			return waiting("its prompt was not complete")
		}
		return opened("its screen shows more than a fresh prompt: unsent text, or something already ran")
	}
	if p.InCopyMode {
		return waiting("its terminal is in copy mode")
	}
	// Columns are only counted where every character takes one.
	ascii := !strings.ContainsFunc(prompt, func(r rune) bool { return r > unicode.MaxASCII })
	if ascii && p.Width > 0 {
		want := len(prompt) % p.Width
		// A prompt that fills its last row leaves the cursor at either end.
		atEnd := p.CursorX == want || (want == 0 && p.CursorX == p.Width-1)
		if !atEnd {
			return waiting("the cursor is not right after the fresh prompt")
		}
	}
	return shellLook{ready: true}
}

var terminalSequence = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[=>78@-Z\\^_]`)

// typedBeforePrompt reads what the terminal wrote between the launch line and
// the first prompt. While the shell starts, the terminal itself echoes keys and
// erases them again. Output there is whole lines: anything else, or a key that
// moves the cursor back, was typed.
func typedBeforePrompt(before string) bool {
	launched := false
	if j := strings.LastIndex(before, "--norc"); j >= 0 {
		// The outer shell may still be redrawing the end of that line.
		if _, after, ok := strings.Cut(before[j:], "\n"); ok {
			before, launched = after, true
		}
	}
	text := strings.ReplaceAll(terminalSequence.ReplaceAllString(before, ""), "\r", "")
	if text != "" && !strings.HasSuffix(text, "\n") {
		return true
	}
	// Further back is the outer shell drawing its own command line.
	return launched && strings.ContainsFunc(text, func(r rune) bool { return r < 0x20 && r != '\n' && r != '\t' })
}

// freshRecord reads what the terminal wrote around the first prompt. A shell
// echoes what is typed into it, also when it is erased or the screen cleared
// afterwards. Redrawing the prompt, as on a resize, is not typing.
func freshRecord(data, prompt string) shellLook {
	i := strings.Index(data, prompt)
	if i < 0 {
		return waiting("its recorded output does not show the fresh prompt")
	}
	if typedBeforePrompt(data[:i]) {
		return opened("its recorded output shows that something was typed while it was starting")
	}
	rest := terminalSequence.ReplaceAllString(data[i:], "")
	rest = strings.ReplaceAll(strings.ReplaceAll(rest, prompt, ""), "\r", "")
	if rest != "" {
		return opened("its recorded output shows that something was typed after the prompt")
	}
	return shellLook{ready: true}
}

// lookAtShell is one look at everything the check reads. Callers hold w.mu.
func (m *Manager) lookAtShell(w *shellWatch, snap Session) shellLook {
	if w.opened != "" {
		return never(w.opened)
	}
	if filepath.Base(w.shellPath) != "bash" {
		return never(fmt.Sprintf("datawatch can only check a bash shell, and this one (%s) is not bash", w.shellPath))
	}
	if m.encKey != nil {
		return never("with --secure datawatch cannot read this shell's output record as it is written")
	}
	prober, ok := m.tmux.(shellProber)
	if !ok {
		return never("this terminal cannot say whether anyone has used it")
	}
	probe, err := prober.ProbeShell(snap.TmuxSession)
	if err != nil {
		return waiting("its terminal could not be read")
	}
	home, _ := os.UserHomeDir()
	prompt := oneTimePrompt(snap.ProjectDir, home)
	if look := freshScreen(probe, prompt); !look.ready {
		return look
	}
	data, err := readFileHead(snap.LogFile, oneTimeShellLogMax)
	if err != nil {
		return waiting("its recorded output could not be read")
	}
	return freshRecord(data, prompt)
}

func readFileHead(path string, max int64) (string, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err == nil && int64(len(b)) > max {
		err = errors.New("too long to check")
	}
	return string(b), err
}

func readFileTail(path string, max int64) (string, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck
	if st, err := f.Stat(); err == nil && st.Size() > max {
		if _, err := f.Seek(st.Size()-max, io.SeekStart); err != nil {
			return "", err
		}
	}
	b, err := io.ReadAll(f)
	return string(b), err
}

// deliverOneTimeShell waits for a new one-time shell's first prompt, then
// types its command or holds it.
func (m *Manager) deliverOneTimeShell(ctx context.Context, fullID string) {
	v, ok := m.oneTime.watches.Load(fullID)
	if !ok {
		return
	}
	w := v.(*shellWatch)
	poll, window := m.oneTime.poll, m.oneTime.window
	if poll <= 0 {
		poll = oneTimeShellPoll
	}
	if window <= 0 {
		window = defaultTaskDeliveryWindow
		if m.cfg != nil {
			window = m.cfg.Session.EffectiveTaskDeliveryWindow()
		}
	}
	deadline := time.Now().Add(window)
	last, repeats := shellLook{}, 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(poll):
		}
		snap, rec := m.oneTimeRecord(fullID)
		if rec == nil || rec.Held != "" || rec.TypingAt != nil || !takesInput(snap.State) {
			return
		}
		if !m.tmux.SessionExists(snap.TmuxSession) {
			return // the end of the terminal ends the session
		}
		w.mu.Lock()
		look := m.lookAtShell(w, snap)
		if look == last {
			repeats++
		} else {
			last, repeats = look, 1
		}
		switch {
		case look.ready && repeats >= oneTimeShellRepeats:
			line, taskFile, why := m.typeOneTime(w, snap, rec.Token)
			w.mu.Unlock()
			// Both can call handlers that send into this session, so
			// neither runs under the lock.
			if why != "" {
				m.holdOneTimeShell(fullID, why)
			} else {
				m.recordOneTimeTyped(snap, line, taskFile)
			}
			return
		case look.open && (look.certain || repeats >= oneTimeShellRepeats), !time.Now().Before(deadline):
			w.mu.Unlock()
			why := look.why
			if why == "" {
				why = "its screen did not stay still long enough to check"
			}
			m.holdOneTimeShell(fullID, untouchedUnknown(why))
			return
		}
		w.mu.Unlock()
	}
}

// typeOneTime types the command's line, looks once more, and presses Enter
// once. It returns the line it entered, or why the command is held. Callers
// hold w.mu.
func (m *Manager) typeOneTime(w *shellWatch, snap Session, token string) (line, taskFile, held string) {
	fullID := snap.FullID
	line, taskFile, err := shell.OneTimeLine(w.shellPath, snap.ProjectDir, snap.TmuxSession, snap.Task, token)
	if err != nil {
		return "", "", "not typed: the command cannot be typed into a shell (" + err.Error() + ")"
	}
	now := time.Now()
	if err := m.changeOneTime(fullID, func(r *OneTimeShell) { r.TypingAt = &now }); err != nil {
		return "", "", "not typed: datawatch could not record that it was about to type the command (" + err.Error() + ")"
	}
	m.noteInputSent(fullID)
	if err := m.tmux.SendKeysLiteral(snap.TmuxSession, line); err != nil {
		return "", "", "the command could not be typed (" + err.Error() + "); part of it may be left on the line, and Enter was not pressed"
	}
	if !m.typedLineShows(snap, line) {
		return "", "", "the line did not then read as exactly this command, so Enter was not pressed and the text is left in the shell"
	}
	if err := m.tmux.SendEnter(snap.TmuxSession); err != nil {
		return "", "", "the command was typed but Enter was not pressed (" + err.Error() + "); the text is left in the shell"
	}
	w.typed = true
	return line, taskFile, ""
}

// typedLineShows waits until what follows the fresh prompt is exactly line and
// nobody has attached. Spaces are not compared: a wrapped line moves them.
func (m *Manager) typedLineShows(snap Session, line string) bool {
	prober, ok := m.tmux.(shellProber)
	if !ok {
		return false
	}
	home, _ := os.UserHomeDir()
	prompt := oneTimePrompt(snap.ProjectDir, home)
	want := withoutSpaces(prompt + line)
	settle := time.Duration(m.scheduleSettleMs) * time.Millisecond
	if settle < defaultSendSettle {
		settle = defaultSendSettle
	}
	deadline := time.Now().Add(oneTimeShellEcho)
	if m.oneTime.window > 0 && m.oneTime.window < oneTimeShellEcho {
		deadline = time.Now().Add(m.oneTime.window)
	}
	for {
		time.Sleep(settle)
		p, err := prober.ProbeShell(snap.TmuxSession)
		if err == nil {
			if p.EverAttached || p.InCopyMode {
				return false
			}
			if i := strings.LastIndex(p.Text, prompt); i >= 0 && withoutSpaces(p.Text[i:]) == want {
				return true
			}
		}
		if !time.Now().Before(deadline) {
			return false
		}
	}
}

func (m *Manager) recordOneTimeTyped(snap Session, line, taskFile string) {
	fullID := snap.FullID
	sess, ok := m.store.Get(fullID)
	if !ok {
		return
	}
	now := time.Now()
	var old State
	m.store.Mutate(func() {
		old = sess.State
		if old == StateWaitingInput {
			sess.State = StateRunning
		}
		sess.InputCount++
		sess.LastInput = truncateStr(sess.Task, 100)
		sess.UpdatedAt, sess.LastChannelEventAt = now, now
	})
	if err := m.changeOneTime(fullID, func(r *OneTimeShell) { r.TypedAt = &now }); err != nil {
		fmt.Printf("[one-time-shell] %s: record the typed command: %v\n", fullID, err)
	}
	if tr := m.getTracker(fullID); tr != nil {
		if err := tr.RecordInputSent(sess.Task, "one-time-shell"); err != nil {
			fmt.Printf("[warn] tracker.RecordInputSent: %v\n", err)
		}
	}
	shell.RecordTyped(snap.TmuxSession, line, taskFile)
	fmt.Printf("[one-time-shell] ran the command of %s in its new shell\n", fullID)
	if old == StateWaitingInput && m.onStateChange != nil {
		m.onStateChange(sess, old)
	}
}

// holdOneTimeShell records why the command did not run and keeps it as a held
// message, listed with that reason. It is never typed from there: the shell is
// open from now on.
func (m *Manager) holdOneTimeShell(fullID, why string) {
	snap, rec := m.oneTimeRecord(fullID)
	if rec == nil {
		return
	}
	if err := m.changeOneTime(fullID, func(r *OneTimeShell) { r.Held = why }); err != nil {
		fmt.Printf("[one-time-shell] %s: record the hold: %v\n", fullID, err)
	}
	fmt.Printf("[one-time-shell] command of %s held: %s\n", fullID, why)
	if m.schedStore == nil {
		return
	}
	if err := m.holdInput(fullID, snap.Task, heldTaskSource, why); !errors.Is(err, ErrInputHeld) {
		fmt.Printf("[one-time-shell] %s: the command could not be listed as held: %v\n", fullID, err)
	}
}

// holdUntypedOneTimeShells holds the commands a previous daemon had not run:
// this one cannot tell what has reached those shells since.
func (m *Manager) holdUntypedOneTimeShells() {
	for _, s := range m.store.List() {
		snap := m.store.Snapshot(s)
		rec := snap.OneTimeShell
		if snap.Hostname != m.hostname || rec == nil || rec.TypedAt != nil || rec.Held != "" || !takesInput(snap.State) {
			continue
		}
		if _, mine := m.oneTime.watches.Load(snap.FullID); mine || m.settleOneTimeShell(snap.FullID) {
			continue
		}
		why := untouchedUnknown("datawatch restarted before the command was typed")
		if rec.TypingAt != nil {
			why = "datawatch stopped while it was typing the command: it may or may not have run, so it is not typed again"
		}
		m.holdOneTimeShell(snap.FullID, why)
	}
}

// oneTimeVerdict reads this run's own verdict in text. No other line counts,
// so nothing the command prints can end the session.
func oneTimeVerdict(rec *OneTimeShell, text string) (state State, found bool) {
	if rec == nil || rec.TypingAt == nil {
		return "", false
	}
	text = StripANSI(text)
	switch {
	case strings.Contains(text, shell.VerdictFailedLine(rec.Token)):
		return StateFailed, true
	case strings.Contains(text, shell.VerdictDoneLine(rec.Token)):
		return StateComplete, true
	}
	return "", false
}

// readOneTimeVerdict ends fullID if text holds its verdict.
func (m *Manager) readOneTimeVerdict(fullID, text string) bool {
	_, rec := m.oneTimeRecord(fullID)
	state, found := oneTimeVerdict(rec, text)
	if !found {
		return false
	}
	now := time.Now()
	if err := m.changeOneTime(fullID, func(r *OneTimeShell) { r.ReportedAt = &now }); err != nil {
		fmt.Printf("[one-time-shell] %s: record the result: %v\n", fullID, err)
	}
	return m.endOneTimeShell(fullID, state, oneTimeVerdictReason(state))
}

func oneTimeVerdictReason(state State) string {
	if state == StateFailed {
		return "the command exited with an error"
	}
	return "the command exited 0"
}

// oneTimeUnreported is why a one-time shell gone without a verdict failed.
func oneTimeUnreported(rec *OneTimeShell) string {
	switch {
	case rec.TypedAt != nil:
		return "the terminal closed before the command reported a result"
	case rec.TypingAt != nil:
		return "the terminal closed; datawatch never saw the command run"
	}
	return "the terminal closed and datawatch had never typed the command"
}

// recordedOneTimeVerdict reports a verdict in sess's recorded output.
func (m *Manager) recordedOneTimeVerdict(fullID string) (string, bool) {
	snap, rec := m.oneTimeRecord(fullID)
	if rec == nil || rec.TypingAt == nil {
		return "", false
	}
	data, err := readFileTail(snap.LogFile, oneTimeShellLogMax)
	if err != nil {
		return "", false
	}
	_, found := oneTimeVerdict(rec, data)
	return data, found
}

// settleOneTimeShell ends a live one-time shell whose verdict is in its
// recorded output: one printed while no watcher was reading.
func (m *Manager) settleOneTimeShell(fullID string) bool {
	data, found := m.recordedOneTimeVerdict(fullID)
	return found && m.readOneTimeVerdict(fullID, data)
}

// endOneTimeShellIfGone reports true for any one-time shell and ends it: without
// its verdict the command is not known to have succeeded, or to have run.
func (m *Manager) endOneTimeShellIfGone(fullID string) bool {
	_, rec := m.oneTimeRecord(fullID)
	if rec == nil {
		return false
	}
	if m.settleOneTimeShell(fullID) {
		return true
	}
	m.endOneTimeShell(fullID, StateFailed, oneTimeUnreported(rec))
	return true
}

func (m *Manager) endOneTimeShell(fullID string, state State, reason string) bool {
	release, claimed := m.claimCompletion(fullID)
	if !claimed {
		return false
	}
	defer release()
	sess, ok := m.store.Get(fullID)
	if !ok {
		return false
	}
	old := m.store.Snapshot(sess).State
	if old.IsTerminal() {
		return false
	}
	why := EndReason{Caller: "one-time-shell", Reason: reason}
	if state == StateComplete {
		m.commitOnCompletion(sess, NewProjectGit(sess.ProjectDir))
	}
	m.markEnded(sess, state, why)
	_ = m.store.Save(sess)
	if state != StateComplete {
		m.releaseCommitGuard(sess.FullID, sess.ProjectDir)
	}
	m.recordEnd(sess, m.getTracker(sess.FullID), old, state, why)
	if m.onStateChange != nil {
		m.onStateChange(sess, old)
	}
	m.emitSessionEnd(sess)
	m.triggerSummarize(sess.FullID, 200)
	return true
}

// resetOneTimeShell is for a restart: the new shell is not the one the start
// created, so its command is not typed again. It reports the reason to hold it
// with once the shell is up.
func (m *Manager) resetOneTimeShell(fullID string) string {
	if _, rec := m.oneTimeRecord(fullID); rec == nil {
		return ""
	}
	m.oneTime.watches.Delete(fullID)
	why := "not run again: the session was restarted, and datawatch types a one-time shell's command only into the shell its own start created"
	if err := m.changeOneTime(fullID, func(r *OneTimeShell) { *r = OneTimeShell{Token: newShellToken(), Held: why} }); err != nil {
		fmt.Printf("[one-time-shell] %s: reset for a restart: %v\n", fullID, err)
	}
	return why
}
