// Nothing datawatch or another session sends is typed over text that has not
// been sent.
//
// Before such a send the live screen must prove the agent's input box empty.
// That proof exists for two agents, from recorded screens (testdata/unsent):
// claude-code and pi. Both hide the terminal's cursor and draw it as one
// reverse-video cell inside a box framed by two horizontal rules. Everything
// else — another agent, a headless adapter, no box on screen, an unreadable
// screen — is "cannot tell", and the message is held.
//
// A suggestion is not typed text. It is recognised by dimming (SGR 2). Claude
// Code launched with NO_COLOR=1, as datawatch launches it, draws its
// placeholder without dimming: the screen is then the same as typed text with
// the cursor moved to its start. Only the placeholders whose wording is built
// into the CLI are accepted there; any other text counts as typed.
//
// The one shell datawatch does type such a message into is a new one-time
// shell, for its own command, while it is proven untouched (one_time_shell.go).
//
// A person typing in their own terminal, in the web terminal, or sending a
// message themselves never goes through this check.

package session

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// ErrInputBoxNotFree is returned when text is not typed because the input box
// holds unsent text, or datawatch cannot tell that it is empty.
var ErrInputBoxNotFree = errors.New("not typed: the session's input box is not known to be empty")

// ErrTypedBesideText is returned when other text turned up in the box while
// datawatch was typing: Enter is not pressed, so nothing is submitted.
var ErrTypedBesideText = errors.New("other text appeared in the input box while this was being typed; Enter was not pressed and this text is left in the box")

// inputBoxNotFree is an ErrInputBoxNotFree with its reason.
type inputBoxNotFree struct {
	reason string
	// holdsText: a box was found and it is not empty. False: cannot tell.
	holdsText bool
}

func (e *inputBoxNotFree) Error() string        { return ErrInputBoxNotFree.Error() + ": " + e.reason }
func (e *inputBoxNotFree) Is(target error) bool { return target == ErrInputBoxNotFree }

// InputWaitReason is why err held a message, in words for the operator, or "".
func InputWaitReason(err error) string {
	var e *inputBoxNotFree
	if errors.As(err, &e) {
		return e.reason
	}
	return ""
}

const (
	reasonBoxHoldsText = "the input box holds unsent text, or a suggestion datawatch cannot tell from typed text"
	reasonNoBox        = "no input box is on the screen, so datawatch cannot tell whether it is empty"
	reasonUnreadable   = "the screen could not be read, so datawatch cannot tell whether the input box is empty"
)

// screenCell is one character of a captured screen and the two attributes the
// check reads.
type screenCell struct {
	r        rune
	dim, rev bool
}

func (c screenCell) blank() bool { return unicode.IsSpace(c.r) }

// parseScreen splits a `capture-pane -e` screen into cells. The SGR state
// carries across lines, as tmux writes it.
func parseScreen(pane string) [][]screenCell {
	var (
		out      [][]screenCell
		line     []screenCell
		dim, rev bool
	)
	rs := []rune(pane)
	for i := 0; i < len(rs); i++ {
		switch r := rs[i]; {
		case r == '\n':
			out, line = append(out, line), nil
		case r == 0x1b && i+1 < len(rs) && rs[i+1] == '[':
			j := i + 2
			for j < len(rs) && (rs[j] < 0x40 || rs[j] > 0x7e) {
				j++
			}
			if j < len(rs) && rs[j] == 'm' {
				dim, rev = applySGR(string(rs[i+2:j]), dim, rev)
			}
			i = j
		case r == 0x1b && i+1 < len(rs) && rs[i+1] == ']':
			// OSC (hyperlinks): ends with BEL or ESC \.
			j := i + 2
			stEnds := func(j int) bool { return rs[j] == 0x1b && j+1 < len(rs) && rs[j+1] == '\\' }
			for j < len(rs) && rs[j] != 0x07 && !stEnds(j) {
				j++
			}
			if j < len(rs) && rs[j] == 0x1b {
				j++
			}
			i = j
		case r == 0x1b:
			i++
		case r < 0x20:
		default:
			line = append(line, screenCell{r: r, dim: dim, rev: rev})
		}
	}
	return append(out, line)
}

func applySGR(params string, dim, rev bool) (bool, bool) {
	f := strings.Split(params, ";")
	for i := 0; i < len(f); i++ {
		n, _ := strconv.Atoi(f[i]) // empty is 0
		switch n {
		case 0:
			dim, rev = false, false
		case 2:
			dim = true
		case 22:
			dim = false
		case 7:
			rev = true
		case 27:
			rev = false
		case 38, 48, 58: // extended colour: its arguments are not attributes
			if i+1 < len(f) {
				switch f[i+1] {
				case "5":
					i += 2
				case "2":
					i += 4
				}
			}
		}
	}
	return dim, rev
}

