package mergepipeline

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
)

// FN2-B5-29: the start-time reader shared with autonomous is the one with the
// ')' check; the FX-FN-B5-29 leftover says a bracketless stat line must report
// not found, not a misread field.
func TestReadProcessStartRefusesAStatLineWithoutABracket(t *testing.T) {
	pidDir := filepath.Join(t.TempDir(), strconv.Itoa(os.Getpid()))
	if err := os.MkdirAll(pidDir, 0o750); err != nil {
		t.Fatal(err)
	}
	// A stat style line with no ')' and more than 20 fields: fields 0..24.
	line := "1234 R " + strings.Repeat("7 ", 22) + "1\n"
	if err := os.WriteFile(filepath.Join(pidDir, "stat"), []byte(line), 0o640); err != nil {
		t.Fatal(err)
	}
	restore := autonomous.SetProcessTable(filepath.Dir(pidDir))
	defer restore()
	started, ok := readProcessStart(os.Getpid())
	if ok {
		t.Fatalf("a stat line without ')' must report not found, got started %q", started)
	}
	if started != "" {
		t.Fatalf("a stat line without ')' must report an empty start time, got %q", started)
	}
}
