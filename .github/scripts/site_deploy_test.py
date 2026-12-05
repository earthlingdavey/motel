#!/usr/bin/env python3
"""site-tarball.sh and site-deploy.sh, run by `make site-deploy-check`:
stdlib unittest, with fakes of go, make, gh and the examples' deploy.sh
on the scripts' way, so nothing is built, asked of GitHub or sent. What
only a run can show (the go build itself, the token's claims, the
server's answer) is site/README.md's to list."""
import gzip
import hashlib
import io
import os
import subprocess
import tarfile
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
TARBALL = os.path.join(HERE, "site-tarball.sh")
DEPLOY = os.path.join(HERE, "site-deploy.sh")

# Writes what it was asked to build, less the output path, so that the
# tarball shows the build's settings and two builds of one tree match.
FAKE_GO = r"""#!/bin/sh
out=
args=
while [ $# -gt 0 ]; do
	case $1 in -o) out=$2; shift 2; continue ;; esac
	args="$args $1"
	shift
done
printf 'GOOS=%s GOARCH=%s CGO_ENABLED=%s GOWORK=%s GOFLAGS=%s args=%s\n' \
	"$GOOS" "$GOARCH" "$CGO_ENABLED" "$GOWORK" "$GOFLAGS" "$args" >"$out"
[ -z "${FAKE_GO_DIFFER:-}" ] || echo "${GOCACHE:-}" >>"$out"
[ -z "${FAKE_MTIME:-}" ] || touch -d "@$FAKE_MTIME" "$out"
"""

FAKE_MAKE = r"""#!/bin/sh
printf '%s\n' "$@" >>"$LOG/make"
[ -z "${FAKE_MAKE_FAIL:-}" ] || exit 2
printf 'a tarball\n' >build/site.tar.gz
"""

FAKE_GH = r"""#!/bin/sh
printf '%s\n' "$@" >>"$LOG/gh"
[ -z "${FAKE_GH_FAIL:-}" ] || exit 1
printf '%s' "$FAKE_RELEASES"
"""

FAKE_DEPLOY = r"""#!/bin/sh
{
	echo "VERSION=$VERSION"
	echo "args=$*"
	echo "body=$(cat "$1")"
} >>"$LOG/deploy"
"""


def tree(fakes):
    """A temporary checkout: build/, site/, the fakes in bin/ and the
    examples' deploy.sh where the script runs it."""
    d = tempfile.TemporaryDirectory()
    root = d.name
    for sub in ("build", "site", "bin", "log", "examples/node/scripts"):
        os.makedirs(os.path.join(root, sub))
    for name, body in fakes.items():
        p = os.path.join(root, name)
        with open(p, "w") as f:
            f.write(body)
        os.chmod(p, 0o755)
    return d


def run(script, root, env, args=(), umask=None):
    e = {
        "PATH": os.path.join(root, "bin") + os.pathsep + os.environ["PATH"],
        "LOG": os.path.join(root, "log"),
        **env,
    }
    pre = (lambda: os.umask(umask)) if umask is not None else None
    return subprocess.run(["sh", script, *args], cwd=root, env=e, capture_output=True,
                          text=True, preexec_fn=pre)


def log(root, name):
    p = os.path.join(root, "log", name)
    if not os.path.exists(p):
        return None
    with open(p) as f:
        return f.read()


class Tarball(unittest.TestCase):
    def build(self, env, umask=None, fakes=()):
        d = tree({"bin/go": FAKE_GO, **dict(fakes)})
        self.addCleanup(d.cleanup)
        out = os.path.join(d.name, "build", "site.tar.gz")
        # An earlier run's, which a run that fails must not leave.
        with open(out, "w") as f:
            f.write("stale")
        r = run(TARBALL, d.name, env, umask=umask)
        data = None
        if os.path.exists(out):
            with open(out, "rb") as f:
                data = f.read()
        return r, data

    def test_one_binary_fixed_header(self):
        r, data = self.build({"SITE_ARCH": "arm64"})
        self.assertEqual(r.returncode, 0, r.stderr)
        # gzip: no file name, no time (RFC 1952: FLG, then MTIME).
        self.assertEqual(data[3], 0, "FLG")
        self.assertEqual(data[4:8], b"\0\0\0\0", "MTIME")
        with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as t:
            members = t.getmembers()
            self.assertEqual([m.name for m in members], ["site"])
            m = members[0]
            self.assertTrue(m.isreg())
            self.assertEqual((m.mode, m.uid, m.gid, m.uname, m.gname, m.mtime),
                             (0o755, 0, 0, "", "", 0))
            built = t.extractfile(m).read().decode()
        for want in ("GOOS=linux ", "GOARCH=arm64 ", "CGO_ENABLED=0 ", "GOWORK=off ",
                     "GOFLAGS=-buildvcs=false ", " build -C site -trimpath -ldflags -s -w ."):
            self.assertIn(want, built)
        self.assertNotIn("main.release", built)
        self.assertIn(hashlib.sha256(data).hexdigest(), r.stdout)

    def test_stamped(self):
        r, data = self.build({"SITE_ARCH": "amd64", "SITE_RELEASE": "v1.2.3"})
        self.assertEqual(r.returncode, 0, r.stderr)
        with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as t:
            built = t.extractfile("site").read().decode()
        self.assertIn("GOARCH=amd64 ", built)
        self.assertIn(" -ldflags -s -w -X main.release=v1.2.3 .", built)

    def test_same_bytes_whatever_the_umask_and_times(self):
        _, a = self.build({"SITE_ARCH": "arm64", "FAKE_MTIME": "1000"}, umask=0o002)
        _, b = self.build({"SITE_ARCH": "arm64", "FAKE_MTIME": "2000000000"}, umask=0o077)
        self.assertIsNotNone(a)
        self.assertEqual(a, b)

    def test_two_builds_that_differ_write_nothing(self):
        r, data = self.build({"SITE_ARCH": "arm64", "FAKE_GO_DIFFER": "1"})
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("differ", r.stderr)
        self.assertIsNone(data)

    def test_a_tool_that_fails_writes_nothing(self):
        for name in ("go", "tar"):
            with self.subTest(failing=name):
                r, data = self.build({"SITE_ARCH": "arm64"},
                                     fakes={f"bin/{name}": "#!/bin/sh\nexit 2\n"})
                self.assertNotEqual(r.returncode, 0)
                self.assertIsNone(data)

    def test_refused(self):
        for env in (
            {}, {"SITE_ARCH": "386"}, {"SITE_ARCH": "arm"},
            {"SITE_ARCH": "arm64", "SITE_RELEASE": "v1.2"},
            {"SITE_ARCH": "arm64", "SITE_RELEASE": "v1.2.3-rc1"},
            {"SITE_ARCH": "arm64", "SITE_RELEASE": "1.2.3"},
            {"SITE_ARCH": "arm64", "SITE_RELEASE": "v1.2.3 "},
            {"SITE_ARCH": "arm64", "SITE_RELEASE": "v1.2.3\nv1.2.4"},
            {"SITE_ARCH": "arm64", "SITE_RELEASE": "v1.2.3.4"},
            {"SITE_ARCH": "arm64", "SITE_RELEASE": "vv1.2.3"},
        ):
            with self.subTest(env=env):
                r, data = self.build(env)
                self.assertEqual(r.returncode, 1)
                self.assertIsNone(data)


