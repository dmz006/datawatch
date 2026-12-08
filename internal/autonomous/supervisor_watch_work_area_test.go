// Source: docs/howto/automation-supervisor-watch.md, the work_area_fallback finding.

package autonomous

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/workarea"
)

func TestWorkAreaFallbackIsOneFindingPerProject(t *testing.T) {
	m := swNewManager(t)
	base, other := filepath.Join(t.TempDir(), "own"), t.TempDir()
	cfg := m.Config()
	cfg.WorktreeBaseRepo = base
	m.SetConfig(cfg)
	folders := map[string]string{"own": other}
	freshAreas := func() *workarea.Local {
		return workarea.NewLocal(workarea.Lookups{
			Project: func(name string) (workarea.ProjectRecord, bool) {
				dir, ok := folders[name]
				return workarea.ProjectRecord{Dir: dir}, ok
			},
			BaseRepo: m.MergeBaseRepo,
		})
	}
	open := func() map[string]string {
		m.supervisorWatchPoll(time.Now(), SupervisorWatchConfig{})
		got := map[string]string{}
		for _, f := range m.supervisorWatchList() {
			if f.Kind == SupervisorWatchWorkAreaFallback && !f.Resolved {
				got[f.Subject] = f.Text
			}
		}
		return got
	}

	areas := freshAreas()
	m.SetAreas(areas)
	for _, project := range []string{"alpha", "alpha", "beta"} {
		if _, err := areas.ForProject(context.Background(), project); err != nil {
			t.Fatal(err)
		}
	}
	got := open()
	if len(got) != 3 {
		t.Fatalf("open findings = %v, want one each for alpha, beta and own", got)
	}
	for _, want := range []string{"alpha", base} {
		if !strings.Contains(got["alpha"], want) {
			t.Errorf("alpha text %q does not name %q", got["alpha"], want)
		}
	}
	for _, want := range []string{"own", other, base} {
		if !strings.Contains(got["own"], want) {
			t.Errorf("own text %q does not name %q", got["own"], want)
		}
	}

	m.SetAreas(freshAreas())
	if got := open(); len(got) != 3 {
		t.Fatalf("after a restart open findings = %v, want all three kept", got)
	}

	folders["alpha"] = t.TempDir()
	folders["own"] = base
	if got := open(); len(got) != 1 || got["beta"] == "" {
		t.Fatalf("open findings = %v, want only beta once the others have their own folder", got)
	}
}
