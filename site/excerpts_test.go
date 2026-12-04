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
	cut     = regexp.MustCompile(`class="[^"]*\bcut\b`)
	tags    = regexp.MustCompile(`<[^>]+>`)
)

// TestExcerpts: each code block the page says is quoted from a file
// in the repository (data-source) still says what that file says.
// Each line of the block is looked for in the file, as whole words. It
// may leave out what comes before it on its source line (a prompt, a
// log line's prefix, the "#" of an example in a comment), and a comment
// or a closing quote after it, but nothing else: a source line that
// has grown fails, as does one the page cuts short, unless the page's
// next lines go on with it (a long line the page splits, with or
// without a shell's backslash at the end of each part). The next
// line on the page is the next line of the source, blank lines and
// comments aside, so a line added in the middle of a quoted run fails
// too; the page marks where it leaves source lines out with a blank
// line, or with an empty span of class "cut" at the end of the line
// before. A line the page wrote itself (class "own": a comment, or the
// block around the quoted lines) is not looked for, and the search
// starts again from the top of the file after it. Runs of white space
// count as one space.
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
			// A shell line the page continues with a backslash, where its
			// source may not (it splits a long line).
			text, cont := strings.CutSuffix(text, " \\")
			lines = append(lines, quoted{text, own.MatchString(l), cut.MatchString(l), cont})
		}
		at, next, inComment := 0, false, false
		for k := 0; k < len(lines); k++ {
			if lines[k].own {
				at, next = 0, false
				continue
			}
			if lines[k].text == "" {
				next = false
				continue
			}
			end, n := match(file, lines[k:], at, next, inComment)
			if end < 0 {
				t.Errorf("%s no longer says, at this point of the page's excerpt: %s", src, lines[k].text)
				next = false
				continue
			}
			k += n - 1
			at, next = end, !lines[k].cut
			// Quoted out of a commented example (backups.md's backup
			// block): the lines around it are commented too, and are
			// part of the example, not comments to pass over.
			from := strings.LastIndex(file[:end], "\n") + 1
			inComment = comment(file[from:]) && !comment(lines[k].text)
		}
	}
	for src, seen := range want {
		if !seen {
			t.Errorf("no block on the page is checked against %s", src)
		}
	}
}

type quoted struct {
	text           string
	own, cut, cont bool
}

// match finds lines[0] in file at or after at, as whole words and so
// that its source line says nothing after it but a comment or the
// quote that closes it (output quoted in a comment), or goes on
// with the lines after it on the page. With next, the line before it
// on the page ended at at, and the source lines between the two may
// only be blank or comments; inComment, the line before it was quoted
// out of a commented example, whose other lines are no comments to
// pass over. A line the source shows after a shell prompt, "$ ", is a
// transcript of it being typed, and not taken for it. It returns where
// the match ends and how many of lines it took, or -1.
func match(file string, lines []quoted, at int, next, inComment bool) (int, int) {
	from := at
	for {
		i := find(file, lines[0].text, at)
		if i < 0 {
			return -1, 0
		}
		if between := strings.Split(file[from:i], "\n"); next && len(between) > 2 {
			for _, l := range between[1 : len(between)-1] {
				quiet := l == "" || comment(l) && (!inComment || strings.Trim(l, "#/ ") == "")
				if !quiet {
					return -1, 0
				}
			}
		}
		if strings.HasSuffix(file[strings.LastIndex(file[:i], "\n")+1:i], "$ ") {
			at = i + 1
			continue
		}
		end, n := i+len(lines[0].text), 1
		for {
			gap := len(file[end:]) - len(strings.TrimLeft(file[end:], " "))
			rest, _, _ := strings.Cut(file[end+gap:], "\n")
			said := strings.Trim(rest, "\"'`).,") == "" || gap > 0 && comment(rest)
			if said || lines[n-1].cont && rest == "\\" {
				return end, n
			}
			if n == len(lines) || lines[n].own || lines[n].text == "" ||
				find(rest, lines[n].text, 0) != 0 {
				break
			}
			end += gap + len(lines[n].text)
			n++
		}
		at = i + 1
	}
}

// comment says whether a (normalised) source line is a comment in the
// languages the page quotes, or a markdown fence.
func comment(l string) bool {
	return strings.HasPrefix(l, "#") || strings.HasPrefix(l, "//") || strings.HasPrefix(l, "```")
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
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		strings.IndexByte("_-./$", c) >= 0
}

// TestMatchSkipsNoLine: a quoted line found only after a source line
// it was rejected on (one that goes on after it) is not adjacent to
// the line before it.
func TestMatchSkipsNoLine(t *testing.T) {
	file := "A\nB --extra\nB"
	end, _ := match(file, []quoted{{text: "A"}}, 0, false, false)
	if end < 0 {
		t.Fatal("A not found")
	}
	if end, _ := match(file, []quoted{{text: "B"}}, end, true, false); end >= 0 {
		t.Error("B was matched past the line B --extra, which the page leaves out")
	}
	if end, _ := match("A\n# note\n\nB", []quoted{{text: "B"}}, 1, true, false); end < 0 {
		t.Error("B was not matched past a comment and a blank line")
	}
}
