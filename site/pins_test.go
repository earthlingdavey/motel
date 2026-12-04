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
	sourced = regexp.MustCompile(`(?s)<pre\b[^>]*\bdata-source="([^"]+)"[^>]*>(.*?)</pre>`)
	pinsOf  = regexp.MustCompile(`\bdata-pins="([^"]*)"`)
	own     = regexp.MustCompile(`<span class="[^"]*\bown\b[^"]*">[^<]*</span>`)
	tags    = regexp.MustCompile(`<[^>]+>`)
)

// TestPins: each code block the page quotes from a file of the
// repository (data-source) names its pins (data-pins): files in pins/,
// each a passage copied from that file. Each pin is still in the file,
// word for word and as one unbroken run of lines, so any change inside
// a pinned passage fails, a harmless one too: the page may need a
// person to look. And each line of the block is part of one line of
// its pins, once the page's own words (a span of class "own") and
// its tags are taken out and runs of white space made one, so the page
// quotes nothing its pins do not hold. Lines outside a pin are not
// watched.
func TestPins(t *testing.T) {
	raw, err := fs.ReadFile(files, "page.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(raw)
	named := map[string]bool{}
	for _, m := range sourced.FindAllStringSubmatchIndex(page, -1) {
		src, body := page[m[2]:m[3]], page[m[4]:m[5]]
		at := strings.Count(page[:m[0]], "\n") + 1
		source, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(src)))
		if err != nil {
			t.Errorf("site/page.html:%d quotes %s: %v", at, src, err)
			continue
		}
		var names []string
		if p := pinsOf.FindStringSubmatch(page[m[0]:m[4]]); p != nil {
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
			l = html.UnescapeString(tags.ReplaceAllString(own.ReplaceAllString(l, ""), ""))
			l = strings.Join(strings.Fields(l), " ")
			if l != "" && !slices.ContainsFunc(held, func(h string) bool { return strings.Contains(h, l) }) {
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

// pinned is the lines of the pin name, which the block at line at of
// the page quotes from src (source). If src no longer holds them, then
// with -update they are copied again, from the one line of src that is
// the pin's first to the next that is its last.
func pinned(t *testing.T, name, src, source string, at int) []string {
	t.Helper()
	file := "pins/" + name + ".txt"
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Error(err)
		return nil
	}
	pin := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if strings.Contains("\n"+source+"\n", "\n"+strings.Join(pin, "\n")+"\n") {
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
	for j := first + 1; first >= 0 && j < len(lines); j++ {
		if lines[j] == pin[len(pin)-1] {
			again := lines[first : j+1]
			if err := os.WriteFile(file, []byte(strings.Join(again, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Logf("copied site/%s again from %s. %s.", file, src, reread)
			return again
		}
	}
	t.Errorf("%s no longer holds the passage pinned in site/%s, and -update cannot copy it again: "+
		"the pin's first line is not on exactly one line there, or its last line is not after it. "+
		"%s, then copy the passage by hand.", src, file, reread)
	return pin
}
