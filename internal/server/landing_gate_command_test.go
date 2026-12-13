package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/mergepipeline"
	"gopkg.in/yaml.v3"
)

// restartStepFile gives the project in dir a pipeline of one deploy step
// written as a command, and returns the file that command creates.
func restartStepFile(t *testing.T, dir string) string {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "restarted")
	def := "steps:\n  - name: restart\n    kind: deploy\n    command: touch '" + marker + "'\n"
	if err := os.MkdirAll(filepath.Join(dir, ".datawatch"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".datawatch", "merge-pipeline.yaml"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte(".datawatch/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return marker
}

func restarted(marker string) bool {
	_, err := os.Stat(marker)
	return err == nil
}

// Source: design read 2, section 1 change 4: "a deploy that restarts the daemon takes the gate alone".
func TestCommandDeployStepWaitsForOtherLandings(t *testing.T) {
	ship := newGateShip()
	s, _, own, second, _, secondDir := twoProjectServer(t, ship)
	marker := restartStepFile(t, secondDir)
	release := make(chan struct{})
	ship.holdFirst = release
	landed := make(chan *httptest.ResponseRecorder, 1)
	go func() { landed <- landOnce(s, own) }()
	landingWaitFor(t, "the first landing at its push", func() bool { return ship.total.Load() == 1 })

	other := make(chan *httptest.ResponseRecorder, 1)
	go func() { other <- landOnce(s, second) }()
	time.Sleep(time.Second)
	early := restarted(marker)
	close(release)
	<-landed
	rec := <-other
	if early {
		t.Errorf("the command deploy step ran while another project was between its push and its record")
	}
	if rec.Code != http.StatusOK || !restarted(marker) {
		t.Errorf("the run with the command deploy step: %d %s, ran=%v", rec.Code, rec.Body, restarted(marker))
	}
}

func loopManager(t *testing.T) (*autonomous.Manager, string) {
	t.Helper()
	repo := newPostShipRepo(t)
	_, mgr := liveAPIServer(t, repo)
	return mgr, restartStepFile(t, repo)
}

func waitsForALanding(t *testing.T, marker string, step func() error) {
	t.Helper()
	other, ok := daemonLandingGate.TryShared()
	if !ok {
		t.Fatal("the gate is not free")
	}
	defer other.Release()
	done := make(chan error, 1)
	go func() { done <- step() }()
	time.Sleep(time.Second)
	if restarted(marker) {
		t.Errorf("the deploy ran while another landing held the gate")
	}
	other.Release()
	select {
	case err := <-done:
		if err != nil || !restarted(marker) {
			t.Errorf("after the landing: err=%v, ran=%v", err, restarted(marker))
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the deploy never ran after the landing ended")
	}
}

// Source: design read 2, section 1 change 4: "a deploy that restarts the daemon takes the gate alone".
func TestSupervisorLoopDeployWaitsForLandings(t *testing.T) {
	mgr, marker := loopManager(t)
	waitsForALanding(t, marker, func() error {
		_, err := supervisorLoopDeploy(context.Background(), mgr, t.TempDir(), config.MergePipelineConfig{})
		return err
	})
}

// Source: design read 2, section 1 change 4: "a deploy that restarts the daemon takes the gate alone".
func TestSupervisorLoopMergeCommandDeployWaitsForLandings(t *testing.T) {
	mgr, marker := loopManager(t)
	repo := mgr.MergeBaseRepo()
	def := mergepipeline.DefaultDefinition()
	def.Steps[len(def.Steps)-1] = mergepipeline.Step{Name: "restart", Kind: mergepipeline.KindDeploy, Command: "touch '" + marker + "'"}
	raw, err := yaml.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".datawatch", "merge-pipeline.yaml"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	_, sel := eligibleSelection(t, mgr, repo)
	waitsForALanding(t, marker, func() error {
		_, err := supervisorLoopMergeSelected(context.Background(), mgr, t.TempDir(),
			config.MergePipelineConfig{VersionFiles: isolateVersionFiles}, sel)
		return err
	})
}
