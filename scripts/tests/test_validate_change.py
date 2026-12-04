#!/usr/bin/env python3
"""Tests for the old/new matching in scripts/validate_change.py."""

import os
import shutil
import sys
import tempfile
import unittest
from unittest import mock

sys.path.append(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))
import validate_change as vc  # noqa: E402

BASE = ["line %d" % n for n in range(1, 41)]
FLAGGED = 20  # "line 20"


def hit(line, path="a.go", rule="r", level="high"):
    return vc.finding(path, line, rule, "m", level)


def pair(head_lines, head, base=None, follow_diff=False, renames=None):
    base = [hit(FLAGGED)] if base is None else base
    return vc.match(head, base, lambda _: head_lines, lambda _: BASE, renames, follow_diff)


class MatchTest(unittest.TestCase):
    def test_moved_line_matches(self):
        out = pair(["added"] * 5 + BASE, [hit(FLAGGED + 5)])
        self.assertEqual(out[0]["old"]["line"], FLAGGED)

    def test_changed_flagged_line_never_matches(self):
        lines = list(BASE)
        lines[FLAGGED - 1] = "line 20 changed"
        for follow in (False, True):
            self.assertIsNone(pair(lines, [hit(FLAGGED)], follow_diff=follow)[0]["old"])

    def test_surroundings_must_be_identical_without_a_diff(self):
        for offset, matched in ((-8, False), (8, False), (-9, True), (9, True)):
            lines = list(BASE)
            lines[FLAGGED - 1 + offset] = "edited"
            self.assertEqual(pair(lines, [hit(FLAGGED)])[0]["old"] is not None, matched, offset)
            # With both sides scanned here, an untouched flagged line is still old.
            self.assertIsNotNone(pair(lines, [hit(FLAGGED)], follow_diff=True)[0]["old"])

    def test_one_old_finding_covers_one_new_one(self):
        block = BASE[FLAGGED - 9:FLAGGED + 8]
        out = pair(BASE + block, [hit(len(BASE) + 9), hit(FLAGGED)])
        self.assertEqual([f["old"] is not None for f in out], [False, True])

    def test_other_rule_or_file_does_not_match_but_a_rename_does(self):
        self.assertIsNone(pair(BASE, [hit(FLAGGED, rule="other")])[0]["old"])
        self.assertIsNone(pair(BASE, [hit(FLAGGED, path="b.go")])[0]["old"])
        out = pair(BASE, [hit(FLAGGED, path="b.go")], renames={"b.go": "a.go"})
        self.assertIsNotNone(out[0]["old"])


class FakeChange:
    renames = {}

    def __init__(self, head):
        self.head = head

    def head_text(self, _):
        return self.head

    def text_at(self, commit, _):
        return BASE if commit == "known" else None


def alert(number, state, line, commit="known"):
    return {"number": number, "state": state, "rule": {"id": "r"},
            "most_recent_instance": {"commit_sha": commit,
                                     "location": {"path": "a.go", "start_line": line}}}


def result(line, level="high"):
    return {"path": "a.go", "line": line, "rule": "r", "level": level, "message": "m"}


class CodeQLTest(unittest.TestCase):
    def classify(self, head, results, alerts):
        notes = []
        new, other = vc.classify_codeql(FakeChange(head), results, alerts, notes)
        return new, other, notes

    def test_dismissed_alert_stays_dismissed_after_moving(self):
        new, other, _ = self.classify(["x"] * 3 + BASE, [result(23)], [alert(7, "dismissed", 20)])
        self.assertEqual(new, [])
        self.assertEqual(other[0]["tag"], "dismissed on GitHub as alert 7, moved from line 20")

    def test_same_line_number_with_changed_text_is_new(self):
        lines = list(BASE)
        lines[19] = "different code"
        new, _, _ = self.classify(lines, [result(20)], [alert(7, "dismissed", 20)])
        self.assertEqual(len(new), 1)

    def test_changed_surroundings_are_reported(self):
        lines = list(BASE)
        lines[17] = "edited"
        new, _, _ = self.classify(lines, [result(20)], [alert(7, "open", 20)])
        self.assertIn("alert 7 has the same flagged line", new[0]["message"])

    def test_lower_levels_do_not_fail_and_missing_commit_is_said(self):
        new, other, notes = self.classify(BASE, [result(20, "medium")], [alert(7, "open", 20, "gone")])
        self.assertEqual((len(new), len(other)), (0, 1))
        self.assertIn("does not have", notes[0])

    def test_languages_follow_changed_files(self):
        self.assertEqual(vc.codeql_languages(["README.md", "Makefile"]), [])
        self.assertEqual(vc.codeql_languages(["go.mod", "x.py", ".github/workflows/a.yaml", "w/app.js"]),
                         ["actions", "go", "javascript-typescript", "python"])

    def test_html_and_vue_pages_select_javascript(self):
        # CodeQL's JavaScript extraction reads these (the web UI ships .html pages); an HTML-only change was skipped.
        for name in ("web/index.html", "docs/api-docs.htm", "diagrams.xhtml", "ui/App.vue", "lib/a.mts", "lib/b.cts"):
            self.assertEqual(vc.codeql_languages([name]), ["javascript-typescript"], name)


