package acceptance

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const maxChangedFiles = 200

// Changes implements Differ. No external diff or text conversion program set
// in the repository is run.
func (g Git) Changes(ctx context.Context, from, to Subject, limit int) ([]ChangedFile, string, error) {
	if from.Repo != to.Repo {
		return nil, "", errors.New("the two versions are in different repositories")
	}
	a, err := exactCommit(ctx, from)
	if err != nil {
		return nil, "", err
	}
	b, err := exactCommit(ctx, to)
	if err != nil {
		return nil, "", err
	}
	flags := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames"}
	names, err := git(ctx, to.Repo, nil, append(append([]string(nil), flags...), "--name-status", "-z", a, b, "--")...)
	if err != nil {
		return nil, "", err
	}
	fields := strings.Split(strings.TrimSuffix(string(names), "\x00"), "\x00")
	if len(fields) < 2 {
		return nil, "", nil
	}
	if len(fields)/2 > maxChangedFiles {
		return nil, "", fmt.Errorf("%d files changed, more than %d", len(fields)/2, maxChangedFiles)
	}
	var files []ChangedFile
	size := 0
	for i := 0; i+1 < len(fields); i += 2 {
		f := ChangedFile{Path: fields[i+1], Deleted: fields[i] == "D"}
		if !f.Deleted {
			data, ok, err := g.ReadFile(ctx, to, f.Path)
			if err != nil {
				return nil, "", err
			}
			if !ok {
				return nil, "", fmt.Errorf("%q could not be read at the version", f.Path)
			}
			if size += len(data); size > limit {
				return nil, "", fmt.Errorf("the changed files are more than %d bytes", limit)
			}
			f.Content = data
		}
		files = append(files, f)
	}
	diff, err := git(ctx, to.Repo, nil, append(append([]string(nil), flags...), a, b, "--")...)
	if err != nil {
		return nil, "", err
	}
	if size+len(diff) > limit {
		return nil, "", fmt.Errorf("the change is more than %d bytes", limit)
	}
	return files, string(diff), nil
}
