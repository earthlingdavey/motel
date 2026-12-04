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
- `page.go`: assembles the page at start and serves it; `release`
  there is the motel release the page installs and every link into
  the repository is pinned to. `term.go` draws a screen's data as
  HTML: braille (the TUI's plots) as SVG dots, since no web font
  carries it, and any other character outside ASCII in a box one cell
  wide.

The finished page is not checked in. The binary builds it once at
start, from `page.html` and `screens/`, and exits before it listens if
either is bad.

## Run it

With Go, from the repository root, `go run ./site` and open
http://127.0.0.1:8000. Without it, build a binary for your machine in
the dev container (`dist/` is ignored by git) and run that:

```sh
docker compose run --rm -e CGO_ENABLED=0 -e GOOS=darwin dev go build -o dist/site ./site   # GOOS=linux on Linux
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
docker compose run --rm dev go test ./client/internal/tui -run TestSiteScreens -update
```

## What guards what

| Part | Test |
|---|---|
| The screens are the client's | `TestSiteScreens` (client) |
| Code quoted on the page still says what its file says | `TestExcerpts`: each block with a `data-source` is looked for, line by line and in order, in that file; a blank line, or an empty `<span class="cut"></span>` at a line's end, marks where the page leaves source lines out |
| Links into the repository are pinned to the release and name files that exist | `TestRepoLinks` |
| The release is written once | `TestReleaseSaidOnce` |
| The page loads nothing from another origin, and holds no inline script or style | `TestPageAsksNoOtherOrigin` |
| A bad template or screen stops the binary at start | `TestBuildRefuses` |
| Headers, methods, paths, and stopping on SIGTERM | `TestPage`, `TestAssets`, `TestHealthAndMethods`, `TestServesOnSocketAndStops` |

When a release is out, `release` in `page.go` is moved by hand: no
file in the repository records the latest release. The two blocks of
"Check in in four steps" with no `data-source` (the signer, and the
app's first deploy) follow that release's tutorial, which no test can
read, so they are read again against it then.
