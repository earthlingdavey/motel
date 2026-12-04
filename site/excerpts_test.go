package main

import (
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// root is the repository the page quotes and links into.
const root = ".."

var (
	sourced = regexp.MustCompile(`(?s)<pre[^>]*\bdata-source="([^"]+)"[^>]*>(.*?)</pre>`)
	own     = regexp.MustCompile(`class="[^"]*\bown\b`)
	tags    = regexp.MustCompile(`<[^>]+>`)
	spaces  = regexp.MustCompile(`\s+`)
)

// TestExcerpts: each code block the page says is quoted from a file
// in the repository (data-source) still says what that file says.
// Each line of the block is looked for in the file, as whole words and
// after the line before it; a line the page wrote itself (class "own": a comment, or
// the block around the quoted lines) is not looked for, and the search
// starts again from the top of the file after it. Runs of white space
// count as one space, so a line the page splits in two still matches.
// The lines are checked rather than generated from the files because
// each block leaves things out (comments, the blocks around it) and
// marks words, and what to leave out is the page's choice; a check
// fails as soon as a quoted line changes, which is when the page needs
// a person to look.
func TestExcerpts(t *testing.T) {
	page := string(built(t).page.body)
	want := map[string]bool{
		"examples/box/deploy.example.com/Caddyfile": false,
		"docs/first-deploy.md":                      false,
		"liveswap/README.md":                        false,
		"docs/backups.md":                           false,
	}
	for _, m := range sourced.FindAllStringSubmatch(page, -1) {
		src := m[1]
		want[src] = true
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(src)))
		if err != nil {
			t.Errorf("a block quotes %s: %v", src, err)
			continue
		}
		file := spaces.ReplaceAllString(string(raw), " ")
		at := 0
		for _, line := range strings.Split(m[2], "\n") {
			if own.MatchString(line) {
				at = 0
				continue
			}
			text := strings.TrimSpace(spaces.ReplaceAllString(html.UnescapeString(tags.ReplaceAllString(line, "")), " "))
			if text == "" {
				continue
			}
			i := find(file, text, at)
			if i < 0 {
				t.Errorf("%s no longer says, at this point of the page's excerpt: %s", src, text)
				continue
			}
			at = i + len(text)
		}
	}
	for src, seen := range want {
		if !seen {
			t.Errorf("no block on the page is checked against %s", src)
		}
	}
}

// find is where text is in file at or after at, as whole words: what
// comes right before and after it is not part of a word or a path, so
// "./migrate" is not found in "./migrate-db". -1 if it is nowhere.
func find(file, text string, at int) int {
	for at <= len(file) {
		i := strings.Index(file[at:], text)
		if i < 0 {
			return -1
		}
		i += at
		end := i + len(text)
		if (i == 0 || !wordy(file[i-1])) && (end == len(file) || !wordy(file[end])) {
			return i
		}
		at = i + 1
	}
	return -1
}

func wordy(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("_-./$", c) >= 0
}