FAKE_GOSEC = """#!/usr/bin/env python3
import json, os, sys
out = [a[len("-out="):] for a in sys.argv if a.startswith("-out=")][0]
if os.path.exists("LOADTEXTS"):
    texts = [line for line in open("LOADTEXTS").read().splitlines() if line]
else:
    count = int(open("LOAD").read()) if os.path.exists("LOAD") else 0
    texts = ["load"] * count
# Under testdata: the one kind of load error that is compared with the base instead of failing outright.
errors = {os.environ.get("FAKE_PKG", "example/testdata/pkg"): [{"Err": text} for text in texts]} if texts else {}
# The shape gosec really prints: file name -> line, column and message.
if os.path.exists("LOADREAL"):
    rows = [row.split(":", 2) for row in open("LOADREAL").read().splitlines() if row]
    for line, name, message in rows:
        errors.setdefault(os.path.join(os.getcwd(), "testdata", name), []).append(
            {"line": int(line), "column": 3, "error": message})
for path in os.environ.get("FAKE_CHECKED", "").split():
    sys.stderr.write("[gosec] 2026/01/01 00:00:00 Checking file: %s\\n" % path)
for name in os.environ.get("FAKE_SKIPPED", "").split():
    sys.stderr.write("[gosec] 2026/01/01 00:00:00 Error building the SSA representation of the package %s: "
                     "package %s has type errors, skipping SSA analysis, no ssa result\\n" % (name, name))
if os.environ.get("FAKE_ANALYZER_ERROR"):
    sys.stderr.write("[gosec] 2026/01/01 00:00:00 Error running analyzer G704: boom\\n")
if os.environ.get("FAKE_NO_REPORT"):
    sys.exit(0)
with open(out, "w") as fh:
    json.dump({"Stats": {"files": 3}, "Issues": [], "Golang errors": errors}, fh)
"""


class GosecLoadErrorChange:
    """Two snapshot folders; a LOAD file in one makes the fake gosec print that many load errors."""

    def __init__(self, root, head_errors, base_errors):
        self.work = os.path.join(root, "work")
        self.threads = 1
        self.dirs = {}
        for side, count in (("head", head_errors), ("base", base_errors)):
            path = os.path.join(root, side)
            os.makedirs(path)
            if count:
                with open(os.path.join(path, "LOAD"), "w") as fh:
                    fh.write(str(count))
            self.dirs[side] = path
        os.makedirs(self.work)
        self.renames = {}

    def snapshot(self, side):
        return self.dirs[side]

    def env(self, **extra):
        return dict(os.environ, **extra)

    def go_version(self, _):
        return "go1.22"

    compare = vc.Change.compare


class GosecLoadErrorTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.fake = os.path.join(self.tmp, "gosec")
        with open(self.fake, "w") as fh:
            fh.write(FAKE_GOSEC)
        os.chmod(self.fake, 0o755)
        patched = mock.patch.object(vc, "built_go_files", return_value=set())
        patched.start()
        self.addCleanup(patched.stop)

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def check(self, head_errors, base_errors):
        change = GosecLoadErrorChange(tempfile.mkdtemp(dir=self.tmp), head_errors, base_errors)
        notes = []
        with mock.patch.object(vc, "tool", return_value=self.fake):
            new, _ = vc.check_gosec(change, notes)
        return new, notes

    def test_added_load_error_fails(self):
        new, notes = self.check(head_errors=1, base_errors=0)
        self.assertEqual(len(new), 1, notes)
        self.assertEqual(new[0]["rule"], "load-error")

    def test_same_or_fewer_load_errors_pass(self):
        self.assertEqual(self.check(head_errors=1, base_errors=1)[0], [])
        self.assertEqual(self.check(head_errors=1, base_errors=2)[0], [])

    def test_more_than_base_fails_even_with_findings_present(self):
        new, notes = self.check(head_errors=2, base_errors=1)
        self.assertEqual([f["rule"] for f in new], ["load-error"], notes)

    def check_texts(self, head_texts, base_texts):
        change = GosecLoadErrorChange(tempfile.mkdtemp(dir=self.tmp), None, None)
        for side, texts in (("head", head_texts), ("base", base_texts)):
            with open(os.path.join(change.dirs[side], "LOADTEXTS"), "w") as fh:
                fh.write("\n".join(texts) + "\n")
        notes = []
        with mock.patch.object(vc, "tool", return_value=self.fake):
            new, _ = vc.check_gosec(change, notes)
        return new, notes

    def check_real(self, head_rows, base_rows):
        change = GosecLoadErrorChange(tempfile.mkdtemp(dir=self.tmp), None, None)
        for side, rows in (("head", head_rows), ("base", base_rows)):
            with open(os.path.join(change.dirs[side], "LOADREAL"), "w") as fh:
                fh.write("\n".join(rows) + "\n")
        with mock.patch.object(vc, "tool", return_value=self.fake):
            new, _ = vc.check_gosec(change, [])
        return new

    def test_an_old_error_that_moved_to_another_line_passes(self):
        self.assertEqual(self.check_real(["12553:main.go:undefined: qrterminal"],
                                         ["12544:main.go:undefined: qrterminal"]), [])

    def test_a_different_message_in_the_same_file_fails(self):
        new = self.check_real(["10:main.go:undefined: other"], ["10:main.go:undefined: qrterminal"])
        self.assertEqual([f["rule"] for f in new], ["load-error"])

    def test_the_same_message_in_another_file_fails(self):
        new = self.check_real(["10:b.go:undefined: x"], ["10:a.go:undefined: x"])
        self.assertEqual([f["rule"] for f in new], ["load-error"])

    def test_one_error_swapped_for_a_different_one_fails(self):
        # Same count on both sides, but the change's error text is not among the base's.
        # Today's count-only comparison passes this; the text comparison must not.
        new, notes = self.check_texts(
            ["pkg/a.go:10:2: missing struct field"],
            ["pkg/b.go:10:2: expected declaration, found 'x'"])
        self.assertEqual(len(new), 1, notes)
        self.assertEqual(new[0]["rule"], "load-error")
        self.assertIn("missing struct field", new[0]["message"])

    def test_same_text_passes_when_the_snapshot_folder_differs(self):
        # The head and base snapshots live in different folders, so a path in the error text
        # must be normalised before comparing, or the same error would count as new.
        change = GosecLoadErrorChange(tempfile.mkdtemp(dir=self.tmp), None, None)
        head_text = os.path.join(change.dirs["head"], "pkg", "foo.go") + ":10:2: expected declaration"
        for side, text in (("head", head_text),
                           ("base", head_text.replace(change.dirs["head"], change.dirs["base"]))):
            with open(os.path.join(change.dirs[side], "LOADTEXTS"), "w") as fh:
                fh.write(text + "\n")
        notes = []
        with mock.patch.object(vc, "tool", return_value=self.fake):
            new, _ = vc.check_gosec(change, notes)
        self.assertEqual(new, [], notes)

    def refused(self, errors=0, built=(), **fake_env):
        """The message when the change and the base give the same result, which used to pass."""
        change = GosecLoadErrorChange(tempfile.mkdtemp(dir=self.tmp), errors, errors)
        with mock.patch.object(vc, "tool", return_value=self.fake), \
                mock.patch.object(vc, "built_go_files", return_value=set(built)), \
                mock.patch.dict(os.environ, fake_env):
            with self.assertRaises(vc.CannotRun) as caught:
                vc.check_gosec(change, [])
        return str(caught.exception)

    def test_a_package_that_cannot_load_fails_even_when_the_base_cannot_load_it_either(self):
        self.assertIn("could not load", self.refused(errors=1, FAKE_PKG="/x/internal/server/api.go"))

    def test_a_built_file_gosec_never_checked_fails(self):
        message = self.refused(built=["/x/a.go", "/x/llm/claudecode/b.go"], FAKE_CHECKED="/x/a.go")
        self.assertIn("did not check 1 of the 2", message)
        self.assertIn("/x/llm/claudecode/b.go", message)

    def test_a_skipped_taint_pass_fails_even_when_the_base_skips_it_too(self):
        """docs/howto/codeql-local-scan.md "A check that cannot run fails": a new import cycle."""
        message = self.refused(FAKE_SKIPPED="a")
        self.assertIn("did not analyse", message)
        self.assertIn("named a", message)

    def test_an_analyzer_that_failed_to_run_fails(self):
        """docs/howto/codeql-local-scan.md "A check that cannot run fails"."""
        self.assertIn("G704", self.refused(FAKE_ANALYZER_ERROR="1"))

    def fixture_check(self, skipped):
        change = GosecLoadErrorChange(tempfile.mkdtemp(dir=self.tmp), 0, 0)
        for path in change.dirs.values():
            os.makedirs(os.path.join(path, "testdata", "f"))
            with open(os.path.join(path, "testdata", "f", "a.go"), "w") as fh:
                fh.write("// fixture\npackage server\n")
            with open(os.path.join(path, "LOADREAL"), "w") as fh:
                fh.write("3:f/a.go:undefined: Server\n")
        with mock.patch.object(vc, "tool", return_value=self.fake), \
                mock.patch.dict(os.environ, {"FAKE_SKIPPED": skipped}):
            return vc.check_gosec(change, [])[0]

    def test_the_skip_of_a_testdata_fixture_is_tolerated(self):
        """docs/howto/codeql-local-scan.md: only testdata fixtures may stay unscanned."""
        self.assertEqual(self.fixture_check("server"), [])

    def test_a_second_skip_with_a_fixture_name_fails(self):
        """docs/howto/codeql-local-scan.md: a real package sharing a fixture's name is not excused."""
        with self.assertRaises(vc.CannotRun) as caught:
            self.fixture_check("server server")
        self.assertIn("1 package(s) named server", str(caught.exception))

    def test_no_report_with_exit_0_fails(self):
        self.assertIn("wrote no report", self.refused(FAKE_NO_REPORT="1"))


