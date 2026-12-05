package main

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

var repoLink = regexp.MustCompile(
	`href="` + regexp.QuoteMeta(repo) + `/(blob|tree)/([^/"]+)/([^"#]+)(?:#[^"]*)?"`)

// TestRepoLinks: every link into the repository follows main, or,
// in a page stamped with a release, is pinned to its tag; and the file
// or directory it names exists here (it is not checked at a tag: the
// tree is what a pull request can change). A #fragment is not
// checked: that would make this test a reader of README.md, which
// .github/scripts/ci-changes.py would then have to list, and every
// pull request that changes the README alone would run all of CI.
func TestRepoLinks(t *testing.T) {
	for _, rel := range []string{"", "v1.2.3"} {
		s, err := build(files, rel)
		if err != nil {
			t.Fatal(err)
		}
		page := string(s.page.body)
		links := repoLink.FindAllStringSubmatch(page, -1)
		if len(links) == 0 {
			t.Fatal("no link into the repository found")
		}
		want := "main"
		if rel != "" {
			want = rel
		}
		for _, m := range links {
			kind, ref, p := m[1], m[2], m[3]
			if ref != want {
				t.Errorf("stamped %q: %s follows %s, not %s", rel, m[0], ref, want)
			}
			fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(p)))
			if err != nil {
				t.Errorf("%s: %v", m[0], err)
				continue
			}
			if fi.IsDir() != (kind == "tree") {
				is := map[bool]string{true: "directory", false: "file"}[fi.IsDir()]
				t.Errorf("%s: a %s link to a %s", m[0], kind, is)
			}
		}
	}
}

var (
	// releaseNumber is a release tag written out.
	releaseNumber = regexp.MustCompile(`\bv[0-9]+\.[0-9]+\.[0-9]+\b`)
	terms         = regexp.MustCompile(`(?s)<pre class="term".*?</pre>`)
)

// TestNoReleaseWritten: no release is written in site/, so the page in
// main never says it is some release's; a release build is stamped
// with its own. The page names the release it is stamped with, and
// none unstamped. Left out: the screens, the client's demo data, whose
// version is the fixture's; the pins, copies of the docs, whose
// releases are the docs' (a line the page quotes from one is on the
// page, and checked there); the tests, which stamp made-up releases;
// and the fonts. "Since 0.7.0" on the page is history, not a release
// the page is of, and has no "v".
func TestNoReleaseWritten(t *testing.T) {
	found, err := releasesIn(os.DirFS("."))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		t.Errorf("%s (if git does not track the file, it is not the site's: remove it)", f)
	}
	page := terms.ReplaceAllString(string(built(t).page.body), "")
	if m := releaseNumber.FindString(page); m != "" {
		t.Errorf("the unstamped page names %s outside the screens", m)
	}
	s, err := build(files, "v1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(s.page.body), ">v1.2.3 · Debian 13") {
		t.Error("the page stamped v1.2.3 does not name it")
	}
}

// releasesIn is each release written in a file of fsys, as "<file>
// writes the release <tag>". Not looked at: the screens, the pins, the
// tests and the fonts (above), and any file with a NUL byte, which is
// no text: a binary built in site/ (go build there writes one named
// site) holds the Go toolchain's own version.
func releasesIn(fsys fs.FS) ([]string, error) {
	var found []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(p, "screens/") || strings.HasPrefix(p, "pins/") ||
			strings.HasSuffix(p, "_test.go") || path.Ext(p) == ".woff2" {
			return err
		}
		raw, err := fs.ReadFile(fsys, p)
		if err != nil || bytes.IndexByte(raw, 0) >= 0 {
			return err
		}
		for _, m := range releaseNumber.FindAllString(string(raw), -1) {
			found = append(found, p+" writes the release "+m)
		}
		return nil
	})
	return found, err
}

// TestReleasesInSkipsBinaries: a binary and a pin are not read for
// releases, a text file is.
func TestReleasesInSkipsBinaries(t *testing.T) {
	fsys := fstest.MapFS{
		"site":         {Data: []byte("\x7fELF\x00go1.27 v1.0.0")},
		"pins/one.txt": {Data: []byte("apt install ./moteld_0.8.1 # v0.8.1")},
		"note.md":      {Data: []byte("since v1.2.3")},
	}
	found, err := releasesIn(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0] != "note.md writes the release v1.2.3" {
		t.Errorf("found %q", found)
	}
}

// TestStampRefused: a stamp that is not a plain release tag stops the
// binary before it serves.
func TestStampRefused(t *testing.T) {
	for _, rel := range []string{"1.2.3", "v1.2", "v1.2.3-rc1", "main", "v1.2.3 "} {
		if _, err := build(files, rel); err == nil {
			t.Errorf("build stamped %q: no error", rel)
		}
	}
}
