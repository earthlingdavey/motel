package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var repoLink = regexp.MustCompile(`href="` + regexp.QuoteMeta(repo) + `/(blob|tree)/([^/"]+)/([^"#]+)(?:#[^"]*)?"`)

// TestRepoLinks: every link into the repository is pinned to the
// release, and the file or directory it names exists here (it is not
// checked at the tag itself: the tree is what a pull request can
// change). A #fragment is not checked: that would make this test a
// reader of README.md, which .github/scripts/ci-changes.py would then
// have to list, and every pull request that changes the README alone
// would run all of CI.
func TestRepoLinks(t *testing.T) {
	page := string(built(t).page.body)
	links := repoLink.FindAllStringSubmatch(page, -1)
	if len(links) == 0 {
		t.Fatal("no link into the repository found")
	}
	for _, m := range links {
		kind, tag, p := m[1], m[2], m[3]
		if tag != release {
			t.Errorf("%s is pinned to %s, not %s", m[0], tag, release)
		}
		fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			t.Errorf("%s: %v", m[0], err)
			continue
		}
		if fi.IsDir() != (kind == "tree") {
			t.Errorf("%s: a %s link to a %s", m[0], kind, map[bool]string{true: "directory", false: "file"}[fi.IsDir()])
		}
	}
	if strings.Contains(page, "/blob/main/") || strings.Contains(page, "/tree/main/") {
		t.Error("a link follows main, not the release")
	}
}

// TestReleaseSaidOnce: the release is written in one place in site/,
// the const, so moving the page to the next release is one edit. The
// screens are left out: they are the client's demo data, whose own
// version is the fixture's.
func TestReleaseSaidOnce(t *testing.T) {
	n := 0
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(p, "screens"+string(filepath.Separator)) || filepath.Ext(p) == ".woff2" {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if c := strings.Count(string(raw), release); c > 0 {
			n += c
			if p != "page.go" {
				t.Errorf("%s says %s %d times: the page takes it from page.go's release", p, release, c)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%s is said %d times in site/, want once", release, n)
	}
	if !strings.Contains(string(built(t).page.body), release+" · Debian 13") {
		t.Error("the page does not name the release it installs")
	}
}
