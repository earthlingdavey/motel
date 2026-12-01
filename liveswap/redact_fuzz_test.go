// Fuzz target for the filter at the doors: whatever an env_file value
// is, and whatever text of the app's surrounds it, none of the forms the
// filter promises to catch (as written, JSON-escaped, base64, hex,
// URL-escaped) survives in the text a door lets through, nor in that
// text as a reader decodes it from the answer that carries it, and the
// key it belonged to is named. The corpus test (TestRedactorCorpus)
// holds the other direction — what must survive; this one holds only
// the leak side.
package liveswap

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

func FuzzDoorText(f *testing.F) {
	for _, s := range [][3]string{
		{"hunter2hunter2", "dial ", " failed"},
		{`p@ss"w\ord-12345`, `{"error":"`, `"}`},
		{"k3J9xQ2mZ8pL0vT7wR4nY6bH1", "", ""},
		{"redacted", "a ", " b"},
		{"[redacted:X]", "", ""},
		{"with space in it", "x", "y"},
		{"ünïcödé-secret", "<", ">"},
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "aaaa", "aaaa"},
		{"12345678", "00", "00"},
		{"succeeded", `"status":"`, `"`},
		{`20Z","error":"`, "", ""},
		// Text whose answer spells the value in its raw bytes only, by
		// an escape or a key name the encoder writes beside it.
		{"c0ffee1234abcd", "<0ffee1234abcd ", ""},
		{"26a9f3b7c1d2e4f5", "x=1&a9f3b7c1d2e4f5 ", ""},
		{"tok_live_9f8e7d", "\tok_live_9f8e7d ", ""},
		{`hunter22\`, `pw="hunter22" `, ""},
		{"abc\x01defgh", "\x1abc\x01defgh ", ""},
		{`log_tail":["`, "", ""},
		{`abcd\tefgh`, "abcd\tefgh ", ""},
		// The decoded answer's U+FFFD for the app's byte that is not
		// UTF-8 completes the value.
		{"abc\ufffddefgh", "abc\xffdefgh ", ""},
	} {
		f.Add(s[0], s[1], s[2])
	}
	f.Fuzz(func(t *testing.T, value, prefix, suffix string) {
		// Below the floor, or not a value an env_file line can carry.
		// Invalid UTF-8 is out too: a stray lead byte at the value's end
		// and a stray continuation byte after it fuse into one character
		// once placed side by side, which no encoding of the value alone
		// can match — an artefact of the harness, not a form the filter
		// promises.
		if len(value) < secretMinLen || strings.ContainsAny(value, "\x00\n=") || !utf8.ValidString(value) {
			return
		}
		r := NewRedactor([]string{"SECRET=" + value})
		forms := []string{value, string(mustQuote(t, value)), base64.StdEncoding.EncodeToString([]byte(value)),
			base64.RawStdEncoding.EncodeToString([]byte(value)), base64.URLEncoding.EncodeToString([]byte(value)),
			base64.RawURLEncoding.EncodeToString([]byte(value)), hex.EncodeToString([]byte(value)),
			url.QueryEscape(value), url.PathEscape(value)}
		for _, form := range forms {
			// No exemption, for a word of motel's vocabulary or for a
			// value that is a substring of the usual marker ("redacted",
			// say): the marker is chosen per key so that it never
			// contains a form of the value.
			d := &door{r: r, seen: map[string]bool{}}
			text := d.text(prefix + form + suffix)
			for _, f := range forms {
				if strings.Contains(string(text), f) {
					t.Fatalf("form %q of %q survived in %q", f, value, text)
				}
			}
			if keys := d.keys(); len(keys) != 1 || keys[0] != "SECRET" {
				t.Fatalf("form %q: keys = %v", form, keys)
			}
			// The answer that carries the text, as a reader decodes it:
			// the same text, each byte that is not UTF-8 one U+FFFD as
			// the encoder writes it (strings.ToValidUTF8 makes one of a
			// run), and so holding no form either. Its raw bytes are not
			// searched: an escape or a key name the encoder writes
			// beside the app's text can spell a value the text does not
			// hold (`\u0000` beside zeros), the accepted row on an
			// answer's raw bytes in DESIGN-liveswap.md.
			body, err := json.Marshal(wire.DeployDetail{LogTail: []wire.AppText{text}})
			if err != nil {
				t.Fatal(err)
			}
			var back wire.DeployDetail
			if err := json.Unmarshal(body, &back); err != nil || len(back.LogTail) != 1 {
				t.Fatalf("the answer does not read back (%v): %s", err, body)
			}
			got := string(back.LogTail[0])
			if want := string([]rune(string(text))); got != want {
				t.Fatalf("the answer reads %q, the door let through %q", got, want)
			}
			// Where the app wrote bytes that are not UTF-8, the
			// encoder's U+FFFD can complete a value that holds one; the
			// app did not write it (the same row).
			badBytes := !utf8.ValidString(string(text))
			for _, f := range forms {
				if badBytes && strings.ContainsRune(f, utf8.RuneError) {
					continue
				}
				if strings.Contains(got, f) {
					t.Fatalf("form %q of %q is in the answer as a reader decodes it: %s", f, value, body)
				}
			}
		}
	})
}

func mustQuote(t *testing.T, s string) []byte {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b[1 : len(b)-1]
}
