// A worker's finish signal does not turn a claude run that exited non-zero into
// completed work: the signal can be applied before any watcher reads the
// failure, after the daemon was down for example.

package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFinishSignalDoesNotCompleteAFailedClaudeRun(t *testing.T) {
	for name, leave := range map[string]func(t *testing.T, l *launch){
		"leftover shell shows the failure": func(_ *testing.T, l *launch) { l.screen(failScreen, paneBareShell) },
		"terminal closed, the log has the failure": func(t *testing.T, l *launch) {
			writeOutputLog(t, l, goneLog)
			l.closeTerminal(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLaunch(t, func(s *Session) { s.OneShot = true })
			path := l.mgr.FinishSignalPath(l.sess)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			writeSignal(t, l.mgr, l.sess, "made-up summary", 2*finishSignalGrace+time.Second)
			leave(t, l)
			if ended := l.mgr.ApplyFinishSignals(); len(ended) != 0 {
				t.Fatalf("ended as finished: %v", ended)
			}
			l.mgr.WaitBackground()
			stillFailed(t, l)
		})
	}
}
