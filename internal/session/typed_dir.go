package session

import (
	"errors"
	"fmt"
	"strings"
)

// ErrControlCharInDir refuses a project folder whose path cannot be typed into
// a pane as written.
var ErrControlCharInDir = errors.New("the path holds a control character")

// checkTypedDir is asked before a launch: backends type the project folder into
// the pane, where a control character is a key press whatever the quoting.
func checkTypedDir(dir string) error {
	if strings.ContainsFunc(dir, isControlRune) {
		return fmt.Errorf("project dir %q refused: %w", dir, ErrControlCharInDir)
	}
	return nil
}
