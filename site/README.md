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
- `page.go`: assembles the page at start and serves it. `term.go`
  draws a screen's data as
  HTML: braille (the TUI's plots) as SVG dots, since no web font
  carries it, and any other character outside ASCII in a box one cell
  wide.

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

## What guards what

| Part | Test |
|---|---|
| The screens are the client's | `TestSiteScreens` (client) |
| Code quoted on the page still says what its file says | `TestExcerpts`: each block with a `data-source` is looked for, line by line and in order, in that file; a blank line, or an empty `<span class="cut"></span>` at a line's end, marks where the page leaves source lines out |
| Links into the repository follow `main`, or the stamped release's tag, and name files that exist | `TestRepoLinks` |
| No release is written in `site/`; a stamped page names its own, and a stamp that is no release tag is refused | `TestNoReleaseWritten`, `TestStampRefused` |
| The page loads nothing from another origin, and holds no inline script or style | `TestPageAsksNoOtherOrigin` |
| A bad template or screen stops the binary at start | `TestBuildRefuses` |
| Headers, methods, paths, and stopping on SIGTERM | `TestPage`, `TestAssets`, `TestHealthAndMethods`, `TestServesOnSocketAndStops` |

`TestExcerpts` lets these through on purpose, and they are for the
owner to confirm:

- a quoted source line commented out (`# apt-get update ...`): what
  comes before a quoted line on its source line is left out, so that
  a prompt, a log line's prefix or the `#` of a commented example
  need not be quoted;
- words put before a quoted line, for the same reason;
- a line added in the source where the page has a blank line, which
  marks a jump in the source;
- a line added before the first quoted line of a block;
- a line the page makes up and marks `own`, which is not looked for.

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
| `TestPageAsksNoOtherOrigin` does not see an inline handler (`onclick=`), a `<video src="https://…">`, or `tabs.js` setting a `style` attribute | 2 | 5 | 1 | 10 | 2, 1 (new checks, not tighter ones) | the CSP refuses each, and the browser's console names the directive: red and named without the test |