func cellsText(cells []screenCell) string {
	var b strings.Builder
	for _, c := range cells {
		b.WriteRune(c.r)
	}
	return b.String()
}

func isRuleRow(cells []screenCell) bool {
	t := strings.TrimSpace(cellsText(cells))
	return (strings.HasPrefix(t, "──") && strings.HasSuffix(t, "─")) ||
		(strings.HasPrefix(t, "━━") && strings.HasSuffix(t, "━"))
}

const (
	// claudeFooterRows and piFooterRows bound the non-blank rows below the
	// box. More than that and the rules found are older output, not the box.
	claudeFooterRows = 12
	piFooterRows     = 6
)

func footerWithin(lines [][]screenCell, after, limit int) bool {
	n := 0
	for _, l := range lines[after+1:] {
		if strings.TrimSpace(cellsText(l)) != "" {
			n++
		}
	}
	return n <= limit
}

// claudeBoxRows returns the rows of claude's input box without the "❯ " that
// starts it: the row after a rule that begins with ❯, up to the next rule.
func claudeBoxRows(lines [][]screenCell) ([][]screenCell, bool) {
	for i := len(lines) - 1; i > 0; i-- {
		if len(lines[i]) == 0 || lines[i][0].r != '❯' || !isRuleRow(lines[i-1]) {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if !isRuleRow(lines[j]) {
				continue
			}
			if !footerWithin(lines, j, claudeFooterRows) {
				return nil, false
			}
			first := lines[i][1:]
			if len(first) > 0 && first[0].blank() {
				first = first[1:]
			}
			return append([][]screenCell{first}, lines[i+1:j]...), true
		}
		return nil, false
	}
	return nil, false
}

// piBoxRows returns the rows between the last two rules of pi's screen.
func piBoxRows(lines [][]screenCell) ([][]screenCell, bool) {
	bottom := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if !isRuleRow(lines[i]) {
			continue
		}
		if bottom < 0 {
			bottom = i
			continue
		}
		if bottom == i+1 || !footerWithin(lines, bottom, piFooterRows) {
			return nil, false
		}
		return lines[i+1 : bottom], true
	}
	return nil, false
}

func boxRows(backend, pane string) ([][]screenCell, bool) {
	switch backend {
	case "claude-code":
		return claudeBoxRows(parseScreen(pane))
	case "pi":
		return piBoxRows(parseScreen(pane))
	}
	return nil, false
}

// boxIsBlank: one row with nothing in it but, at most, the cursor at its start.
func boxIsBlank(rows [][]screenCell) bool {
	if len(rows) != 1 {
		return false
	}
	for i, c := range rows[0] {
		if !c.blank() || (c.rev && i != 0) {
			return false
		}
	}
	return true
}

// boxShowsDimHint: every character is dim apart from the cursor cell at the
// start of the box. A cursor on a character needs dim text after it, or it
// would be one typed character.
func boxShowsDimHint(rows [][]screenCell) bool {
	if len(rows) == 0 {
		return false
	}
	dimSeen := false
	for n, row := range rows {
		rowDim := false
		for i, c := range row {
			cursor := n == 0 && i == 0 && c.rev
			switch {
			case c.rev && !cursor:
				return false
			case cursor || c.blank():
			case !c.dim:
				return false
			default:
				rowDim, dimSeen = true, true
			}
		}
		if n > 0 && !rowDim {
			return false
		}
	}
	return dimSeen
}

// claudePlaceholder matches the placeholder texts built into Claude Code: the
// "Try …" examples of a fresh session and the queued-message hints.
var claudePlaceholder = regexp.MustCompile(`^(Try "(fix lint errors|fix typecheck errors|how does .+ work\?|refactor .+|how do I log an error\?|edit .+ to…|write a test for .+|create a util logging\.py that…)"` +
	`|Press up to edit queued messages(, Enter to send them now)?` +
	`|Press up to select a queued message(, then Enter to edit it| to edit, or Enter to send them now))$`)

// boxShowsClaudePlaceholder is the NO_COLOR form: the cursor on the first
// character and the rest plain, so only the CLI's own wording tells it apart.
func boxShowsClaudePlaceholder(rows [][]screenCell) bool {
	if len(rows) == 0 || len(rows[0]) == 0 || !rows[0][0].rev {
		return false
	}
	var words []string
	for n, row := range rows {
		for i, c := range row {
			if c.rev && (n != 0 || i != 0) {
				return false
			}
		}
		words = append(words, strings.Fields(cellsText(row))...)
	}
	return claudePlaceholder.MatchString(strings.Join(words, " "))
}

