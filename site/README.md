# site

motel's homepage, as one binary that serves it. It runs as an
ordinary motel app, and keeps the five rules the page itself states:
it listens on the unix socket in `$SOCKET` (127.0.0.1:8000 when that
is unset), answers `GET /health` once it can serve, finishes the
requests in flight on SIGTERM, keeps no data and writes nothing to
disk. It has no migration. Standard library only.

## What is here

- `page.html`: the page, an `html/template` with the copy in it.
- `site.css`, `tabs.js`: its style, and the script that turns the
  six screens into tabs. Without the script every screen is shown,
  one under another.
- `fonts/`: Bricolage Grotesque, Inter and JetBrains Mono, the Latin
  subsets Google Fonts serves, each with its SIL Open Font License
  text beside it. The page asks no other origin for anything; its
  Content-Security-Policy allows only its own files.
- `screens/`: the client's six screens as data, rows of
  `[text, style]` runs. They are written by the client's tests, not
  by hand (below).
- `pins/`: the passages of the repository's files that the page
  quotes, each copied from its file (below).
- `page.go`: assembles the page at start and serves it. `term.go`
  draws a screen's data as HTML: braille (the TUI's plots) as SVG
  dots, since no web font carries it, and any other character outside
  ASCII in a box one cell wide.

The finished page is not checked in. The binary builds it once at
start, from `page.html` and `screens/`, and exits before it listens if
either is bad.

## Which motel it is the page of

The page follows `main`: its excerpts are checked against `main`'s
docs, and no release is written anywhere in `site/`. A build says
which release it is of only when stamped:

```sh
go build -ldflags "-X main.release=$TAG" -o dist/site ./site
```

from the repository root, where `$TAG` is a release's tag, in that
tag's checkout.
Stamped, the page names the release and pins every link into the
repository to its tag. Unstamped (a local run, the tests, a build of
`main`), the links follow `main` and the page names no release. A
stamp that is not a plain release tag, `vN.N.N`, stops the binary at
start.

## Run it

With Go, from the repository root, `go run ./site` and open
http://127.0.0.1:8000. Without it, build a binary for your machine in
the dev container (`dist/` is ignored by git) and run that:

```sh
# GOOS=linux on Linux
docker compose run --rm -e CGO_ENABLED=0 -e GOOS=darwin dev \
  go build -o dist/site ./site
dist/site
```

Everything is served with an `ETag`; the page with
`Cache-Control: public, max-age=300`, and its files, whose URLs carry
a hash of them all (`/a/<hash>/...`), as immutable.

## The screens

`TestSiteScreens` in `client/internal/tui` draws the six screens from
the client's demo fixtures, as `motel --demo` draws them, at the
tests' fixed clock and 80x24, and compares each, with its styles, to
`screens/<name>.json`. A change to what the TUI draws on them fails
that test. If the change is meant, write the screens again:

```sh
docker compose run --rm dev \
  go test ./client/internal/tui -run TestSiteScreens -update
```

## The quoted code

Each code block on the page is a screen (class `term`), the page's
own (class `own`), or quotes a file of the repository: it names the
file (`data-source`) and its pins (`data-pins`), files in `pins/`. A
pin is a passage copied from that file: from the first line of a run
the block quotes to the end of the code block it is in, its closing
fence; in the Caddyfile, to the `}` that closes the block it is in
(`liveswap`, a site); a line of prose alone. So a pin also holds lines
the block does not show, and a change to one of those fails too; and
a block may name a pin none of whose lines it shows, which nothing
checks, and whose edits fail the same way. `TestPins` fails when the
file no longer holds a pin word for word, as one unbroken run of
lines, once, whatever the change; and when a line of the block is in
none of its pins. Reread the block on the page, change it if it
should change, then copy the passages again:

```sh
docker compose run --rm dev go test ./site -run TestPins -update
```

`-update` copies a pin again, as many lines as it has, from the one
line of its file that is the pin's first line, when the last of them
is still the pin's last. When the first is gone or found twice, or the
passage gained or lost lines, it says so: copy the passage by hand.
A pin of one or two lines is always copied by hand, as any change
inside it is to its first or last line, or to its length; the test's
message says so. A run with `-update` fails, naming each pin it
copied: reread those blocks, then run it again without.

A line of a block is in a pin when, with the page's own words (a
`<span class="own">` holding only text) and its tags taken out and
runs of white space made one, it is part of one line of the pin, as
whole words: what comes right before and after it there is not part
of a word or a path. So the page may leave out what starts or ends a
source line (a `#`, a prompt, a log line's prefix, a trailing
comment), split a line in two, and write lines and words of its own,
marked `own` (a backslash where it splits a line the source does
not).

What it lets through, knowingly:

- A line outside every pin: a pin's ends are the choice of whoever
  sets it. A line added before a pin's first line, or in the prose
  between two pins where the page shows a blank line, is not seen.
  The Caddyfile block's outer `{` and `}` are in no pin: they pass,
  as `{` and `}` lines do, against any pin line that holds one.
