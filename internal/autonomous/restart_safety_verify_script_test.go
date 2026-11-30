//go:build linux

package autonomous

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A script run under the memory watchdog must be found alive by a restarted
// daemon. Its record carried no process id while it ran, so the restarted
// daemon took it for dead and started a second copy beside it.
func TestRestartFindsAWatchdogVerificationRunAlive(t *testing.T) {
	prev := verificationRunRoot()
	SetVerificationRunRoot(filepath.Join(t.TempDir(), "runs"))
	t.Cleanup(func() { SetVerificationRunRoot(prev) })

	project := t.TempDir()
	gate := filepath.Join(project, "gate")
	body := "#!/usr/bin/env bash\nfor i in $(seq 1 600); do [ -e gate ] && exit 0; sleep 0.05; done\nexit 1\n"
	if err := os.WriteFile(filepath.Join(project, "check.sh"), []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_, _, _ = runVerificationScriptCapped("check.sh", project, &verifyLaunch{Path: VerifyCeilingWatchdog, CeilingMB: 4096})
	}()
	t.Cleanup(func() {
		_ = os.WriteFile(gate, nil, 0o600)
		<-finished
	})

	deadline := time.Now().Add(10 * time.Second)
	for !verificationScriptRunAlive(project, "check.sh") {
		if time.Now().After(deadline) {
			t.Fatal("the running script's record does not show it alive: a restarted daemon starts a second copy")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