SHA = "0123456789abcdef0123456789abcdef01234567"


class Deploy(unittest.TestCase):
    def deploy(self, mode, **env):
        d = tree({"bin/make": FAKE_MAKE, "bin/gh": FAKE_GH,
                  "examples/node/scripts/deploy.sh": FAKE_DEPLOY})
        self.addCleanup(d.cleanup)
        base = {"SITE_ARCH": "arm64", "GITHUB_SHA": SHA, "GITHUB_REPOSITORY": "o/r"}
        r = run(DEPLOY, d.name, {**base, **env}, args=[mode])
        return r, {n: log(d.name, n) for n in ("make", "gh", "deploy")}

    def test_dev(self):
        r, logs = self.deploy("dev", GITHUB_REF_NAME="main")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(logs["make"], "site-tarball\nSITE_ARCH=arm64\nSITE_RELEASE=\n")
        self.assertEqual(logs["deploy"],
                         "VERSION=0123456789ab\nargs=build/site.tar.gz\nbody=a tarball\n")
        self.assertIsNone(logs["gh"])

    def test_release_newest(self):
        for tag, published in (
            ("v0.9.0", "v0.8.1\nv0.9.0\nv0.8.0\n"),
            ("v0.10.0", "v0.9.0\nv0.10.0\n"),  # by version, not by text
            ("v0.9.0", "v0.9.0\n"),
            ("v0.9.0", ""),  # its own not listed yet
            ("v0.9.0", "v0.9.0\nv0.10.0-rc1\n"),  # a newer prerelease
        ):
            with self.subTest(tag=tag, published=published):
                r, logs = self.deploy("release", GITHUB_REF_NAME=tag, FAKE_RELEASES=published)
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertEqual(logs["make"], f"site-tarball\nSITE_ARCH=arm64\nSITE_RELEASE={tag}\n")
                self.assertEqual(logs["deploy"], f"VERSION={tag}\nargs=build/site.tar.gz\nbody=a tarball\n")
                self.assertEqual(logs["gh"].split("\n")[:3], ["api", "--paginate", "repos/o/r/releases"])

    def test_release_left_alone(self):
        for tag, published, gh in (
            ("v0.8.2", "v0.9.0\nv0.8.2\n", True),
            ("v0.9.10", "v0.10.0\n", True),
            ("v0.9.0-rc1", "", False),
            ("v1.0.0-beta.2", "", False),
        ):
            with self.subTest(tag=tag, published=published):
                r, logs = self.deploy("release", GITHUB_REF_NAME=tag, FAKE_RELEASES=published)
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertIn("left as it is", r.stdout)
                self.assertIsNone(logs["make"])
                self.assertIsNone(logs["deploy"])
                self.assertEqual(logs["gh"] is not None, gh)

    def test_failures_deploy_nothing(self):
        for mode, env in (
            ("release", {"GITHUB_REF_NAME": "v0.9.0", "FAKE_GH_FAIL": "1"}),
            ("dev", {"FAKE_MAKE_FAIL": "1"}),
            ("release", {"GITHUB_REF_NAME": "v0.9.0", "FAKE_RELEASES": "", "FAKE_MAKE_FAIL": "1"}),
            ("dev", {"GITHUB_SHA": ""}),
            ("main", {}),
            ("", {}),
        ):
            with self.subTest(mode=mode, env=env):
                r, logs = self.deploy(mode, **env)
                self.assertNotEqual(r.returncode, 0)
                self.assertIsNone(logs["deploy"])


if __name__ == "__main__":
    unittest.main()