class GosecPackageLoadTest(unittest.TestCase):
    def test_a_package_level_error_is_tolerated_only_for_testdata(self):
        def data(path):
            return {"Golang errors": {"": [{"error": "# command-line-arguments\n%s:5:10: undefined: S" % path}]}}
        self.assertEqual(vc.broken_packages(data("scripts/x/testdata/f/api.go")), [])
        self.assertEqual(len(vc.broken_packages(data("internal/server/api.go"))), 1)
        self.assertEqual(len(vc.broken_packages({"Golang errors": {"": [{"error": "no position"}]}})), 1)

    def test_a_package_go_reports_as_broken_fails(self):
        """docs/howto/codeql-local-scan.md "A check that cannot run fails": an import cycle."""
        with tempfile.TemporaryDirectory() as tmp:
            for name, text in (("go.mod", "module example\n\ngo 1.22\n"),
                               ("a/a.go", 'package a\n\nimport _ "example/b"\n'),
                               ("b/b.go", 'package b\n\nimport _ "example/a"\n')):
                os.makedirs(os.path.dirname(os.path.join(tmp, name)), exist_ok=True)
                with open(os.path.join(tmp, name), "w") as fh:
                    fh.write(text)
            with self.assertRaises(vc.CannotRun) as caught:
                vc.built_go_files(None, tmp, dict(os.environ))
            self.assertIn("import cycle not allowed", str(caught.exception))

    def test_part_of_a_file_list_is_widened_to_the_whole_package(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp = os.path.realpath(tmp)
            module = os.path.join(tmp, "module")
            os.makedirs(module)
            for name, text in (("go.mod", "module example\n\ngo 1.22\n"), ("a.go", "package p\n"),
                               ("b.go", "package p\n"), ("b_test.go", "package p\n")):
                with open(os.path.join(module, name), "w") as fh:
                    fh.write(text)
            go = os.path.join(vc.gosec_go_dir(os.path.join(tmp, "work")), "go")
            out = vc.run([go, "list", "-e", "-f", "{{range .GoFiles}}{{println .}}{{end}}", "--",
                          os.path.join(module, "a.go")], cwd=module).stdout.split()
            self.assertEqual(sorted(os.path.basename(p) for p in out), ["a.go", "b.go"])
            env = dict(os.environ)
            built = vc.built_go_files(None, module, env)
            self.assertEqual(built, {os.path.join(module, n) for n in ("a.go", "b.go")})


if __name__ == "__main__":
    unittest.main()
