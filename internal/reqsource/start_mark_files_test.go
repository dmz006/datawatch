package reqsource

import (
	"os"
	"path/filepath"
	"testing"
)

// Review RV-FM-B7-11 step 3: every new condition needs a test. A value that
// cannot be encoded must fail the save, and the enabled record must not follow.
func TestStartMarkFilesSaveRefusesAValueThatWillNotEncode(t *testing.T) {
	dir := markFileFakeDir(t)
	files := StartMarkFiles{Dir: dir, Mark: "start_mark.json", Enabled: "enabled"}
	if err := files.Save(make(chan int)); err == nil {
		t.Fatal("Save of a value JSON cannot encode returned nil, want an error")
	}
	if _, err := os.Stat(filepath.Join(dir, "enabled")); !os.IsNotExist(err) {
		t.Fatalf("enabled record exists after a refused save (stat err %v), want none", err)
	}
}
