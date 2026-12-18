// BL89 — in-memory fake tmux for tests.
//
// FakeTmux satisfies TmuxAPI without shelling out, so router / server
// handler tests can construct a real session.Manager and exercise
// session lifecycle without a tmux server. Records every call it
// receives for assertions.

package session

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ErrInjected is the error FakeTmux returns for calls covered by a
// FakeTmux.FailNextOp budget.
var ErrInjected = errors.New("fake tmux: injected failure")

// FakeTmux is a test-only TmuxAPI that records calls in memory.
type FakeTmux struct {
	mu       sync.Mutex
	sessions map[string]bool
	Calls    []FakeTmuxCall

	// FailNext holds errors to return from subsequent calls. Pop from
	// the front; when empty, calls succeed. Used to assert error paths.
	FailNext []error

	// Pane simulates visible pane content returned by CapturePane*.
	Pane map[string]string

	// History is what scrolled off a pane: only the captures that read
	// scrollback return it, ahead of the visible Pane.
	History map[string]string

	// Unanswerable names sessions tmux cannot be asked about: SessionExists
	// reads false, as on any tmux error, and SessionGone proves nothing.
	Unanswerable map[string]bool

	// PaneCmd simulates each pane's foreground command (PaneCommand). Unset
	// panes report "", as a pane that cannot be queried does.
	PaneCmd map[string]string

	// FailNextOp maps a FakeTmuxCall.Op name (e.g. "SendTrustPromptAccept")
	// to the number of upcoming calls under that op that should fail with
	// ErrInjected before succeeding again. Unlike the global FailNext queue
	// (consumed by whatever call happens next, e.g. a capture), the budget is
	// only spent by the matching op — so a test can force a failed keystroke
	// send without the surrounding capture calls eating the error.
	FailNextOp map[string]int

	// WindowSizes simulates each session's current tmux window size, for
	// WindowSize/ResizePane. Unset sessions return an error (callers fall
	// back to always resizing), matching a real tmux session that hasn't
	// had NewSessionWithSize called yet.
	WindowSizes map[string][2]int

	// PaneScript scripts pane contents per capture call: each
	// CapturePaneVisible for a session pops the next entry; once the
	// script is exhausted the last entry keeps repeating. When a session has
	// no script the static Pane content is returned.
	PaneScript map[string][]string

	// SubmitFlow makes SendKeysWithSettle run the same wait-for-paste,
	// Enter, verify-and-retry delivery the real TmuxManager runs, so tests
	// can assert the exact send-keys / Enter sequence. Off by default so
	// tests that only count sends keep their single recorded call.
	SubmitFlow bool

	// NoEcho stops typed text from being appended to a seeded pane. By
	// default a send-keys of text to a session with pane content shows up
	// in that pane, as it does in the claude input box, so task-arrival
	// verification can see it; a test sets NoEcho to model input that is
	// swallowed.
	NoEcho bool

	// AttachedCount simulates how many tmux clients are attached to a
	// session; AttachedErr, when set, makes that query fail.
	AttachedCount map[string]int
	AttachedErr   error

	// ListSessionsErr, when set, is returned by ListSessions in place of the
	// session list, so a test can make the terminal listing fail.
	ListSessionsErr error

	// Shell is what ProbeShell answers for a session. Text typed with
	// SendKeysLiteral is added to its last line, as the terminal shows it.
	Shell map[string]*ShellProbe
	// onLiteral, when set, runs as text is typed with SendKeysLiteral.
	onLiteral func()

	ScreenState map[string]FakeScreenState

	// Socket is what SocketPath reports. Empty means the one socket every
	// FakeTmux shares, so a "restarted" fake reaches the same server.
	Socket string
}

type FakeScreenState struct{ AlternateOn, InMode bool }

// echo appends typed text to the seeded pane unless NoEcho is set.
func (f *FakeTmux) echo(session, keys string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.NoEcho || keys == "Enter" || f.Pane[session] == "" {
		return
	}
	f.Pane[session] += "\n> " + keys
}

// FakeTmuxCall records one method invocation.
type FakeTmuxCall struct {
	Op      string
	Session string
	Args    []string
}

// NewFakeTmux returns a fresh in-memory fake.
func NewFakeTmux() *FakeTmux {
	return &FakeTmux{
		sessions:   map[string]bool{},
		Pane:       map[string]string{},
		PaneCmd:    map[string]string{},
		PaneScript: map[string][]string{},
	}
}

