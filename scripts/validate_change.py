#!/usr/bin/env python3
"""validate_change.py: check one change locally with CI's rules; fail only on NEW findings.

  task     format, lint, gosec, gitleaks and govulncheck
  feature  task plus one CodeQL run for the languages whose files changed

The change is the working tree (committed or not, ignored files left out)
compared with the merge base of --base (default: main) and HEAD. A check that
reports findings is run again on the base, and a finding the base also has is
listed as old. CodeQL results are compared with GitHub's open and dismissed
alerts for main instead. A check that cannot run is a failure.

Tool versions and flags follow .github/workflows. Standard library only.
"""

import argparse
import collections
import difflib
import fcntl
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.append(HERE)
import codeql_local_report as codeql_report  # noqa: E402

TASK_CHECKS = ("format", "lint", "gosec", "secrets", "vuln")
FEATURE_CHECKS = TASK_CHECKS + ("codeql",)
CONTEXT = 8  # lines before and after the flagged line that must be identical
SHOW_OLD = 15


class CannotRun(Exception):
    """The check could not give a result. Always reported as a failure."""


def finding(path, line, rule, message, level=""):
    return {"path": path, "line": int(line or 0), "rule": rule, "level": level,
            "message": " ".join((message or "").split())}


# --- matching ------------------------------------------------------------------

def surroundings(lines, line):
    """The flagged line with up to CONTEXT lines each side, or None."""
    if lines is None or not 1 <= line <= len(lines):
        return None
    i = line - 1
    return (tuple(lines[max(0, i - CONTEXT):i]), lines[i],
            tuple(lines[i + 1:i + 1 + CONTEXT]))


def unchanged_lines(old, new):
    """Map new line number to old line number for lines the diff left alone."""
    mapping = {}
    matcher = difflib.SequenceMatcher(None, old, new, autojunk=False)
    for a, b, size in matcher.get_matching_blocks():
        for k in range(size):
            mapping[b + k + 1] = a + k + 1
    return mapping


def match(head, base, head_text, base_text, renames=None, follow_diff=False):
    """Pair each head finding with at most one base finding (each used once).

    A pair has the same rule and file, and the flagged line plus CONTEXT lines
    each side are identical. With follow_diff (both sides come from running the
    same tool here) a pair also matches when the diff shows the flagged line
    itself was not touched. A changed flagged line never matches.

    head_text(path) gives the lines of a file in the change; base_text(finding)
    gives the lines of the file a base finding points into. Sets f["old"] to
    the matched base finding or None.
    """
    renames = renames or {}
    free = collections.defaultdict(list)
    for item in base:
        free[(item["rule"], item["path"])].append(item)
    for f in head:
        f["old"] = None

    def take(f, test):
        pool = free[(f["rule"], renames.get(f["path"], f["path"]))]
        found = [b for b in pool if test(b)]
        if found:
            best = min(found, key=lambda b: abs(b["line"] - f["line"]))
            pool.remove(best)
            f["old"] = best

    def same_context(f, b):
        if not f["line"] or not b["line"]:
            return f["line"] == b["line"] and f["message"] == b["message"]
        mine = surroundings(head_text(f["path"]), f["line"])
        return mine is not None and mine == surroundings(base_text(b), b["line"])

    # Same line number first, so a copied block cannot take the original's pair.
    for f in head:
        take(f, lambda b: b["line"] == f["line"] and same_context(f, b))
    for f in head:
        if f["old"] is None:
            take(f, lambda b: same_context(f, b))
    if follow_diff:
        cache = {}
        for f in head:
            if f["old"] is not None:
                continue

            def same_line(b, f=f):
                old, new = base_text(b), head_text(f["path"])
                if old is None or new is None:
                    return False
                key = (b["path"], f["path"])
                if key not in cache:
                    cache[key] = unchanged_lines(old, new)
                return cache[key].get(f["line"]) == b["line"]

            take(f, same_line)
    return head


def near_miss(f, base, head_text, base_text):
    """A base finding whose flagged line text is the same but context is not."""
    mine = surroundings(head_text(f["path"]), f["line"])
    if mine is None:
        return None
    for b in base:
        if b["rule"] == f["rule"] and b["path"] == f["path"]:
            theirs = surroundings(base_text(b), b["line"])
            if theirs and theirs[1] == mine[1]:
                return b
    return None


# --- processes and git ---------------------------------------------------------

