#!/usr/bin/env python3
"""The rule of ci-changes.py, run by `make ci-changes-check`: stdlib
unittest, from the repository root."""
import contextlib
import importlib.util
import io
import os
import sys
import unittest
from unittest import mock

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
spec = importlib.util.spec_from_file_location("ci_changes", os.path.join(HERE, "ci-changes.py"))
cc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(cc)


def run(paths, tree=None):
    """The rule's answer for paths, in a tree that holds every path,
    or, given tree, only those in it."""
    out, err = io.StringIO(), io.StringIO()
    there = mock.patch.object(
        cc.os.path, "lexists", lambda p: tree is None or p in tree)
    old, sys.stdin = sys.stdin, io.StringIO("".join(p + "\n" for p in paths))
    try:
        with there, contextlib.redirect_stdout(out), \
                contextlib.redirect_stderr(err):
            cc.main()
    finally:
        sys.stdin = old
    return out.getvalue()


class Rule(unittest.TestCase):
    def test_light(self):
        for paths in (
            ["README.md"],
            ["docs/upgrading.md", "liveswap/DESIGN-liveswap.md"],
            ["usage/runs.csv", "usage/claude/lima16.csv", "usage/factors.json", "docs/footprint.md"],
        ):
            with self.subTest(paths=paths):
                self.assertEqual(run(paths), "heavy=false\n")

    def test_heavy(self):
        for paths in (
            ["liveswap/app.go"],
            ["docs/first-deploy.md", "Makefile"],
            ["docs/backups.md"],
            ["docs/first-deploy.md"],  # the site quotes it
            ["liveswap/README.md"],
            ["site/README.md"],
            ["site/NOTES.md"],  # site/ is heavy whole
            ["site/fonts/NOTICE.md"],
            ["box/DESIGN-box.md"],
            ["examples/node/README.md"],
            ["liveswap/testdata/notes.md"],
            [".github/workflows/ci.yml"],
            ["usage.md.go"],
            ["usage/broken_test.go"],  # code under usage/ is built by ./...
            ["usage/runs.csv", "usage/collect.py"],
            [],  # a diff that read nothing is a doubt, not a docs PR
        ):
            with self.subTest(paths=paths):
                self.assertEqual(run(paths), "heavy=true\n")

    def test_gone(self):
        # Deleted, or a rename's old name: a test may link to it.
        tree = {"docs/upgrading.md"}
        self.assertEqual(run(["docs/upgrading.md"], tree), "heavy=false\n")
        self.assertEqual(run(["docs/old-guide.md"], tree), "heavy=true\n")
        self.assertEqual(
            run(["docs/upgrading.md", "docs/old-guide.md"], tree), "heavy=true\n")

    def test_read_names_files_that_exist(self):
        # A renamed file leaves its old name here and its new one
        # unlisted, so the reader's file would turn light: fail instead.
        for path in sorted(cc.READ):
            with self.subTest(path=path):
                self.assertTrue(os.path.isfile(os.path.join(ROOT, path)), f"{path} is in READ but not in the tree")


if __name__ == "__main__":
    unittest.main()
