package config

import (
	"reflect"
	"testing"
)

// Source: docs/howto/automata-defect-queue.md, "How the tiny-fix lane works": By default the list holds only cmd/**, for the whole daemon or for one project.
func TestDefectQueueShippedOperatorVisibleListIsGeneral(t *testing.T) {
	var d DefectQueueConfig
	want := []string{"cmd/**"}
	if got := d.EffectiveTinyFix().OperatorVisiblePathGlobs; !reflect.DeepEqual(got, want) {
		t.Fatalf("block default = %v, want %v", got, want)
	}
	if err := d.Set("projects.site.tiny_fix.operator_visible_path_globs", "web/**,api/**"); err != nil {
		t.Fatal(err)
	}
	if got := d.EffectiveForProject("other").TinyFix.OperatorVisiblePathGlobs; !reflect.DeepEqual(got, want) {
		t.Fatalf("project without an entry = %v, want %v", got, want)
	}
	if got := d.EffectiveForProject("site").TinyFix.OperatorVisiblePathGlobs; !reflect.DeepEqual(got, []string{"web/**", "api/**"}) {
		t.Fatalf("project with a list = %v", got)
	}
}
