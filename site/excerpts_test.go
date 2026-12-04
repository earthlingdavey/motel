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
)

// TestExcerpts: each code block the page says is quoted from a file
// in the repository (data-source) still says what that file says.
// Each line of the block is looked for in the file, as whole words and
// after the line before it. It may leave out what comes before it on
// its source line (a prompt, a log line's prefix, the "#" of an example
// in a comment) and a comment after it, or the quote that closes it,
// but nothing else: a source
// line that has grown fails, as does one the page cuts short, unless
// the page's next lines go on with it (a long line the page splits). A
// line the page wrote itself (class "own": a comment, or the block
// around the quoted lines) is not looked for, and the search starts
// again from the top of the file after it. Runs of white space count
// as one space.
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
		var norm []string
		for _, l := range strings.Split(string(raw), "\n") {
			norm = append(norm, strings.Join(strings.Fields(l), " "))
		}
		file := strings.Join(norm, "\n")
		var lines []quoted
		for _, l := range strings.Split(m[2], "\n") {
			text := strings.Join(strings.Fields(html.UnescapeString(tags.ReplaceAllString(l, ""))), " ")
			if text != "" || own.MatchString(l) {
				lines = append(lines, quoted{text, own.MatchString(l)})
			}
		}
		at := 0
		for k := 0; k < len(lines); k++ {
			if lines[k].own {
				at = 0
				continue
			}
			end, n := match(file, lines[k:], at)
			if end < 0 {
				t.Errorf("%s no longer says, at this point of the page's excerpt: %s", src, lines[k].text)
				continue
			}
			at = end
			k += n - 1
		}
	}
	for src, seen := range want {
		if !seen {
			t.Errorf("no block on the page is checked against %s", src)
		}
	}
}

type quoted struct {
	text string
	own  bool
}

// match finds lines[0] in file at or after at, as whole words and so
// that its source line says nothing after it but a comment or the
// quote that closes it (output quoted in a comment), or goes on
// with the lines after it on the page. It returns where the match ends
// and how many of lines it took, or -1.
func match(file string, lines []quoted, at int) (int, int) {
	for {
		i := find(file, lines[0].text, at)
		if i < 0 {
			return -1, 0
		}
		end, n := i+len(lines[0].text), 1
		for {
			gap := len(file[end:]) - len(strings.TrimLeft(file[end:], " "))
			rest, _, _ := strings.Cut(file[end+gap:], "\n")
			if strings.Trim(rest, "\"'`)") == "" || strings.HasPrefix(rest, "#") || strings.HasPrefix(rest, "//") {
				return end, n
			}
			if n == len(lines) || lines[n].own || find(rest, lines[n].text, 0) != 0 {
				break
			}
			end += gap + len(lines[n].text)
			n++
		}
		at = i + 1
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