func (f *FakeTmux) record(op, session string, args ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, FakeTmuxCall{Op: op, Session: session, Args: args})
	if n, ok := f.FailNextOp[op]; ok && n > 0 {
		f.FailNextOp[op] = n - 1
		return ErrInjected
	}
	if len(f.FailNext) > 0 {
		err := f.FailNext[0]
		f.FailNext = f.FailNext[1:]
		return err
	}
	return nil
}

// CallsSnapshot returns a copy of the recorded calls, safe to read while
// other goroutines keep recording.
func (f *FakeTmux) CallsSnapshot() []FakeTmuxCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FakeTmuxCall(nil), f.Calls...)
}

// Count returns the number of calls with the given op.
func (f *FakeTmux) Count(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.Calls {
		if c.Op == op {
			n++
		}
	}
	return n
}

// LastCall returns the most recent call with the given op, or zero value.
func (f *FakeTmux) LastCall(op string) FakeTmuxCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.Calls) - 1; i >= 0; i-- {
		if f.Calls[i].Op == op {
			return f.Calls[i]
		}
	}
	return FakeTmuxCall{}
}

func (f *FakeTmux) NewSessionWithSize(name string, cols, rows int) error {
	if err := f.record("new", name, fmt.Sprintf("%dx%d", cols, rows)); err != nil {
		return err
	}
	f.mu.Lock()
	f.sessions[name] = true
	f.mu.Unlock()
	return nil
}

// SessionGone reports that the session is known not to exist: the fake always
// has an answer.
func (f *FakeTmux) SessionGone(name string) bool {
	f.mu.Lock()
	unknown := f.Unanswerable[name]
	f.mu.Unlock()
	return !unknown && name != "" && !f.SessionExists(name)
}

// SocketPath names the fake's tmux server socket.
func (f *FakeTmux) SocketPath() string {
	if f.Socket != "" {
		return f.Socket
	}
	return "/fake-tmux/default"
}

func (f *FakeTmux) SessionExists(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Unanswerable[name] {
		return false
	}
	// A pane implies a live session in real tmux, so a session seeded via
	// Pane (e.g. task-delivery tests) counts as existing; KillSession removes
	// both.
	return f.sessions[name] || f.Pane[name] != ""
}

func (f *FakeTmux) SendKeys(session, keys string) error {
	if err := f.record("send-keys", session, keys, "Enter"); err != nil {
		return err
	}
	f.echo(session, keys)
	return nil
}

func (f *FakeTmux) SendKeysWithSettle(session, keys string, settle time.Duration) error {
	if err := f.record("send-keys-settle", session, keys, settle.String()); err != nil {
		return err
	}
	f.echo(session, keys)
	f.mu.Lock()
	flow := f.SubmitFlow
	f.mu.Unlock()
	if flow {
		return submitPastedInput(f, session, trimTrailingNewlines(keys))
	}
	return nil
}

// SendEnter records a single Enter keypress.
func (f *FakeTmux) SendEnter(session string) error {
	return f.record("enter", session)
}

func (f *FakeTmux) SendKeysLiteral(session, data string) error {
	if err := f.record("send-keys-literal", session, data); err != nil {
		return err
	}
	f.mu.Lock()
	hook := f.onLiteral
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.Shell[session]; p != nil && !f.NoEcho {
		text := strings.TrimRight(p.Text, "\n")
		p.Text = text + data + "\n"
	}
	return nil
}

// SetShell sets what ProbeShell answers for session.
func (f *FakeTmux) SetShell(session string, p ShellProbe) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Shell == nil {
		f.Shell = map[string]*ShellProbe{}
	}
	f.Shell[session] = &p
}

