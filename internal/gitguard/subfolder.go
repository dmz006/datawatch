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

// Inherited, these move git off the repository it finds from its own folder.
// They are git's --local-env-vars plus namespace and the two discovery limits.
var repoPickingEnv = map[string]bool{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_COMMON_DIR": true, "GIT_CONFIG": true,
	"GIT_CONFIG_COUNT": true, "GIT_CONFIG_PARAMETERS": true, "GIT_DIR": true, "GIT_GRAFT_FILE": true,
	"GIT_IMPLICIT_WORK_TREE": true, "GIT_INDEX_FILE": true, "GIT_NO_REPLACE_OBJECTS": true,
	"GIT_OBJECT_DIRECTORY": true, "GIT_PREFIX": true, "GIT_REPLACE_REF_BASE": true,
	"GIT_SHALLOW_FILE": true, "GIT_WORK_TREE": true,
	"GIT_NAMESPACE": true, "GIT_CEILING_DIRECTORIES": true, "GIT_DISCOVERY_ACROSS_FILESYSTEM": true,
}

func OwnRepoEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if name, _, _ := strings.Cut(kv, "="); !repoPickingEnv[strings.ToUpper(name)] {
			out = append(out, kv)
		}
	}
	return out
}

func ClassifyFolder(ctx context.Context, dir string) (Folder, error) {
	existing, missing, err := resolveFolder(dir)
	if err != nil {
		return Folder{}, err
	}
	asked := filepath.Join(append([]string{existing}, missing...)...)

	out, runErr := revParse(ctx, existing, "--show-toplevel")
	if runErr != nil {
		found, err := gitEntryAtOrAbove(existing)
		if err != nil {
			return Folder{}, err
		}
		if found {
			return Folder{}, fmt.Errorf("git top level of %s: %w", existing, runErr)
		}
		// A bare repository has no .git entry, so only git can say it is there.
		return classifyWithoutWorkTree(ctx, asked, existing, missing)
	}

	printed := strings.TrimSuffix(out, "\n")
	if printed == "" {
		return Folder{}, fmt.Errorf("git named no top level for %s", existing)
	}
	f, err := folderUnder(printed, asked, existing, missing)
	if err != nil {
		return Folder{}, err
	}
	dotGit, err := os.Stat(filepath.Join(f.Top, ".git"))
	if err != nil {
		return Folder{}, fmt.Errorf("examine the .git entry of %s: %w", f.Top, err)
	}
	if err := refuseBorrowedRepository(f.Top); err != nil {
		return Folder{}, err
	}
	f.TopGitIsFile = dotGit.Mode().IsRegular()
	return f, nil
}

func revParse(ctx context.Context, dir string, what ...string) (string, error) {
	args := append([]string{"-c", "core.fsmonitor=false", "-C", dir, "rev-parse"}, what...)
	cmd := exec.CommandContext(ctx, "git", args...) // #nosec G204 -- fixed arguments; dir is a resolved folder passed as the -C value
	// The error text is read below, so it must not be translated.
	cmd.Env = append(OwnRepoEnv(os.Environ()), "LC_ALL=C")
	out, err := cmd.Output()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
	}
	return string(out), err
}

func classifyWithoutWorkTree(ctx context.Context, asked, existing string, missing []string) (Folder, error) {
	out, err := revParse(ctx, existing, "--is-bare-repository", "--absolute-git-dir")
	if err != nil {
		if strings.Contains(err.Error(), "not a git repository") {
			return Folder{Kind: FolderNoRepo, Dir: asked}, nil
		}
		return Folder{}, fmt.Errorf("ask git for a repository at %s: %w", existing, err)
	}
	bare, gitDir, _ := strings.Cut(strings.TrimSuffix(out, "\n"), "\n")
	if bare != "true" {
		return Folder{}, fmt.Errorf("%s is inside the git folder %s", existing, gitDir)
	}
	return folderUnder(gitDir, asked, existing, missing)
}

func folderUnder(named, asked, existing string, missing []string) (Folder, error) {
	top, err := filepath.EvalSymlinks(filepath.FromSlash(named))
	if err != nil {
		return Folder{}, fmt.Errorf("resolve repository top %s: %w", named, err)
	}
	below, err := namesBelow(top, existing)
	if err != nil {
		return Folder{}, err
	}
	below = append(below, missing...)
	kind := FolderSubfolder
	if len(below) == 0 {
		kind = FolderOwnTop
	}
	return Folder{Kind: kind, Dir: asked, Top: top, Prefix: strings.Join(below, "/")}, nil
}

// A planted .git file or link can lend a folder the repository of one above it;
// git then calls the folder a top and changes that repository from there.
func refuseBorrowedRepository(top string) error {
	own, err := gitFoldersOf(top)
	if err != nil {
		return fmt.Errorf("check whose repository %s uses: %w", top, err)
	}
	if len(own) == 0 {
		return fmt.Errorf("the .git entry of %s names no git folder", top)
	}
	for below := top; below != filepath.Dir(below); below = filepath.Dir(below) {
		above := filepath.Dir(below)
		theirs, err := gitFoldersOf(above)
		if err != nil {
			return fmt.Errorf("check whose repository %s uses: %w", top, err)
		}
		for _, folder := range theirs {
			if os.SameFile(own[0], folder) {
				return fmt.Errorf("%s uses the repository of %s above it", top, above)
			}
		}
	}
	return nil
}

// The common folder counts too: below a linked worktree either one can be lent.
// The folder's own git folder comes first.
func gitFoldersOf(dir string) ([]os.FileInfo, error) {
	gitDir := filepath.Join(dir, ".git")
	info, err := statIfThere(gitDir)
	if err != nil {
		return nil, err
	}
	if info != nil && info.Mode().IsRegular() {
		content, err := os.ReadFile(gitDir) // #nosec G304 -- the .git file of a folder being classified
		if err != nil {
			return nil, err
		}
		named, ok := strings.CutPrefix(string(content), "gitdir: ")
		if !ok {
			return nil, nil
		}
		gitDir = namedFrom(dir, named)
		if info, err = statIfThere(gitDir); err != nil {
			return nil, err
		}
	}
	if info == nil || !info.IsDir() {
		return nil, nil
	}
	folders := []os.FileInfo{info}
	content, err := os.ReadFile(gitDir + string(filepath.Separator) + "commondir") // #nosec G304 -- inside the git folder found above
	if errors.Is(err, fs.ErrNotExist) {
		return folders, nil
	}
	if err != nil {
		return nil, err
	}
	common, err := statIfThere(namedFrom(gitDir, string(content)))
	if err != nil {
		return nil, err
	}
	if common != nil {
		folders = append(folders, common)
	}
	return folders, nil
}

// No Join or Clean: git follows a link before any ".." that comes after it.
func namedFrom(base, named string) string {
	named = filepath.FromSlash(strings.TrimRight(named, "\r\n"))
	if filepath.IsAbs(named) {
		return named
	}
	return base + string(filepath.Separator) + named
}

func statIfThere(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return info, err
}

func IsHomeFolder(folder string) (bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return false, err
	}
	homeInfo, err := os.Stat(home)
	if err != nil {
		return false, fmt.Errorf("examine the home folder %s: %w", home, err)
	}
	info, err := os.Stat(folder)
	if err != nil {
		return false, fmt.Errorf("examine folder %s: %w", folder, err)
	}
	return os.SameFile(homeInfo, info), nil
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