def run(cmd, cwd=None, env=None, timeout=900, ok=(0,), what=None):
    what = what or os.path.basename(cmd[0])
    try:
        child = subprocess.Popen(cmd, cwd=cwd, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                 text=True, errors="replace", start_new_session=True)
    except FileNotFoundError:
        raise CannotRun("%s is not installed" % what)
    try:
        out, err = child.communicate(timeout=timeout)
    except BaseException as stop:
        # Kill the whole group: a tool's own children must not outlive the run.
        try:
            os.killpg(child.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        child.communicate()
        if isinstance(stop, subprocess.TimeoutExpired):
            raise CannotRun("%s did not finish within %ds" % (what, timeout))
        raise
    proc = subprocess.CompletedProcess(cmd, child.returncode, out, err)
    if ok is not None and proc.returncode not in ok:
        tail = "\n".join((proc.stdout + proc.stderr).strip().splitlines()[-15:])
        raise CannotRun("%s exit %d:\n%s" % (what, proc.returncode, tail))
    return proc


def file_lines(path):
    try:
        with open(path, encoding="utf-8", errors="replace") as fh:
            return fh.read().split("\n")
    except OSError:
        return None


class Change:
    def __init__(self, root, base_ref, work, threads):
        self.root, self.work, self.threads = root, work, threads
        self.head_sha = self.git("rev-parse", "HEAD")
        ref = base_ref
        if not ref:
            for ref in ("main", "origin/main"):
                if run(["git", "rev-parse", "--verify", "-q", ref], cwd=root, ok=None).returncode == 0:
                    break
        self.base = self.git("merge-base", ref, "HEAD")
        self.base_ref = ref
        index = os.path.join(work, "index")
        real = self.git("rev-parse", "--path-format=absolute", "--git-path", "index")
        shutil.copyfile(real, index)
        env = dict(os.environ, GIT_INDEX_FILE=index)
        run(["git", "add", "-A"], cwd=root, env=env, what="git add (snapshot)")
        self.tree = run(["git", "write-tree"], cwd=root, env=env).stdout.strip()
        status = self.git("diff", "--name-status", "-M", "-z", self.base, self.tree).split("\0")
        self.files, self.renames, i = [], {}, 0
        while i + 1 < len(status):
            if status[i].startswith("R"):
                self.renames[status[i + 2]] = status[i + 1]
                self.files.append(status[i + 2])
                i += 3
            else:
                self.files.append(status[i + 1])
                i += 2
        self._dirs, self._shown = {}, {}

    def git(self, *args):
        return run(["git"] + list(args), cwd=self.root, what="git " + args[0]).stdout.strip()

    def snapshot(self, side):
        """A clean copy of the change ("head") or the base, ready to compile."""
        if side not in self._dirs:
            path = os.path.join(self.work, side)
            shutil.rmtree(path, ignore_errors=True)
            os.makedirs(path)
            env = dict(os.environ, GIT_INDEX_FILE=os.path.join(self.work, side + ".index"))
            tree = self.tree if side == "head" else self.base
            run(["git", "read-tree", tree], cwd=self.root, env=env)
            run(["git", "checkout-index", "-a", "--prefix=" + path + "/"], cwd=self.root, env=env)
            # Same preparation as ci.yaml, so that //go:embed is satisfied.
            index_dir = os.path.join(path, "internal", "docsindex", "assets")
            if os.path.isdir(os.path.join(path, "docs")):
                os.makedirs(index_dir, exist_ok=True)
                with open(os.path.join(index_dir, "docs-bm25-index.json"), "w") as fh:
                    fh.write("{}\n")
                run(["make", "sync-docs"], cwd=path, env=self.env(), what="make sync-docs")
            self._dirs[side] = path
        return self._dirs[side]

    def env(self, **extra):
        env = dict(os.environ)
        for name in ("TMUX", "TMUX_TMPDIR", "MAKEFLAGS", "MFLAGS", "MAKELEVEL"):
            env.pop(name, None)
        env["GOMAXPROCS"] = str(self.threads)
        env["GOFLAGS"] = (env.get("GOFLAGS", "") + " -p=%d -buildvcs=false" % self.threads).strip()
        env.update(extra)
        return env

    def go_version(self, directory):
        for line in file_lines(os.path.join(directory, "go.mod")) or []:
            if line.startswith("go "):
                return "go" + line.split()[1]
        raise CannotRun("no go directive in %s/go.mod" % directory)

    def head_text(self, path):
        return file_lines(os.path.join(self.snapshot("head"), path))

    def text_at(self, commit, path):
        key = (commit, path)
        if key not in self._shown:
            proc = run(["git", "show", "%s:%s" % (commit, path)], cwd=self.root, ok=None)
            self._shown[key] = proc.stdout.split("\n") if proc.returncode == 0 else None
        return self._shown[key]

    def compare(self, scan):
        """Run scan(directory) on the change and, if it finds anything, on the base."""
        head = scan(self.snapshot("head"))
        if not head:
            return [], []
        base = scan(self.snapshot("base"))
        match(head, base, self.head_text, lambda b: self.text_at(self.base, b["path"]),
              self.renames, follow_diff=True)
        return [f for f in head if not f["old"]], [f for f in head if f["old"]]


# --- tools ---------------------------------------------------------------------

def workflow_value(change, workflow, pattern):
    text = "\n".join(file_lines(os.path.join(change.snapshot("head"), ".github", "workflows", workflow)) or [])
    found = re.search(pattern, text, re.S)
    if not found:
        raise CannotRun("cannot read the tool version from .github/workflows/%s" % workflow)
    return found.group(1)


def module_version(binary):
    proc = run(["go", "version", "-m", binary], ok=None)
    found = re.search(r"^\s+mod\s+\S+\s+(\S+)", proc.stdout, re.M)
    return found.group(1) if found else "unknown"


def tool(change, name, package, want, notes):
    """Find a Go tool; want is CI's pinned version or "latest". Installs if absent."""
    tools = os.path.abspath(os.environ.get("DATAWATCH_TOOLS_DIR")
                            or os.path.join(change.root, ".datawatch", "tools"))
    for binary in (os.path.join(tools, name), shutil.which(name)):
        if binary and os.path.exists(binary):
            have = module_version(binary)
            if want in ("latest", have):
                break
    else:
        env = change.env(GOBIN=tools, GOTOOLCHAIN=change.go_version(change.snapshot("head")))
        env["GOFLAGS"] = "-p=%d" % change.threads
        try:
            run(["go", "install", "%s@%s" % (package, want)], cwd=change.work, env=env, what="go install " + name)
        except CannotRun as err:
            raise CannotRun("CI uses %s %s, it is not available here and installing it needs the network: %s"
                            % (name, want, err))
        binary = os.path.join(tools, name)
        have = module_version(binary)
    notes.append("%s %s (CI: %s)" % (name, have, want))
    return binary


# --- checks --------------------------------------------------------------------

def check_format(change, notes):
    """gofmt over the files scripts/check-gofmt.sh reports on; one finding per block."""
    def scan(directory):
        found = []
        top = [d for d in ("cmd", "internal") if os.path.isdir(os.path.join(directory, d))]
        if not top:
            return found
        proc = run(["gofmt", "-l"] + top, cwd=directory, env=change.env())
        for path in proc.stdout.split():
            if "/testdata/" in "/" + path or "/vendor/" in "/" + path:
                continue
            lines = file_lines(os.path.join(directory, path))
            if any("Code generated" in line for line in lines[:5]):
                continue
            fixed = run(["gofmt", path], cwd=directory, env=change.env()).stdout.split("\n")
            for op, start, end, _, _ in difflib.SequenceMatcher(None, lines, fixed, autojunk=False).get_opcodes():
                if op != "equal":
                    found.append(finding(path, min(start + 1, len(lines)), "gofmt",
                                         "not gofmt-formatted (lines %d-%d); fix: gofmt -w %s"
                                         % (start + 1, max(end, start + 1), path)))
        return found
    return change.compare(scan)


def check_lint(change, notes):
    want = workflow_value(change, "ci.yaml", r"golangci-lint-action.*?version:\s*(v[\d.]+)")
    binary = tool(change, "golangci-lint", "github.com/golangci/golangci-lint/v2/cmd/golangci-lint", want, notes)

    def scan(directory):
        report = os.path.join(change.work, "lint.json")
        if os.path.exists(report):
            os.remove(report)
        env = change.env(GOTOOLCHAIN=change.go_version(directory),
                         # One cache each: a shared one replays results with the other copy's paths.
                         GOLANGCI_LINT_CACHE=os.path.join(change.work, "lint-cache-" + os.path.basename(directory)))
        proc = run([binary, "run", "--timeout=10m", "--allow-parallel-runners",
                    "--concurrency=%d" % change.threads, "--max-issues-per-linter=0",
                    "--max-same-issues=0", "--output.json.path=" + report, "./..."],
                   cwd=directory, env=env, ok=(0, 1), what="golangci-lint")
        try:
            with open(report) as fh:
                issues = json.load(fh).get("Issues") or []
        except (OSError, ValueError):
            raise CannotRun("golangci-lint wrote no report:\n%s" % proc.stderr[-1500:])
        if proc.returncode == 1 and not issues:
            raise CannotRun("golangci-lint failed without a finding:\n%s" % proc.stderr[-1500:])
        found = []
        for issue in issues:
            code = re.match(r"([A-Z]{1,2}\d{4}):", issue["Text"])
            rule = issue["FromLinter"] + ("/" + code.group(1) if code else "")
            found.append(finding(issue["Pos"]["Filename"], issue["Pos"]["Line"], rule, issue["Text"]))
        return found
    return change.compare(scan)


def load_error_texts(directory, data):
    """The load errors gosec printed for a snapshot, as "file: message" with its
    folder path normalised. Line and column are left out: they move with any edit
    above an old error, which does not make it a new one."""
    root = os.path.realpath(directory)
    out = []
    for name, errors in (data.get("Golang errors") or {}).items():
        for item in errors or []:
            if isinstance(item, dict):
                message = item.get("error") or item.get("Err") or str(item)
            else:
                message = str(item)
            text = " ".join(("%s: %s" % (name, message)).split())
            for folder in (root + os.sep, root, directory + os.sep, directory):
                text = text.replace(folder, "<root>")
            out.append(text)
    return out


def go_for_gosec(real_go, args):
    """Stands in for "go" under gosec, whose loader splits a file list over 16 KB into incomplete packages.
    Widening each part to the whole folder works because the loader drops the duplicate answers."""
    if args[:1] == ["list"] and "--" in args:
        cut = args.index("--") + 1
        asked = args[cut:]
        folders = {os.path.dirname(a) for a in asked}
        if len(folders) == 1 and all(a.endswith(".go") and os.path.isabs(a) for a in asked):
            folder = folders.pop()
            listing = run([real_go, "list", "-e", "-f",
                           '{{range .GoFiles}}{{println .}}{{end}}{{range .CgoFiles}}{{println .}}{{end}}', "."],
                          cwd=folder, what="go list").stdout.splitlines()
            whole = [os.path.join(folder, name) for name in listing if name]
            if set(asked) <= set(whole):
                args = args[:cut] + whole
    os.execv(real_go, [real_go] + args)


def gosec_go_dir(work):
    """A folder holding the "go" that gosec must find first on PATH."""
    real_go = shutil.which("go")
    if not real_go:
        raise CannotRun("go is not installed")
    folder = os.path.join(work, "gosec-go")
    os.makedirs(folder, exist_ok=True)
    path = os.path.join(folder, "go")
    with open(path, "w") as fh:
        fh.write("#!%s -I\nimport sys\nsys.path.insert(0, %r)\nimport validate_change\n"
                 "validate_change.go_for_gosec(%r, sys.argv[1:])\n" % (sys.executable, HERE, real_go))
    os.chmod(path, 0o755)
    return folder


def built_go_files(change, directory, env):
    """Every non-test file of every package Go builds here (testdata is not built)."""
    proc = run(["go", "list", "-e", "-f",
                '{{if .Error}}error {{printf "%s: %q" .ImportPath .Error.Err}}{{println}}{{end}}'
                '{{$d := .Dir}}{{range .GoFiles}}{{$d}}/{{println .}}{{end}}', "./..."],
               cwd=directory, env=env, what="go list ./...")
    lines = [line for line in proc.stdout.splitlines() if line]
    broken = [line[len("error "):] for line in lines if line.startswith("error ")]
    if broken:
        raise CannotRun("go could not load %d package(s) of %s, so they were not scanned:\n%s"
                        % (len(broken), os.path.basename(directory), "\n".join(broken[:10])[:3000]))
    files = {os.path.realpath(line) for line in lines}
    if not files:
        raise CannotRun("go list found no Go files:\n%s" % proc.stderr[-1500:])
    return files


def error_entries(data):
    for name, errors in (data.get("Golang errors") or {}).items():
        for item in errors or []:
            message = str(item.get("error") or item.get("Err") or item) if isinstance(item, dict) else str(item)
            yield name, message, [name] if name else re.findall(r"^(\S+?\.go):\d+", message, re.M)


def broken_packages(data):
    """Load errors that touch code Go builds. Only testdata fixtures may stay unloadable."""
    return [" ".join(("%s: %s" % (name, message)).split()) for name, message, paths in error_entries(data)
            if not paths or not all("/testdata/" in "/" + p for p in paths)]


def skipped_analysis(log, data, directory):
    """Analysis gosec only logs as skipped. Its line names no folder, so each testdata
    package that failed to load excuses one skip of its package name, and no more."""
    fixtures = {}
    for _, _, paths in error_entries(data):
        for path in paths:
            full = os.path.realpath(os.path.join(directory, path))
            found = re.search(r"^package\s+(\w+)", "\n".join(file_lines(full) or []), re.M)
            if found:
                fixtures[os.path.dirname(full)] = found.group(1)
    skipped = collections.Counter(re.findall(r"Error building the SSA representation of the package (\S+?): ", log))
    excess = skipped - collections.Counter(fixtures.values())
    return (["taint analysis of %d package(s) named %s" % (count, name)
             for name, count in sorted(excess.items())]
            + sorted(set(re.findall(r"Error running analyzer .+", log))))


def check_gosec(change, notes):
    binary = tool(change, "gosec", "github.com/securego/gosec/v2/cmd/gosec", "latest", notes)
    loads = {}  # snapshot folder -> load error texts gosec printed for it
    go_dir = gosec_go_dir(change.work)

    def scan(directory):
        excluded = [line.strip() for line in file_lines(os.path.join(directory, ".gosec-exclude")) or []
                    if line.strip() and not line.startswith("#")]
        report = os.path.join(change.work, "gosec.json")
        if os.path.exists(report):
            os.remove(report)
        env = change.env(GOTOOLCHAIN=change.go_version(directory))
        built = built_go_files(change, directory, env)
        env["PATH"] = go_dir + os.pathsep + env.get("PATH", os.defpath)
        # No -quiet: with it gosec can load nothing, write no report and exit 0.
        # gosec reads -exclude-dir as a pattern: unescaped, ".claude" also drops internal/llm/claudecode.
        proc = run([binary, "-exclude=" + ",".join(excluded), r"-exclude-dir=\.claude",
                    "-severity=high", "-confidence=medium", "-fmt=json",
                    "-concurrency=%d" % change.threads, "-out=" + report, "./..."],
                   cwd=directory, env=env, ok=(0, 1), what="gosec")
        if not os.path.exists(report):
            raise CannotRun("gosec wrote no report:\n%s" % (proc.stdout + proc.stderr)[-1500:])
        with open(report) as fh:
            data = json.load(fh)
        if not (data.get("Stats") or {}).get("files"):
            raise CannotRun("gosec scanned no files: %s" % json.dumps(data.get("Golang errors"))[:1500])
        broken = broken_packages(data)
        if broken:
            raise CannotRun("gosec could not load %d part(s) of %s, so they were not scanned:\n%s"
                            % (len(broken), os.path.basename(directory), "\n".join(broken[:10])[:3000]))
        skipped = skipped_analysis(proc.stderr, data, directory)
        if skipped:
            raise CannotRun("gosec did not analyse all of %s:\n%s"
                            % (os.path.basename(directory), "\n".join(skipped[:10])[:3000]))
        # A package can be dropped without any error, so each file must also appear as checked.
        checked = {os.path.realpath(p) for p in re.findall(r"Checking file: (.+\.go)\s*$", proc.stderr, re.M)}
        missed = sorted(built - checked)
        if missed:
            raise CannotRun("gosec did not check %d of the %d Go files in %s, e.g.:\n%s"
                            % (len(missed), len(built), os.path.basename(directory), "\n".join(missed[:10])))
        notes.append("gosec checked all %d built Go files in %s" % (len(built), os.path.basename(directory)))
        loads[directory] = load_error_texts(directory, data)
        prefix = os.path.realpath(directory) + os.sep
        return [finding(os.path.realpath(i["file"]).replace(prefix, "", 1), str(i["line"]).split("-")[0],
                        i["rule_id"], i["details"], i.get("severity", "").lower())
                for i in data.get("Issues") or []]
    new, old = change.compare(scan)
    head, base = change.snapshot("head"), change.snapshot("base")
    # A package gosec cannot load is not scanned at all, so a load error the base does not have is a failure.
    # Texts are compared one for one, so one error swapped for a different one is not "the same count".
    # compare() skips the base when the change has no findings, so scan it here only when needed.
    if loads.get(head):
        if base not in loads:
            scan(base)
        base_counts = collections.Counter(loads[base])
        added = []
        for text in loads[head]:
            if base_counts[text]:
                base_counts[text] -= 1
            else:
                added.append(text)
        notes.append("gosec load errors: %d on the change, %d on the base"
                     % (len(loads[head]), len(loads[base])))
        if added:
            new.append(finding("gosec", 0, "load-error",
                               "gosec could not load on the change but not on the base, so it was not scanned: "
                               + "; ".join(added), "high"))
    return new, old


def check_secrets(change, notes):
    """gitleaks over the commits of the change plus anything not yet committed."""
    want = "v" + workflow_value(change, "secret-scan.yaml", r"releases/download/v([\d.]+)/")
    binary = tool(change, "gitleaks", "github.com/zricethezav/gitleaks/v8", want, notes)
    tip = change.head_sha
    if change.tree != change.git("rev-parse", "HEAD^{tree}"):
        env = dict(os.environ, GIT_AUTHOR_NAME="validate", GIT_AUTHOR_EMAIL="validate@localhost",
                   GIT_COMMITTER_NAME="validate", GIT_COMMITTER_EMAIL="validate@localhost")
        # An unreferenced commit: no branch moves; git removes it later.
        tip = run(["git", "commit-tree", change.tree, "-p", tip, "-m", "uncommitted work"],
                  cwd=change.root, env=env).stdout.strip()

    def scan(revisions, name):
        report = os.path.join(change.work, name)
        if os.path.exists(report):
            os.remove(report)
        proc = run([binary, "detect", "--source", change.root, "--redact", "--exit-code", "1", "--no-banner",
                    "--log-opts=" + revisions, "--report-format", "json", "--report-path", report],
                   cwd=change.root, env=change.env(), ok=(0, 1), what="gitleaks")
        # gitleaks can exit 0 after git itself failed.
        if re.search(r"\bERR\b|\bfatal:", proc.stderr):
            raise CannotRun("gitleaks reported an error:\n%s" % proc.stderr[-1500:])
        try:
            with open(report) as fh:
                leaks = json.load(fh) or []
        except (OSError, ValueError):
            raise CannotRun("gitleaks wrote no report:\n%s" % proc.stderr[-1500:])
        if proc.returncode == 1 and not leaks:
            raise CannotRun("gitleaks failed without a finding:\n%s" % proc.stderr[-1500:])
        return [finding(i["File"], i["StartLine"], i["RuleID"], "%s (commit %s)" % (
            i["Description"], "uncommitted" if i["Commit"] == tip != change.head_sha else i["Commit"][:10]))
            for i in leaks]

    new = scan("%s..%s" % (change.base, tip), "leaks-change.json")
    old = scan(change.base, "leaks-base.json")  # CI scans the whole history
    return new, old


def check_vuln(change, notes):
    """govulncheck with go.mod's Go; fails on a reachable vulnerability the base lacks."""
    binary = tool(change, "govulncheck", "golang.org/x/vuln/cmd/govulncheck", "latest", notes)

    def scan(directory):
        proc = run([binary, "-format", "json", "./..."], cwd=directory,
                   env=change.env(GOTOOLCHAIN=change.go_version(directory)),
                   what="govulncheck (needs the network for the vulnerability database)")
        decoder, text, pos, found, summaries = json.JSONDecoder(), proc.stdout.strip(), 0, {}, {}
        scanned = False
        while pos < len(text):
            value, pos = decoder.raw_decode(text, pos)
            while pos < len(text) and text[pos].isspace():
                pos += 1
            scanned = scanned or "config" in value
            if "osv" in value:
                summaries[value["osv"]["id"]] = value["osv"].get("summary", "")
            f = value.get("finding")
            if not f or not f["trace"][0].get("function"):
                continue  # imported or required only: govulncheck does not fail on these
            ours = [t for t in f["trace"] if t.get("position") and t.get("module") == "github.com/dmz006/datawatch"]
            where = ours[0]["position"] if ours else {"filename": "go.mod", "line": 0}
            key = (f["osv"], f["trace"][0].get("module"))
            found.setdefault(key, (where, f.get("fixed_version", "none")))
        if not scanned:
            raise CannotRun("govulncheck wrote no result")
        return [finding(os.path.relpath(where["filename"], os.path.realpath(directory))
                        if os.path.isabs(where["filename"]) else where["filename"], where["line"],
                        "%s %s" % (osv, module), "%s; fixed in %s" % (summaries.get(osv, ""), fixed))
                for (osv, module), (where, fixed) in sorted(found.items())]

    head = scan(change.snapshot("head"))
    if not head:
        return [], []
    base = {f["rule"] for f in scan(change.snapshot("base"))}
    return [f for f in head if f["rule"] not in base], [f for f in head if f["rule"] in base]


def codeql_languages(files):
    found = []
    if any(f.startswith(".github/workflows/") or os.path.basename(f) in ("action.yml", "action.yaml") for f in files):
        found.append("actions")
    if any(f.endswith(".go") or os.path.basename(f) in ("go.mod", "go.sum") for f in files):
        found.append("go")
    # The JavaScript extractor also reads .html/.htm/.xhtml/.vue pages and .mts/.cts modules.
    js = (".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".mts", ".cts", ".html", ".htm", ".xhtml", ".vue")
    if any(f.endswith(js) for f in files):
        found.append("javascript-typescript")
    if any(f.endswith(".py") for f in files):
        found.append("python")
    return found


def alert_list(change, home, notes):
    """GitHub's open and dismissed alerts: fetched, or the last saved list."""
    saved = os.path.join(home, "alerts-saved.json")
    given = os.environ.get("DATAWATCH_CODEQL_ALERTS")
    if given:
        path, source = given, "the list named by DATAWATCH_CODEQL_ALERTS"
    else:
        try:
            alerts = []
            for state in ("open", "dismissed"):
                url = "repos/{owner}/{repo}/code-scanning/alerts?ref=refs/heads/main&state=%s&per_page=100" % state
                alerts.append(run(["gh", "api", "--paginate", url], cwd=change.root, timeout=180,
                                  what="gh api").stdout)
            with open(saved + ".tmp", "w") as fh:
                fh.write("".join(alerts))
            os.replace(saved + ".tmp", saved)
            path, source = saved, "fetched from GitHub now"
        except CannotRun as err:
            path = next((p for p in (saved, os.path.join(home, "alerts.json"))
                         if os.path.isfile(p) and os.path.getsize(p)), None)
            if not path:
                raise CannotRun("GitHub alerts cannot be fetched and there is no saved list in %s. %s" % (home, err))
            source = "SAVED list, GitHub unreachable"
    try:
        alerts = codeql_report.load_alerts(path)
        stamp = time.strftime("%Y-%m-%d %H:%M", time.localtime(os.path.getmtime(path)))
    except (OSError, ValueError) as err:
        raise CannotRun("cannot read the alert list %s: %s" % (path, err))
    if not all(isinstance(a, dict) and "state" in a for a in alerts):
        raise CannotRun("%s is not a code-scanning alert list" % path)
    notes.append("alert list: %s (%s, written %s, %d alerts)" % (source, path, stamp, len(alerts)))
    return alerts


def alert_findings(alerts):
    out = []
    for alert in alerts:
        instance = alert.get("most_recent_instance") or {}
        location = instance.get("location") or {}
        if alert.get("state") in ("open", "dismissed"):
            f = finding(location.get("path"), location.get("start_line"), (alert.get("rule") or {}).get("id"), "")
            f.update(state=alert["state"], commit=instance.get("commit_sha"), number=alert.get("number"))
            out.append(f)
    return out


def classify_codeql(change, results, alerts, notes):
    """Split SARIF results into (new high or critical, matched or lower)."""
    known = alert_findings(alerts)

    def alert_text(a):
        return change.text_at(a["commit"], a["path"])

    head = [finding(r["path"], r["line"], r["rule"], r["message"], r["level"]) for r in results]
    # An alert for a line the analysed file lacks cannot be compared at all.
    unreadable = [a for a in known if surroundings(alert_text(a), a["line"]) is None]
    if unreadable:
        notes.append("%d alert(s) point at a commit or file this clone does not have, so they match nothing "
                     "(git fetch origin may help)" % len(unreadable))
    match(head, known, change.head_text, alert_text, change.renames)
    new, other = [], []
    for f in head:
        a = f["old"]
        if a:
            moved = "" if a["line"] == f["line"] else ", moved from line %d" % a["line"]
            f["tag"] = "%s on GitHub as alert %s%s" % (a["state"], a["number"], moved)
            other.append(f)
        elif f["level"] not in codeql_report.BLOCKING_LEVELS:
            f["tag"] = "NOT blocking: new %s result, CI's gate counts high and critical only" % f["level"]
            other.append(f)
        else:
            close = near_miss(f, known, change.head_text, alert_text)
            if close:
                f["message"] += (" [alert %s has the same flagged line at line %d but the lines around it "
                                 "differ, so it was not matched]" % (close["number"], close["line"]))
            new.append(f)
    return new, other


def check_codeql(change, notes):
    languages = codeql_languages(change.files)
    if not languages:
        notes.append("SKIPPED: no Go, JavaScript, Python or workflow file changed")
        return [], []
    home = os.path.abspath(os.environ.get("DATAWATCH_CODEQL_HOME")
                           or os.path.join(change.root, ".datawatch", "codeql"))
    os.makedirs(home, exist_ok=True)
    notes.append("languages: " + " ".join(languages))
    source = change.snapshot("head")
    script = os.path.join(source, "scripts", "codeql-local.sh")
    alerts = alert_list(change, home, notes)
    version = run(["bash", os.path.join(change.root, "scripts", "codeql-local.sh"), "--check-version"],
                  cwd=change.root, timeout=120, ok=(0, 1), what="CodeQL version check")
    if "DRIFT" in version.stdout + version.stderr:
        raise CannotRun("the pinned CodeQL version differs from the one GitHub uses:\n" + version.stdout + version.stderr)
    if version.returncode:
        notes.append("CodeQL version not checked against GitHub (gh unavailable)")

    lock_path = os.path.join(home, "run.lock")
    with open(lock_path, "a") as lock:
        # Held until the results are read: the next run deletes them.
        wait_until = time.time() + 3600
        while True:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except OSError:
                if time.time() > wait_until:
                    raise CannotRun("another CodeQL run held %s for an hour" % lock_path)
                time.sleep(5)
        private_home = os.path.join(home, "home")
        os.makedirs(private_home, exist_ok=True)
        go_env = run(["go", "env", "GOMODCACHE", "GOCACHE"], cwd=source, env=change.env()).stdout.split()
        env = change.env(DATAWATCH_CODEQL_HOME=home, DATAWATCH_CODEQL_LOCK_HELD=lock_path,
                         DATAWATCH_CODEQL_THREADS=str(change.threads),
                         DATAWATCH_CODEQL_RAM_MB=os.environ.get("DATAWATCH_CODEQL_RAM_MB", "8192"),
                         HOME=private_home, GOMODCACHE=go_env[0], GOCACHE=go_env[1],
                         GOTOOLCHAIN=change.go_version(source))
        env["GOFLAGS"] = "-p=%d" % change.threads
        proc = run(["bash", script, "--languages", " ".join(languages)], cwd=source, env=env,
                   timeout=int(os.environ.get("DATAWATCH_CODEQL_TIMEOUT", "2100")), ok=(0, 1), what="CodeQL")
        with open(os.path.join(change.work, "codeql.log"), "w") as fh:
            fh.write(proc.stdout + proc.stderr)
        cli = re.search(r"CodeQL CLI: (\S+) \(pinned (\S+)\)", proc.stdout)
        if not cli or cli.group(1) != cli.group(2).rstrip(")"):
            raise CannotRun("the installed CodeQL is not the pinned version; run: bash scripts/codeql-local.sh --install")
        notes.append("CodeQL " + cli.group(1))
        results = []
        for language in languages:
            sarif = os.path.join(home, "out", language + ".sarif")
            if not os.path.isfile(sarif):
                raise CannotRun("CodeQL wrote no result file for " + language)
            with open(sarif, encoding="utf-8") as fh:
                results.extend(codeql_report.parse_sarif(json.load(fh)))
    return classify_codeql(change, results, alerts, notes)


CHECKS = {"format": check_format, "lint": check_lint, "gosec": check_gosec,
          "secrets": check_secrets, "vuln": check_vuln, "codeql": check_codeql}


def line_of(f):
    text = "%s:%d  %s%s  %s" % (f["path"], f["line"], f["rule"],
                                " [%s]" % f["level"] if f["level"] else "", f["message"])
    if f.get("tag"):
        text += "  (%s)" % f["tag"]
    return text


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("mode", choices=("task", "feature"))
    parser.add_argument("--base", default="", help="compare with the merge base of this and HEAD (default: main)")
    parser.add_argument("--checks", default="", help="comma list, a subset of the mode's checks")
    args = parser.parse_args(argv)
    for number in (signal.SIGTERM, signal.SIGHUP):
        signal.signal(number, lambda n, _frame: sys.exit(128 + n))  # runs the clean-up
    available = FEATURE_CHECKS if args.mode == "feature" else TASK_CHECKS
    wanted = [c for c in re.split(r"[ ,]+", args.checks) if c] or list(available)
    if set(wanted) - set(available):
        parser.error("unknown check for %s: %s (choose from %s)"
                     % (args.mode, " ".join(set(wanted) - set(available)), " ".join(available)))

    threads = int(os.environ.get("DATAWATCH_VALIDATE_THREADS") or 0) or max(1, len(os.sched_getaffinity(0)) // 4)
    try:
        root = run(["git", "rev-parse", "--show-toplevel"]).stdout.strip()
        work = os.path.join(root, ".datawatch", "validate")
        os.makedirs(work, exist_ok=True)
        with open(os.path.join(work, ".gitignore"), "w") as fh:
            fh.write("*\n")  # never part of the snapshot, whatever the repository ignores
        lock = open(os.path.join(work, "run.lock"), "a")
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except OSError:
            raise CannotRun("another validation is already running in this folder")
        started = time.time()
        change = Change(root, args.base, work, threads)
    except CannotRun as err:
        print("validate-%s: CANNOT RUN: %s" % (args.mode, err))
        return 1
    print("validate-%s: base %s (merge base with %s), %d changed file(s), %d thread(s)"
          % (args.mode, change.base[:10], change.base_ref, len(change.files), threads), flush=True)

    failed = []
    try:
        for name in wanted:
            notes, t0, error, new, old = [], time.time(), None, [], []
            try:
                new, old = CHECKS[name](change, notes)
            except CannotRun as err:
                error = str(err)
            except Exception as err:  # an unexpected output format is not a pass
                error = "%s: %s" % (type(err).__name__, err)
            if error:
                state = "FAIL (could not run)"
            elif new:
                state = "FAIL (%d new)" % len(new)
            else:
                state = "SKIP" if notes and notes[0].startswith("SKIPPED") else "PASS"
            print("\n== %s: %s, %d old or not blocking, %.0fs" % (name, state, len(old), time.time() - t0))
            for note in notes:
                print("  " + note)
            if error:
                print("  " + error.replace("\n", "\n  "))
            for f in new:
                print("  NEW " + line_of(f))
            for f in old[:SHOW_OLD]:
                print("  old " + line_of(f))
            if old:
                listing = os.path.join(work, "old-%s.txt" % name)
                with open(listing, "w") as fh:
                    fh.write("".join(line_of(f) + "\n" for f in old))
                if len(old) > SHOW_OLD:
                    print("  ... %d more; all %d in %s" % (len(old) - SHOW_OLD, len(old), listing))
            if error or new:
                failed.append(name)
                print("  rerun: make validate-%s BASE=%s CHECKS=%s" % (args.mode, change.base[:10], name))
            sys.stdout.flush()
    finally:
        for side in ("head", "base"):
            shutil.rmtree(os.path.join(work, side), ignore_errors=True)

    print("\nvalidate-%s: %s in %.0fs" % (
        args.mode, "FAILED: " + " ".join(failed) if failed else "PASSED (%s)" % " ".join(wanted),
        time.time() - started))
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
