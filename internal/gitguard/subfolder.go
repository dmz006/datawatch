package gitguard

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type FolderKind int

const (
	FolderUnknown FolderKind = iota
	FolderOwnTop
	FolderNoRepo
	FolderSubfolder
)

type Folder struct {
	Kind         FolderKind
	Dir          string // resolved folder asked about
	Top          string // resolved repository top; empty for NoRepo and Unknown
	Prefix       string // Dir relative to Top, slash separated; empty at the top
	TopGitIsFile bool   // Top/.git is a file (linked worktree, submodule, separate git dir)
}

func ClassifyFolder(ctx context.Context, dir string) (Folder, error) {
	if err := ctx.Err(); err != nil {
		return Folder{}, err
	}
	existing, missing, err := resolveFolder(dir)
	if err != nil {
		return Folder{}, err
	}
	asked := filepath.Join(append([]string{existing}, missing...)...)

	cmd := exec.CommandContext(ctx, "git", "-c", "core.fsmonitor=false", "-C", existing, "rev-parse", "--show-toplevel") // #nosec G204 -- fixed arguments; existing is a resolved folder passed as the -C value
	// These would make git answer for another repository.
	for _, kv := range os.Environ() {
		switch name, _, _ := strings.Cut(kv, "="); name {
		case "GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_CEILING_DIRECTORIES":
		default:
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, runErr := cmd.Output()
	if err := ctx.Err(); err != nil {
		return Folder{}, err
	}
	if runErr != nil {
		found, err := gitEntryAtOrAbove(existing)
		if err != nil {
			return Folder{}, err
		}
		if !found {
			return Folder{Kind: FolderNoRepo, Dir: asked}, nil
		}
		var exit *exec.ExitError
		if errors.As(runErr, &exit) {
			return Folder{}, fmt.Errorf("git top level of %s: %w: %s", existing, runErr, strings.TrimSpace(string(exit.Stderr)))
		}
		return Folder{}, fmt.Errorf("git top level of %s: %w", existing, runErr)
	}

	printed := strings.TrimSuffix(string(out), "\n")
	if printed == "" {
		return Folder{}, fmt.Errorf("git named no top level for %s", existing)
	}
	top, err := filepath.EvalSymlinks(filepath.FromSlash(printed))
	if err != nil {
		return Folder{}, fmt.Errorf("resolve repository top %s: %w", printed, err)
	}
	below, err := namesBelow(top, existing)
	if err != nil {
		return Folder{}, err
	}
	below = append(below, missing...)
	dotGit, err := os.Stat(filepath.Join(top, ".git"))
	if err != nil {
		return Folder{}, fmt.Errorf("examine the .git entry of %s: %w", top, err)
	}
	kind := FolderSubfolder
	if len(below) == 0 {
		kind = FolderOwnTop
	}
	return Folder{Kind: kind, Dir: asked, Top: top, Prefix: strings.Join(below, "/"), TopGitIsFile: dotGit.Mode().IsRegular()}, nil
}

func resolveFolder(dir string) (existing string, missing []string, err error) {
	if dir == "" {
		return "", nil, errors.New("no folder given")
	}
	cur := dir
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			break
		}
		parent, name := filepath.Dir(cur), filepath.Base(cur)
		if !errors.Is(err, fs.ErrNotExist) || parent == cur || name == ".." {
			return "", nil, fmt.Errorf("examine folder %s: %w", dir, err)
		}
		missing = append([]string{name}, missing...)
		cur = parent
	}
	// Resolve before Abs, which would drop ".." before any link ahead of it is
	// followed; resolve again as the working directory may itself hold links.
	if existing, err = filepath.EvalSymlinks(cur); err == nil {
		if existing, err = filepath.Abs(existing); err == nil {
			existing, err = filepath.EvalSymlinks(existing)
		}
	}
	if err != nil {
		return "", nil, fmt.Errorf("resolve folder %s: %w", dir, err)
	}
	info, err := os.Stat(existing)
	if err != nil {
		return "", nil, fmt.Errorf("examine folder %s: %w", dir, err)
	}
	if !info.IsDir() {
		return "", nil, fmt.Errorf("not a folder: %s", existing)
	}
	return existing, missing, nil
}

// Folders are compared as files, not text, for case-insensitive filesystems.
func namesBelow(top, dir string) ([]string, error) {
	topInfo, err := os.Stat(top)
	if err != nil {
		return nil, fmt.Errorf("examine repository top %s: %w", top, err)
	}
	var names []string
	for cur := dir; ; cur = filepath.Dir(cur) {
		info, err := os.Stat(cur)
		if err != nil {
			return nil, fmt.Errorf("examine folder %s: %w", cur, err)
		}
		if os.SameFile(info, topInfo) {
			return names, nil
		}
		if filepath.Dir(cur) == cur {
			return nil, fmt.Errorf("repository top %s is not at or above %s", top, dir)
		}
		names = append([]string{filepath.Base(cur)}, names...)
	}
}

func gitEntryAtOrAbove(dir string) (bool, error) {
	for cur := dir; ; cur = filepath.Dir(cur) {
		_, err := os.Lstat(filepath.Join(cur, ".git"))
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("look for .git in %s: %w", cur, err)
		}
		if filepath.Dir(cur) == cur {
			return false, nil
		}
	}
}
