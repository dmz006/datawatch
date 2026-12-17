package autonomous

import (
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

func TestTheWaitingWakeAlertSaysWaitingWakesAreKeptAcrossARestart(t *testing.T) {
	var body string
	set := &SupervisorWakeSet{memory: supervisorloop.NewWakeSendMemory(), closed: true}
	set.cfg.Alert = func(n alerts.Notice) {
		_, b := n.Text()
		body = b
	}
	set.wait([]supervisorloop.WakeEvent{{Kind: "task_held", AutomatonID: "a1"}}, "no supervisor session can take input now")
	if strings.Contains(body, "a restart drops") || !strings.Contains(body, "kept across a daemon restart") {
		t.Fatalf("alert text: %q", body)
	}
}
