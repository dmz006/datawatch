package autonomous

import (
	"os"
	"path/filepath"
	"testing"
)

// When the script cannot be looked up for any reason other than "it is not
// there", the project is not treated as having no smoke script.
func TestProjectSmokeScriptLookupFailureKeepsTheBlock(t *testing.T) {
	dir := t.TempDir()
	if !projectHasNoSmokeScript(dir) {
		t.Fatal("a readable project without the script must count as having none")
	}
	// "scripts" is a file, so the lookup fails with an error that is not
	// "does not exist".
	if err := os.WriteFile(filepath.Join(dir, "scripts"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if projectHasNoSmokeScript(dir) {
		t.Fatal("a failed lookup must keep the block")
	}
}
