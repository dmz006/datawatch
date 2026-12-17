// A one-shot worker that has signalled it is finished takes no more messages.
// Anything typed from then until its session ends would be accepted and then
// lost with the session, so it is refused, the sender gets the reason, and the
// session's timeline and an alert name what was not delivered. The signal is a
// file, so a restarted daemon and the CLI refuse the same way.

package session

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dmz006/datawatch/internal/alerts"
)

// ErrSessionFinishing refuses a message for a one-shot worker that has
// signalled. Nothing was typed. It names no session ID: the web app hides a
// notice that names the session on screen.
var ErrSessionFinishing = errors.New("not delivered: this one-shot worker has said it is finished and its session is ending; send the message to another session")

// notDeliveredPreviewLen is how much of a refused message the records name.
const notDeliveredPreviewLen = 80

// signalledAndOpen reports whether sess has signalled and has not ended yet.
// Unlike finishSignalAt it covers every state short of ended: a message typed
// into a signalled worker that reads as rate limited would be lost too.
func signalledAndOpen(dataDir string, sess *Session) bool {
	if dataDir == "" || !finishSignalOffered(sess) || sess.State.IsTerminal() {
		return false
	}
	fi, err := os.Lstat(finishSignalFile(dataDir, sess.FullID))
	return err == nil && fi.Mode().IsRegular()
}

func finishSignalFile(dataDir, fullID string) string {
	return filepath.Join(dataDir, "sessions", fullID, "finish", "finished")
}

// FinishRefusal returns ErrSessionFinishing when a message for the session
// with this full or short ID would be refused now, else nil. It records
// nothing: a caller that is refusing a message uses RefuseIfFinishing.
func (m *Manager) FinishRefusal(id string) error {
	sess, ok := m.GetSession(id)
	if !ok {
		return nil
	}
	snap := m.store.Snapshot(sess)
	if !signalledAndOpen(m.dataDir, &snap) {
		return nil
	}
	return ErrSessionFinishing
}

// RefuseIfFinishing is FinishRefusal for a message being sent now. A refused
// one is named, as what, on the session's timeline and in an alert; the same
// text from the same source is named once.
func (m *Manager) RefuseIfFinishing(id, source, what string) error {
	if err := m.FinishRefusal(id); err != nil {
		sess, ok := m.GetSession(id)
		if ok {
			m.noteNotDelivered(sess.FullID, source, what, what)
		}
		return err
	}
	return nil
}

// SetNotDeliveredHook sets who is told of a refused message: the daemon raises
// an alert on the session.
func (m *Manager) SetNotDeliveredHook(fn func(sessionID string, n alerts.Notice)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notDeliveredHook = fn
}

// noteNotDelivered records one refused message, once for each key.
func (m *Manager) noteNotDelivered(fullID, source, key, what string) {
	m.emitInputAudit(InputAuditEvent{Action: InputAuditRefused, SessionFullID: fullID, Source: source, Length: len(what), Reason: ErrSessionFinishing.Error()})
	if _, told := m.notDelivered.LoadOrStore(fullID+"\x00"+source+"\x00"+key, struct{}{}); told {
		return
	}
	preview := notDeliveredPreview(what)
	sess, ok := m.store.Get(fullID)
	if !ok {
		return
	}
	tracker := m.getTracker(fullID)
	if tracker == nil {
		tracker = ResumeTracker(m.dataDir, sess)
		if m.encKey != nil {
			tracker.SetEncKey(m.encKey)
		}
	}
	if err := tracker.RecordNotDelivered(preview, source); err != nil {
		fmt.Fprintf(os.Stderr, "[warn] finish signal: record the message not delivered to %s: %v\n", fullID, err)
	}
	m.mu.Lock()
	hook := m.notDeliveredHook
	m.mu.Unlock()
	if hook == nil {
		return
	}
	snap := m.store.Snapshot(sess)
	name := snap.Name
	if name == "" {
		name = snap.ID
	}
	hook(fullID, alerts.ExternalNotice(alerts.LevelWarn, "Message not delivered: "+name+" has said it is finished",
		fmt.Sprintf("Not delivered to session %s (via %s): %q. The one-shot worker has said it is finished and its session is ending. Send it to another session.", snap.ID, source, preview)))
}

// forgetNotDelivered drops what was noted about an ended session.
func (m *Manager) forgetNotDelivered(fullID string) {
	m.notDelivered.Range(func(k, _ any) bool {
		if s, ok := k.(string); ok && strings.HasPrefix(s, fullID+"\x00") {
			m.notDelivered.Delete(k)
		}
		return true
	})
}

// notDeliveredPreview is the one line the records show of a refused message.
func notDeliveredPreview(what string) string {
	return truncateRune(strings.Join(strings.Fields(StripANSI(what)), " "), notDeliveredPreviewLen)
}

// refuseRawKeys is the refusal for keys from a terminal view. They arrive one
// at a time, so a session is told about them once. A terminal's own replies to
// the program (escape sequences that are not a paste) are refused without a
// record: nobody sent them.
func (m *Manager) refuseRawKeys(sess *Session, data string) error {
	if err := m.FinishRefusal(sess.FullID); err != nil {
		if !strings.HasPrefix(data, "\x1b") || strings.HasPrefix(data, "\x1b[200~") {
			m.noteNotDelivered(sess.FullID, "terminal-keys", "", "terminal keys, starting "+fmt.Sprintf("%q", notDeliveredPreview(data)))
		}
		return err
	}
	return nil
}

// RefusedBySignal is for a sender with no daemon to ask: it reports
// ErrSessionFinishing for a signalled session of the data folder dataDir and
// puts what was not delivered on the session's timeline.
func RefusedBySignal(dataDir string, sess *Session, source, what string) error {
	if !signalledAndOpen(dataDir, sess) {
		return nil
	}
	if err := ResumeTracker(dataDir, sess).RecordNotDelivered(notDeliveredPreview(what), source); err != nil {
		fmt.Fprintf(os.Stderr, "[warn] finish signal: record the message not delivered to %s: %v\n", sess.FullID, err)
	}
	return ErrSessionFinishing
}

// resumeSignalledWithoutTyping ends the rate limit of a signalled worker
// without typing the resume line, so the signal can end its session.
func (m *Manager) resumeSignalledWithoutTyping(fullID string) {
	sess, ok := m.GetSession(fullID)
	if !ok || m.store.Snapshot(sess).State != StateRateLimited {
		return
	}
	if err := m.SetState(sess.FullID, StateRunning); err != nil {
		fmt.Fprintf(os.Stderr, "[warn] finish signal: end the rate limit of %s: %v\n", fullID, err)
	}
}

// settleSignalledDelivery stops the delivery of a task to a worker that has
// signalled: it has its task, and ending it as undelivered would be wrong.
func (m *Manager) settleSignalledDelivery(fullID string) bool {
	if !m.FinishSignalled(fullID) {
		return false
	}
	m.MarkTaskDelivered(fullID)
	return true
}
