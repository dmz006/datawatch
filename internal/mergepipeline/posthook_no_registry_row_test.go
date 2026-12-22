package mergepipeline

import (
	"context"
	"strings"
	"testing"
)

// Decision of 2026-11-17 (q-18e8d711): "the same README.md plus HISTORY.md
// with shipped work by release", so a ship writes no registry row.
func TestShipNoLongerWritesARegistryRow(t *testing.T) {
	for _, writeThrough := range []bool{false, true} {
		name := "readme_path"
		if writeThrough {
			name = "plan_record_path"
		}
		t.Run(name, func(t *testing.T) {
			dir := smokeRepo(t)
			before := getFile(t, dir, "registry.md")
			ship := &smokeShip{}
			newFakeHostingService(t, ship)
			writer := &fakeRecordWriter{note: "created a plan record"}
			r := &Runner{
				VersionFiles: testVersionFiles, Dir: dir, Project: "smoke",
				Resolver: smokePipeline(t), Ship: ship, PlanRecords: writer,
				PostShip: PostShipSettings{
					Enabled:            true,
					WriteThrough:       writeThrough,
					RegistryFile:       "registry.md",
					RegistryRowPattern: "| smoke |",
					Hooks:              []PostShipHook{{Name: "registry-row", Builtin: "registry_row", Enabled: true}},
				},
			}
			res, err := r.Run(context.Background(), RunRequest{Title: "retire the row", Branches: []string{"feature"}, AutomatonID: "prd-1"})
			if err != nil || res.Run.Result != "ok" {
				t.Fatalf("the ship must succeed: %q err %v", res.Run.Result, err)
			}
			if got := getFile(t, dir, "registry.md"); got != before {
				t.Errorf("the registry file was written:\n%s", got)
			}
			if len(writer.rows) != 0 {
				t.Errorf("a plan record was written: %+v", writer.rows)
			}
			var found bool
			for _, s := range res.Run.Steps {
				if s.Step != "registry-row" {
					continue
				}
				found = true
				if !strings.Contains(s.Detail, "retired") {
					t.Errorf("the step must say the built-in is retired, got result %q detail %q", s.Result, s.Detail)
				}
			}
			if !found {
				t.Errorf("the listed hook left no step: %v", stepResults(res.Run))
			}
		})
	}
}

// docs/howto/post-ship-hooks.md: the other four built-ins keep running when
// the retired registry_row is listed beside them.
func TestRetiredRegistryRowLeavesTheOtherBuiltinsRunning(t *testing.T) {
	dir := smokeRepo(t)
	ship := &smokeShip{}
	newFakeHostingService(t, ship)
	nf := &smokeNotifier{}
	spy := &markCompletedSpy{}
	r := &Runner{
		VersionFiles: testVersionFiles, Dir: dir, Project: "smoke",
		Resolver: smokePipeline(t), Ship: ship, Notifier: nf, Completer: spy,
		PostShip: PostShipSettings{
			Enabled:             true,
			RegistryFile:        "registry.md",
			RegistryRowPattern:  "| smoke |",
			CompanionRepository: "org/companion",
			IssueTitleTemplate:  "Shipped {project} {version}",
			NotifyTemplate:      "{project} {version} is live",
			Hooks: []PostShipHook{
				{Name: "companion-issue", Builtin: "parity_issue", Enabled: true},
				{Name: "release-tag", Builtin: "tag", Enabled: true},
				{Name: "registry-row", Builtin: "registry_row", Enabled: true},
				{Name: "say", Builtin: "notify", Enabled: true},
				{Name: "done", Builtin: "mark_completed", Enabled: true},
			},
		},
	}
	res, err := r.Run(context.Background(), RunRequest{Title: "keep the rest", Branches: []string{"feature"}, AutomatonID: "prd-1"})
	if err != nil || res.Run.Result != "ok" {
		t.Fatalf("the ship must succeed: %q err %v", res.Run.Result, err)
	}
	got := stepResults(res.Run)
	if got["registry-row"] != "skipped" {
		t.Errorf("hook registry-row: result %q, want skipped (%v)", got["registry-row"], got)
	}
	for _, name := range []string{"companion-issue", "release-tag", "say", "done"} {
		if got[name] != "ok" {
			t.Errorf("hook %s: result %q, want ok (%v)", name, got[name], got)
		}
	}
	if ship.issueCount() != 1 {
		t.Errorf("parity_issue filed %d issues, want 1", ship.issueCount())
	}
	var tagged bool
	for _, c := range ship.calls {
		tagged = tagged || strings.HasPrefix(c, "tag ")
	}
	if !tagged {
		t.Errorf("tag built-in did not run: %v", ship.calls)
	}
	if texts := nf.delivered(); len(texts) != 1 {
		t.Errorf("notify delivered %v, want one message", texts)
	}
	if len(spy.calls) != 1 {
		t.Errorf("mark_completed made %d calls, want 1", len(spy.calls))
	}
	if strings.Contains(getFile(t, dir, "registry.md"), "Shipped") {
		t.Errorf("the registry file was written")
	}
}