// boxFree reports whether the rows of an agent's input box prove it empty.
func boxFree(backend string, rows [][]screenCell) bool {
	switch backend {
	case "claude-code":
		return boxIsBlank(rows) || boxShowsDimHint(rows) || boxShowsClaudePlaceholder(rows)
	case "pi":
		// pi has no placeholder and always draws its cursor.
		return boxIsBlank(rows) && len(rows[0]) > 0 && rows[0][0].rev
	}
	return false
}

// checkInputBox returns nil when pane proves the input box of a session of
// this backend empty, and otherwise why not. Pure: no tmux, no clock.
func checkInputBox(backend, pane string) *inputBoxNotFree {
	switch backend {
	case "claude-code", "pi":
	case "":
		return &inputBoxNotFree{reason: "datawatch does not know which agent this session runs, so it cannot tell whether its input box is empty"}
	default:
		if IsPromptBackend(backend) {
			return &inputBoxNotFree{reason: backend + " runs one prompt and has no input box"}
		}
		return &inputBoxNotFree{reason: fmt.Sprintf("datawatch cannot tell whether the input box of a %s session is empty", backend)}
	}
	rows, ok := boxRows(backend, pane)
	if !ok {
		return &inputBoxNotFree{reason: reasonNoBox}
	}
	if !boxFree(backend, rows) {
		return &inputBoxNotFree{reason: reasonBoxHoldsText, holdsText: true}
	}
	return nil
}

// pasteChips are what the two agents draw for pasted text, spaces removed.
var pasteChips = regexp.MustCompile(`\[(Pastedtext|Image|paste)#\d+[^\]]*\]`)

func withoutSpaces(s string) string { return strings.Join(strings.Fields(s), "") }

// textBesideOurs reports that the box shows typed text which is not part of
// sent, the text datawatch has just typed: someone else's words are in the box
// and Enter would submit them. Dim text and whatever follows the cursor at the
// end of the line are hints. A screen with no box answers false: the other
// checks on that screen decide.
func textBesideOurs(backend, pane, sent string) bool {
	rows, ok := boxRows(backend, pane)
	if !ok || boxFree(backend, rows) {
		return false
	}
	var b strings.Builder
scan:
	for _, row := range rows {
		var plain strings.Builder
		hinted := false
		for i, c := range row {
			// The cursor is one reverse cell; a paste chip under it is many.
			if c.rev && c.blank() && (i == 0 || !row[i-1].rev) && (i+1 == len(row) || !row[i+1].rev) {
				b.WriteString(plain.String())
				break scan
			}
			switch {
			case c.dim:
				hinted = hinted || !c.blank()
			case !c.blank():
				plain.WriteRune(c.r)
			}
		}
		// A hint row ("⏎ to send · …") has only its separators undimmed.
		if hinted && !strings.ContainsFunc(plain.String(), func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			continue
		}
		b.WriteString(plain.String())
	}
	rest := pasteChips.ReplaceAllString(withoutSpaces(pasteChips.ReplaceAllString(b.String(), "")), "")
	return rest != "" && !strings.Contains(withoutSpaces(sent), rest)
}

// ── enforcement in the session manager ──────────────────────────────────────

// needsFreeBox reports a send that is held to the check: everything held to
// the prompt rules, except the answer to a start-up dialog, which has no box.
func needsFreeBox(source string, guarded bool, snap *Session) bool {
	return guarded && source != StartupAcceptSource && snap.OutputMode != "chat"
}

// inputBoxCheck reads the live screen of snap and returns nil when its input
// box is proven empty.
func (m *Manager) inputBoxCheck(snap *Session) error {
	if r := snap.OneTimeShell; r != nil && r.Held != "" {
		// A held one-time command keeps the reason it was held for.
		return &inputBoxNotFree{reason: r.Held}
	}
	if snap.Subprocess {
		return &inputBoxNotFree{reason: "this session runs one command and has no input box"}
	}
	pane := ""
	if snap.BackendFamily == "claude-code" || snap.BackendFamily == "pi" {
		var err error
		if pane, err = m.tmux.CapturePaneLiveTail(snap.TmuxSession); err != nil {
			return &inputBoxNotFree{reason: reasonUnreadable}
		}
	}
	if held := checkInputBox(snap.BackendFamily, pane); held != nil {
		return held
	}
	return nil
}

// lockTyping lets one checked send at a time into a session, so two of them
// cannot both find the box empty and type into it together.
func (m *Manager) lockTyping(fullID string) (unlock func()) {
	l, _ := m.typingLocks.LoadOrStore(fullID, &sync.Mutex{})
	mu := l.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
