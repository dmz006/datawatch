#!/usr/bin/env python3
"""Tests for the old/new matching in scripts/validate_change.py."""

import os
import sys
import unittest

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


if __name__ == "__main__":
    unittest.main()
