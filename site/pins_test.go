package main

import (
	"flag"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// root is the repository the page quotes and links into.
const root = ".."

var (
	update  = flag.Bool("update", false, "copy again each pin whose passage changed in its source")
	block   = regexp.MustCompile(`(?s)<pre\b([^>]*)>(.*?)</pre>`)
	sourced = regexp.MustCompile(`\bdata-source="([^"]+)"`)
	pinsOf  = regexp.MustCompile(`\bdata-pins="([^"]*)"`)
	own     = regexp.MustCompile(`\bclass="[^"]*\bown\b`)
	ownSpan = regexp.MustCompile(`<span class="[^"]*\bown\b[^"]*">[^<]*</span>`)
	tags    = regexp.MustCompile(`<[^>]+>`)
)

// TestPins: each code block of the page is a screen (class "term"),
// the page's own (class "own"), or quotes a file of the repository
// (data-source) and names its pins (data-pins): files in pins/, each a
// passage copied from that file. Each pin is in the file once, word
// for word and as one unbroken run of lines, so any change inside a
// pinned passage fails, a harmless one too: the page may need a person
// to look. And each line of the block is part of one line of its pins,
// as whole words, once the page's own words (a span of class "own"
// holding only text) and its tags are taken out and runs of white
// space made one, so the page quotes nothing its pins do not hold.
// Lines outside a pin are not watched.
func TestPins(t *testing.T) {
	raw, err := fs.ReadFile(files, "page.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	named := map[string]bool{}
	for _, m := range block.FindAllStringSubmatchIndex(page, -1) {
		tag, body := page[m[2]:m[3]], page[m[4]:m[5]]
		at := strings.Count(page[:m[4]], "\n") + 1
		s := sourced.FindStringSubmatch(tag)
		if s == nil {
			if !own.MatchString(tag) && !strings.Contains(tag, `class="term"`) {
				t.Errorf("site/page.html:%d: a code block that neither quotes a file (data-source) "+
					"nor is the page's own (class \"own\")", at)
			}
			continue
		}
		src := s[1]
		source, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(src)))
		if err != nil {
			t.Errorf("site/page.html:%d quotes %s: %v", at, src, err)
			continue
		}
		var names []string
		if p := pinsOf.FindStringSubmatch(tag); p != nil {
			names = strings.Fields(p[1])
		}
		if len(names) == 0 {
			t.Errorf("site/page.html:%d: the block quoting %s names no pin (data-pins)", at, src)
		}
		var held []string
		for _, name := range names {
			named[name] = true
			for _, l := range pinned(t, name, src, string(source), at) {
				held = append(held, strings.Join(strings.Fields(l), " "))
			}
		}
		for i, l := range strings.Split(body, "\n") {
			l = html.UnescapeString(tags.ReplaceAllString(ownSpan.ReplaceAllString(l, ""), ""))
			l = strings.Join(strings.Fields(l), " ")
			if l != "" && !slices.ContainsFunc(held, func(h string) bool { return inWords(h, l) }) {
				t.Errorf("site/page.html:%d quotes %q, which none of its block's pins (%s) holds: "+
					"quote the source, pin the passage it is in, or mark the page's own words class \"own\"",
					at+i, l, strings.Join(names, " "))
			}
		}
	}
	entries, err := os.ReadDir("pins")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !named[strings.TrimSuffix(e.Name(), ".txt")] {
			t.Errorf("site/pins/%s is named by no block of the page", e.Name())
		}
	}
}

// inWords says whether part is in line as whole words: what comes
// right before and after it there is not part of a word or a path, so
// "cd box" is not in "cd boxes".
func inWords(line, part string) bool {
	return regexp.MustCompile(`(^|[^\w./$-])` + regexp.QuoteMeta(part) + `([^\w./$-]|$)`).MatchString(line)
}

func TestInWords(t *testing.T) {
	for _, c := range []struct {
		line, part string
		in         bool
	}{
		{"# backup {", "backup {", true},
		{"motel-backup[9377]: demo: ok", "demo: ok", true},
		{`# "moteld is running."`, "moteld is running.", true},
		{"cd boxes", "cd box", false},
		{"pre_start ./migrate", "pre_start ./migrat", false},
		{"pre_start ./migrate-db", "pre_start ./migrate", false},
		{"$v", "v", false},
	} {
		if inWords(c.line, c.part) != c.in {
			t.Errorf("inWords(%q, %q) = %v", c.line, c.part, !c.in)
		}
	}
}

// pinned is the lines of the pin name, which the block at line at of
// the page quotes from src (source). If src no longer holds them, then
// with -update they are copied again, from the one line of src that is
// the pin's first, when the line as many lines on is still its last.
func pinned(t *testing.T, name, src, source string, at int) []string {
	t.Helper()
	file := "pins/" + name + ".txt"
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Error(err)
		return nil
	}
	pin := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	n := strings.Count("\n"+source+"\n", "\n"+strings.Join(pin, "\n")+"\n")
	if n == 1 {
		return pin
	}
	if n > 1 {
		t.Errorf("%s holds the passage pinned in site/%s more than once, so a change to the one "+
			"the block at site/page.html:%d quotes would not be seen: widen the pin until it is found once.",
			src, file, at)
		return pin
	}
	reread := fmt.Sprintf("Reread the block at site/page.html:%d, change it if it should change", at)
	if !*update {
		t.Errorf("%s no longer holds the passage pinned in site/%s. %s, then copy the passage again "+
			"(go test ./site -run TestPins -update).", src, file, reread)
		return pin
	}
	lines := strings.Split(source, "\n")
	first := -1
	for i, l := range lines {
		if l == pin[0] {
			if first >= 0 {
				first = -1
				break
			}
			first = i
		}
	}
	if end := first + len(pin); first >= 0 && end <= len(lines) && lines[end-1] == pin[len(pin)-1] {
		again := lines[first:end]
		if err := os.WriteFile(file, []byte(strings.Join(again, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("copied site/%s again from %s. %s.", file, src, reread)
		return again
	}
	t.Errorf("%s no longer holds the passage pinned in site/%s, and -update cannot copy it again: "+
		"the pin's first line is not on exactly one line there, or the passage no longer has the "+
		"pin's number of lines and its last line. "+
		"%s, then copy the passage by hand.", src, file, reread)
	return pin
}
