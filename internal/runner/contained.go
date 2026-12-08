package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"

	"github.com/dmz006/datawatch/internal/proclimit"
)

// checkOutputBytes is how much of the end of a contained command's output is kept.
const checkOutputBytes = 1 << 20

// Output goes to a file, not a pipe, so the run never waits on a process the command left behind.
// A killed run cannot remove the file, so an isolated run puts dir in its scratch folder.
func runContained(ctx context.Context, cmd *exec.Cmd, out *bytes.Buffer, dir string) error {
	f, err := os.CreateTemp(dir, "dw-merge-check-*.log")
	if err != nil {
		return err
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	cmd.Stdout, cmd.Stderr = f, f
	stop := ownProcessGroup(cmd)
	// The context's limit covers everything the command starts, in whatever process group.
	finish, err := proclimit.Prepare(ctx, cmd)
	if err != nil {
		return err
	}
	err = cmd.Run()
	limit := finish()
	stop()
	proclimit.NoteLeft(ctx, limit.Left)
	if limit.Failed != "" && ctx.Err() == nil {
		err = errors.Join(&proclimit.LimitError{Why: limit.Failed}, err)
	}
	if size, serr := f.Seek(0, io.SeekEnd); serr == nil {
		from := size - checkOutputBytes
		if from < 0 {
			from = 0
		}
		if _, serr = f.Seek(from, io.SeekStart); serr == nil {
			_, _ = io.Copy(out, f)
		}
	}
	return err
}
