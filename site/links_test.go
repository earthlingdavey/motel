package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
// version is the fixture's; the tests, which stamp made-up releases;
// and the fonts. "Since 0.7.0" on the page is history, not a release
// the page is of, and has no "v".
func TestNoReleaseWritten(t *testing.T) {
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(p, "screens"+string(filepath.Separator)) ||
			strings.HasSuffix(p, "_test.go") || filepath.Ext(p) == ".woff2" {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range releaseNumber.FindAllString(string(raw), -1) {
			t.Errorf("%s writes the release %s", p, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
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

// TestStampRefused: a stamp that is not a plain release tag stops the
// binary before it serves.
func TestStampRefused(t *testing.T) {
	for _, rel := range []string{"1.2.3", "v1.2", "v1.2.3-rc1", "main", "v1.2.3 "} {
		if _, err := build(files, rel); err == nil {
			t.Errorf("build stamped %q: no error", rel)
		}
	}
}