// ProbeShell answers with what SetShell seeded.
func (f *FakeTmux) ProbeShell(session string) (ShellProbe, error) {
	if err := f.record("probe-shell", session); err != nil {
		return ShellProbe{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.Shell[session]
	if p == nil {
		return ShellProbe{}, fmt.Errorf("fake tmux: no shell seeded for %s", session)
	}
	return *p, nil
}

func (f *FakeTmux) ResizePane(session string, cols, rows int) error {
	if err := f.record("resize", session, fmt.Sprintf("%dx%d", cols, rows)); err != nil {
		return err
	}
	f.mu.Lock()
	if f.WindowSizes == nil {
		f.WindowSizes = map[string][2]int{}
	}
	f.WindowSizes[session] = [2]int{cols, rows}
	f.mu.Unlock()
	return nil
}

func (f *FakeTmux) WindowSize(session string) (cols, rows int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sz, ok := f.WindowSizes[session]
	if !ok {
		return 0, 0, fmt.Errorf("no known window size for %s", session)
	}
	return sz[0], sz[1], nil
}

func (f *FakeTmux) CapturePaneVisible(session string) (string, error) {
	if err := f.record("capture-visible", session); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if sc := f.PaneScript[session]; len(sc) > 0 {
		out := sc[0]
		if len(sc) > 1 {
			f.PaneScript[session] = sc[1:]
		}
		return out, nil
	}
	return f.Pane[session], nil
}

func (f *FakeTmux) CapturePaneANSI(session string) (string, error) {
	if err := f.record("capture-ansi", session); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.History[session] + f.Pane[session], nil
}

// CapturePaneLiveTail (v5.27.6 — BL211) — fake equivalent of the
// real method that ignores tmux copy-mode. The fake doesn't model
// copy-mode at all, so the implementation is identical to
// CapturePaneVisible — but it records under a separate op so tests
// can assert which method the production code actually called.
func (f *FakeTmux) CapturePaneLiveTail(session string) (string, error) {
	if err := f.record("capture-live-tail", session); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Pane[session], nil
}

// CapturePaneScrollback (v8.20.11) — fake returns the same content as
// CapturePaneLiveTail; the fake doesn't model scrollback depth.
func (f *FakeTmux) CapturePaneScrollback(session string, lines int) (string, error) {
	if err := f.record("capture-scrollback", session); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.History[session] + f.Pane[session], nil
}

// AttachedClients reports the seeded number of attached tmux clients.
func (f *FakeTmux) AttachedClients(session string) (int, error) {
	if err := f.record("attached-clients", session); err != nil {
		return 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.AttachedCount[session], f.AttachedErr
}

func (f *FakeTmux) PipeOutput(session, logFile string) error {
	return f.record("pipe", session, logFile)
}

func (f *FakeTmux) RepipeOutput(session, logFile string) error {
	return f.record("repipe", session, logFile)
}

func (f *FakeTmux) KillSession(name string) error {
	f.mu.Lock()
	delete(f.sessions, name)
	delete(f.Pane, name)
	f.mu.Unlock()
	return f.record("kill", name)
}

func (f *FakeTmux) SetEnvironment(session string, env map[string]string) error {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	return f.record("set-env", session, keys...)
}

// PaneTTY returns "" so WaitTypingIdle is a no-op in tests.
func (f *FakeTmux) PaneTTY(session string) string { return "" }

// PaneCommand returns the foreground command a test seeded in PaneCmd.
func (f *FakeTmux) PaneCommand(session string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.PaneCmd[session]
}

// ListSessions returns all fake session names that match the given prefix.
func (f *FakeTmux) ListSessions(prefix string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ListSessionsErr != nil {
		return nil, f.ListSessionsErr
	}
	var names []string
	for name := range f.sessions {
		if f.Unanswerable[name] {
			continue
		}
		if prefix == "" || len(name) >= len(prefix) && name[:len(prefix)] == prefix {
			names = append(names, name)
		}
	}
	return names, nil
}

// DisableAlternateScreen records the call; always succeeds in tests.
func (f *FakeTmux) DisableAlternateScreen(session string) error {
	return f.record("DisableAlternateScreen", session)
}

// SendTrustPromptAccept records the call; always succeeds in tests.
func (f *FakeTmux) SendTrustPromptAccept(session string) error {
	return f.record("SendTrustPromptAccept", session)
}

func (f *FakeTmux) PaneScreenState(session string) (alternateOn, inMode bool, err error) {
	if err := f.record("screen-state", session); err != nil {
		return false, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.ScreenState[session]
	return st.AlternateOn, st.InMode, nil
}

func (f *FakeTmux) EnterCopyMode(session string) error {
	return f.record("copy-mode", session)
}

func (f *FakeTmux) SendPaneKeys(session string, keys ...string) error {
	return f.record("pane-keys", session, keys...)
}

// WithFakeTmux swaps in a FakeTmux on the given Manager and returns it.
// The Manager MUST NOT have running sessions at the time of swap.
// Intended for use in tests only.
func (m *Manager) WithFakeTmux() *FakeTmux {
	f := NewFakeTmux()
	m.tmux = f
	return f
}