- Words the page drops: a page line may be any run of whole words of
  a pin's line, so it may lose a flag at its end, or words in its
  middle by being split. A word ends at any character that is not a
  letter, a digit or one of `_-./$`, so the page may also drop the
  closing `)` of `arch=$(dpkg --print-architecture)`, or show
  `curl -s localhost` where the source has `localhost:8080`.
- A pinned passage changed in the same change that copies it, as it
  was, elsewhere in its file: the pin is then found once, at the copy.
  A copy made earlier fails, as the pin is then found twice.
- The order of the page's lines.
- Anything marked `own`.
- A copy made without rereading the page: it passes whatever the page
  says. And the other way, a typo fixed inside a pin fails until the
  pin is copied again.

## What guards what

| Part | Test |
|---|---|
| The screens are the client's | `TestSiteScreens` (client) |
| Code quoted on the page still says what its file says | `TestPins`: each block's pins are still in its file word for word, and each of its lines is in one of them (The quoted code, above); its rule on made-up pages, `TestCheck`, `TestInWords` |
| Links into the repository follow `main`, or the stamped release's tag, and name files that exist | `TestRepoLinks` |
| No release is written in `site/`; a stamped page names its own, and a stamp that is no release tag is refused | `TestNoReleaseWritten`, `TestStampRefused` |
| The page loads nothing from another origin, and holds no inline script or style | `TestPageAsksNoOtherOrigin` |
| A bad template or screen stops the binary at start | `TestBuildRefuses` |
| Headers, methods, paths, and stopping on SIGTERM | `TestPage`, `TestAssets`, `TestHealthAndMethods`, `TestServesOnSocketAndStops` |

## Owed

Fixes owed, scored by the triage skill (severity, occurrence,
detection, their product; the fix's size and risk), and where each
will land.

| What | S | O | D | S×O×D | Size, risk | Lands in |
|---|---|---|---|---|---|---|
| The screens show the demo box at release 0.7.0, an app named `hostile`, and ages of `0s`, beside a page of a later release: the client's demo fixtures and the tests' clock, which `--demo` draws too | 2 | 5 | 5 | 50 | 1, 2 | a client pull request that moves the demo fixtures (`client/internal/tui/demo`), then `TestSiteScreens -update` |
| The install block fetches the latest release, while a stamped page names and links its own: between a new tag and the deploy of its page, the two differ | 3 | 5 | 5 | 75 | 2, 2 | the pull request that deploys the site, which must deploy the stamped page on every release tag |

## Accepted

Failures scored and accepted by the triage skill, with why.

| What | S | O | D | S×O×D | Size, risk | Why |
|---|---|---|---|---|---|---|
| The page assembles from some malformed screen files: a run of one or four elements (`[[["x"]]]`), `[[null]]`, an empty run (`[[["",""]]]`), a row of 500 columns, 201 rows, text holding a newline or an ESC | 2 | 2 | 3 | 12 | 2, 1 (a check for each, new branches) | two faults: a screen file edited by hand, and the client's `TestSiteScreens`, which fails on any hand edit of the six files in CI, not run |
| A quoted file or a pin file missing (renamed, deleted, a name mistyped in `data-pins`): besides the error naming the missing file, `TestPins` says the block's pins are named by no block, or each line of the block is in none of its pins | 2 | 5 | 1 | 10 | 1, 2 | the first message names the missing file |
| `TestPins` reads `page.html` as written, not the page as served: a template action inside a quoted block is compared as `{{…}}` | 2 | 5 | 1 | 10 | 1, 2 | it fails, naming the line; no quoted block holds an action, and the error lines are `page.html`'s own |
| An `own` span with another tag inside it, or another attribute before its class, is not taken out: its words are looked for in the pins | 2 | 5 | 1 | 10 | 2, 2 | it fails, naming the line and the words; the page's `own` spans hold only text |
| `-update` copies a passage that then passes, though it is not the one the page quoted: when the passage gained or lost a line and the line after it, or the one before its last, is the pin's last line (true of none of today's pins), or when the pin's first and last lines frame other lines elsewhere in the file while the quoted place changed; and the page's lines are held by another line of a pin too | 3 | 2 | 3 | 18 | 2, 2 (new branches) | two faults; the run fails naming each pin it copied, and the pin's diff shows what was copied |
| An emptied pin file fails with "holds the passage … more than once … widen the pin", beside the right errors for each line of its block | 2 | 5 | 1 | 10 | 1, 2 | it ends red, and the lines' errors name the block and the pins |
| `TestPageAsksNoOtherOrigin` does not see an inline handler (`onclick=`), a `<video src="https://…">`, or `tabs.js` setting a `style` attribute | 2 | 5 | 1 | 10 | 2, 1 (new checks, not tighter ones) | the CSP refuses each, and the browser's console names the directive: red and named without the test |
