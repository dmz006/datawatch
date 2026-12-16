package reqsource

import (
	"os"
	"path/filepath"
	"testing"
)

// Source: review RV-FM-B7-11 step 3 (each new condition needs a test); a refused save writes no enabled record.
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
