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
- `nav.js`: the script that folds the header's links under a Menu
  button where they no longer fit in one row (below 880px wide). It is
  loaded from inside the header, not deferred, so the page under the
  header is never drawn before the links fold. Without it the links
  wrap under the wordmark.
- `favicon.svg`, `favicon.ico`: its icon (The icon, below).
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
a hash of them all (`/a/<hash>/...`), as immutable; `/favicon.ico`
for a day (The icon, below).

Unmerged work is seen this way only: nothing deploys a branch.

## How it is deployed

Two copies, each a motel app on its own server, each deployed by a
workflow of this repository with no stored secret: the job mints an
OIDC token, and the server's `deploy_trust` block for the app says
which jobs it accepts.

| Copy | Deployed by | What | Version on the server |
|---|---|---|---|
| `motel.dev.smallhours.org` | `.github/workflows/site-dev.yml`, on each push to `main` that changes `site/`, the workflow, the scripts below, the Makefile or the dev image's Go (`docker-compose.yml`), when a person merges it (Dependabot's auto-merges push with the workflow token, which starts no workflow); and by **Run workflow** on `main` | `main`, unstamped, with `SITE_NOINDEX=1` | the commit's first 12 characters |
| `motel.smallhours.org` | the `site` job of `.github/workflows/release.yml`, after the release is published, for a stable tag that is the newest published release | the tag, stamped | the tag, `vN.N.N` |

Both run `.github/scripts/site-deploy.sh`, which builds with `make
site-tarball` and pushes the tarball in the deploy request with the
examples' own `examples/node/scripts/deploy.sh`. No GitHub release is
made (a box's install script reads `releases/latest`), and the server
fetches nothing. The binary is cross-compiled, so the runner's
architecture does not matter: the server's is a repository variable,
arm64 unless it says otherwise.

The tarball holds the binary alone, `site`, and is the same bytes at
every build of one commit and tag (`.github/scripts/site-tarball.sh`
says how, and builds twice to check it). That is what lets a re-run
through: a server keeps a version's bytes for good, refuses other
bytes under it (422), and takes the same bytes again as a relaunch of
the running version.

A fix to the real site's page alone ships as a patch release: no other
workflow here deploys it, and there is no deploy key on anyone's
machine. Who else could is in "The real server" below.

### No index for the dev copy

With `SITE_NOINDEX=1` in its environment the binary sends
`X-Robots-Tag: noindex` on every answer, and logs at start that it is
not to be indexed. Unset or empty, nothing changes. Any other value
stops it at start, so a deploy fails rather than run with a typo. There
is no `robots.txt` that disallows: a crawler kept out by one never
reads the header, and may still list the URLs it was kept from. What
the server answers itself, while the app is down, carries no header of
the binary's: the dev site block below adds it to that answer.

### When a deploy job fails

The job's log says why; `deploy.sh` puts the server's answer in an
error annotation and the job summary.

| What failed | What to do |
|---|---|
| The dev job, any reason | Fix it on `main`; the next push that deploys, or **Run workflow** on `main`, sends main's head (a `422` if the server holds that version without running it: below). **Re-run failed jobs** sends that run's commit again: re-run only the newest run, since an older one's commit, if the server does not hold it, goes live over a newer page |
| The release's `site` job | **Re-run failed jobs** on the release's run redoes only this job: the release stays published, a rebuild of the tag is the same bytes, and a deploy that failed left nothing on the server, so the tag is taken again (unless its answer said the release was `left on disk`: the `422` below). If the page itself is broken, the fix is a patch release |
| "the box refused the token, or no motel box answers at this URL" (a `404 page not found`): the server refused the token | `deploy.sh` prints the claims this run's token carried; compare them with the app's `deploy_trust` block below. A run from a branch other than `main`, or a tag outside the `site` environment, is refused by design |
| `422`, built for another architecture | Set the repository variable named below (`SITE_ARCH_DEV` or `SITE_ARCH`) to the server's, `amd64` or `arm64`, and **Re-run failed jobs** (on a release's run, never all jobs: its release job would fail at the existing release). `deploy.sh`'s line about `MOTEL_RUNS_ON` and "Re-run all jobs" is the examples' and does not apply here |
| `422`, version already exists | The server holds that version on its disk and is not running it: an older dev run re-run after a newer deploy (main's head is then such a version too), a release whose instance died or was rolled back on the server, or a failed deploy whose answer said `left on disk`. The server relaunches a version only while that version runs, and nothing here asks it for a rollback, so only a new version deploys: for dev, a new commit on `main` that touches the paths above; for the real site, a patch release |
| `422`, version is already running from a different artifact | The build was not reproducible, which `site-tarball.sh` checks for. Deploy a new commit or tag |
| `409` | Another deploy of the app is running; re-run when it ends |

### What only a run on GitHub shows

The scripts are tested with fakes, and a tarball they built was pushed
by `deploy.sh` to a moteld in the e2e box image and served `/` and
`/health` through it. Not tested before the first real runs:

- The claims of each token: on a push to `main`, `ref` and
  `workflow_ref` as the dev block pins them; on a tag, `ref_type tag`
  and `environment site`. On a refusal `deploy.sh` prints `ref` and
  `workflow_ref`, not the other two.
- That GitHub admits only `v*` tags to the `site` environment.
- The list of published releases the release path reads, with the
  job's token. The script's `gh api` call and filter were run against
  this repository with a person's login (2026-12-04): stable tags
  only.

## Set up by hand

Nothing here sets up a server or GitHub; these are the lines to paste.
The names below are the ones the workflows and the binary read.

### The dev server

In the `liveswap { … }` block of its Caddyfile (its box repository's
`<deploy host>/Caddyfile`), keeping that block's `artifact_allowlist`
as it is (a push needs no entry, but the directive is required):

```caddyfile
app motel {
	command ./site
	# This copy is not for search engines.
	env SITE_NOINDEX 1
	# Optional caps; measured 2026-12-04 under moteld: 7.7 MB peak
	# after 200 requests, 8 tasks.
	memory_max 64MB
	tasks_max 64
	cpu_quota 50%
	# Only site-dev.yml on main, in this repository.
	deploy_trust github {
		audience deploy.dev.smallhours.org
		claim repository smallhoursorg/motel
		claim ref refs/heads/main
		claim workflow_ref smallhoursorg/motel/.github/workflows/site-dev.yml@refs/heads/main
	}
}
```

and a site block of its own:

```caddyfile
motel.dev.smallhours.org {
	reverse_proxy {
		dynamic liveswap motel
	}
	handle_errors 502 503 {
		# The app's own answers carry it already (SITE_NOINDEX).
		header X-Robots-Tag noindex
		respond "motel.dev.smallhours.org is not running: nothing has been deployed yet, or it is down and being restarted." {http.error.status_code}
	}
}
```

Then, in this repository's settings (Settings → Secrets and variables
→ Actions → Variables):

- `SITE_DEPLOY_URL_DEV` = `https://deploy.dev.smallhours.org/motel`. The
  token's audience is this URL's host, which must be the block's
  `audience`; the app is its last path segment.
- `SITE_ARCH_DEV`, only if the server is not arm64: `amd64`.

Until `SITE_DEPLOY_URL_DEV` is set the workflow's job is skipped.
Once it is, **Run workflow** on `main` deploys the first copy.

### The real server

Before its variable is set, make the environment, or a job naming it
would create it with no rule: Settings → Environments → New
environment `site`; under "Deployment branches and tags", "Selected
branches and tags", add a tag rule `v*`, and no branch rule. A
reviewer can be required there too, if releases should wait for one.

In the server's `liveswap { … }` block:

```caddyfile
app motel {
	command ./site
	memory_max 64MB
	tasks_max 64
	cpu_quota 50%
	# Any job that names the `site` environment, in a run of this
	# repository on a tag that the environment admits (v*): see below.
	deploy_trust github {
		audience <the server's deploy host>
		claim repository smallhoursorg/motel
		claim ref_type tag
		claim environment site
	}
}
```

and a site block of its own:

```caddyfile
motel.smallhours.org {
	reverse_proxy {
		dynamic liveswap motel
	}
	handle_errors 502 503 {
		respond "motel.smallhours.org is not running: nothing has been deployed yet, or it is down and being restarted." {http.error.status_code}
	}
}
```

No `ref` or `workflow_ref` can be pinned: both name the tag, so each
release's differ. With `environment` pinned, moteld logs at each load
(info, not a warning) that the block binds a branch only as far as the
environment restricts it: that restriction is the `v*` rule, on
GitHub, which the server cannot read.

What the block admits: a token from any job, in any workflow file,
that names `environment: site`, in a run on a tag the environment
admits. A tag runs the workflows as they are at the commit it points
to, which need be on no branch, so whoever can push a `v*` tag can
point one at a commit with a workflow of their own and deploy any
bytes under any version; **Run workflow** at such a tag gets the same
token. The server checks neither CI nor the `site` job's `needs`, and
the `v*` rule limits a tag's name, not who pushes it or where it
points. So who may deploy the real site is who may push a `v*` tag,
which is also who may publish a release. The dev block asks for more:
a commit on `main`, which reaches it only through the branch's rules.

Optional, to narrow that:

- A tag ruleset (Settings → Rules → Rulesets → New tag ruleset) on
  `refs/tags/v*` that restricts creation, update and deletion, with
  only the people who release allowed past it. It narrows who can
  push a release tag, which this repository's rules do not yet.
- A required reviewer on the `site` environment, so each deploy of the
  real site, from any job that names it, waits for a person to approve
  it in the run.

Then the repository variables:

- `SITE_DEPLOY_URL` = `https://<the server's deploy host>/motel`. A
  repository variable, not the environment's: the job's `if` reads it
  before the job enters the environment.
- `SITE_ARCH`, only if the server is not arm64: `amd64`.

The first deploy is the next stable release tagged after
`SITE_DEPLOY_URL` is set; a release's run made before then skipped
the job, and re-running that whole run would fail at its existing
release.

If both copies were ever on one server, they would be two app blocks
there, under two names (`motel` and `motel-dev`, say), each with its
own `deploy_trust` block as above and the same `audience`, and the two
variables would name the same deploy host with the two app names.

## The screens

`TestSiteScreens` in `client/internal/tui` draws the six screens from
the client's demo fixtures, as `motel --demo` draws them, at the
tests' fixed clock and 80x25 (a row more than 80x24, for the tab
row), and compares each, with its styles, to
`screens/<name>.json`. A change to what the TUI draws on them fails
that test. If the change is meant, write the screens again:

```sh
docker compose run --rm dev \
  go test ./client/internal/tui -run TestSiteScreens -update
```

## The icon

`favicon.svg` is the icon the page links, among its files: the
wordmark's "m", drawn as strokes in the page's amber (`--accent`) on
its ground (`--ground`), on a grid of 32 units, so that its stems
fall on whole pixels at 16 and 32 px. `favicon.ico` is the same icon,
one 32 px PNG in an ICO, at `/favicon.ico`: the page links it for the
browsers that cannot draw an SVG icon, and it answers the clients that
ask for that path without reading the page. Its URL cannot carry a
hash, so it is cached for a day, not for good: a changed icon reaches
everyone within a day, and after a day a browser that kept the icon
asks with its `ETag` and is told it has not changed.

A change to the SVG means making the ICO again. Draw the SVG at 32 by
32 px on a transparent ground, with Chromium or Chrome headless for
one (on a Mac, the binary inside `Google Chrome.app`):

```sh
chromium --headless --hide-scrollbars --default-background-color=00000000 \
  --force-color-profile=srgb --force-device-scale-factor=1 \
  --window-size=32,32 --screenshot=/tmp/f32.png "file://$PWD/site/favicon.svg"
```

then put the PNG in an ICO, from the repository root:

```sh
python3 -c 'import struct,sys; p=open(sys.argv[1],"rb").read(); sys.stdout.buffer.write(struct.pack("<HHHBBBBHHII",0,1,1,32,32,0,0,1,32,len(p),22)+p)' /tmp/f32.png > site/favicon.ico
```

`TestFavicon` fails while the ICO is not one 32 px PNG, or does not
draw in each colour the SVG names; and on any change to the SVG or the
ICO, until `iconMade` in `site_test.go` is set to the two files'
SHA-256, which its message gives.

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
| The header's nine links are in the page, with the words site.css's header widths were measured with; only the class `nav.js` adds hides them, so without the script every link shows | `TestHeaderLinks`. What only a browser shows (one row or the Menu button at each width, the keyboard, no sideways scroll) is looked at by hand |
| A bad template or screen stops the binary at start | `TestBuildRefuses` |
| Headers, methods, paths, and stopping on SIGTERM | `TestPage`, `TestAssets`, `TestHealthAndMethods`, `TestServesOnSocketAndStops` |
| The page links its icon; `/favicon.ico` and the SVG answer with their type, bytes and headers; the ICO is one 32 px PNG in the SVG's colours | `TestFavicon` |
| The binary reads `SITE_NOINDEX`: `1` puts `X-Robots-Tag: noindex` on every answer of the binary's; unset, none; another value stops it before it listens | `TestAssembleReadsNoIndex`, `TestNoIndex` |
| The tarball: the binary alone, fixed owner, mode and time, no gzip name or time, the release stamped only when given and only as a tag; the same bytes whatever the umask and file times; two builds that differ write nothing | `.github/scripts/site_deploy_test.py` (`make site-deploy-check`, in CI's usage-check job), with a fake `go`; and every real build, which builds twice and compares |
| The deploy: the commit's 12 characters for dev, the tag for a release; a prerelease, or a tag older than a published release, deploys nothing; a failure before the push sends nothing | `.github/scripts/site_deploy_test.py`, with fakes of `make`, `gh` and `deploy.sh` |

## Owed

Fixes owed, scored by the triage skill (severity, occurrence,
detection, their product; the fix's size and risk), and where each
will land.

| What | S | O | D | S×O×D | Size, risk | Lands in |
|---|---|---|---|---|---|---|
| The screens show the demo box at release 0.7.0, an app named `hostile`, and ages of `0s`, beside a page of a later release: the client's demo fixtures and the tests' clock, which `--demo` draws too | 2 | 5 | 5 | 50 | 1, 2 | a client pull request that moves the demo fixtures (`client/internal/tui/demo`), then `TestSiteScreens -update` |
| The install block fetches the latest release, while a stamped page names and links its own: between a release's publication and the `site` job's deploy of its page (minutes; until a re-run, when that job fails), the two differ | 3 | 5 | 5 | 75 | 2, 2 | a page change: a stamped page's install block fetches its own tag. The deploy on each newest stable release (`release.yml`'s `site` job) narrows the window to that job's length, and cannot close it |
| Where the page is narrower than 324px (a 320px phone; a 340px window with a 17px scrollbar) it scrolls sideways by up to 4px: the Questions grid's columns are at least 300px (`.questions`, `minmax(300px, 1fr)`), and start 24px in | 2 | 5 | 3 | 30 | 1, 2 | a page change to that section's style (`minmax(min(300px, 100%), 1fr)`, looked at in a browser); the header's change left the sections alone |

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
| `TestPins` takes a page line that is any run of whole words of one line of its pins, so the page may show less than its source line and nothing fails: the start dropped (an `echo`, a prompt), the end dropped (a flag), or words in the middle dropped by splitting the line in two ("Words the page drops", above) | 3 | 3 | 5 | 45 | 3, 2 (the old matcher's rules for what may be dropped: a comment or a closing quote at a line's end, and lines that go on) | accepted over the bar, by the owner's decision of 2026-12-05, merging #705 with it listed as theirs: a page edit is read in its own diff, and what the check is for is the sources drifting under a page nobody is looking at; the fix is the heuristics the pins replaced |
| `TestFavicon` reads the SVG's colours only when written `#RRGGBB` in capitals: an SVG whose colours are all written otherwise fails with "names no colour as #RRGGBB" though its ICO is right | 2 | 5 | 1 | 10 | 1, 2 (no test of the test's pattern) | red and named; a colour written otherwise beside one that is not goes unread, but any change to the SVG fails on `iconMade` |
| `TestPageAsksNoOtherOrigin` does not see an inline handler (`onclick=`), a `<video src="https://…">`, or `tabs.js` or `nav.js` setting a `style` attribute | 2 | 5 | 1 | 10 | 2, 1 (new checks, not tighter ones) | the CSP refuses each, and the browser's console names the directive: red and named without the test |
| A Ctrl-, Cmd- or Shift-click on a link in the open menu, to open it in another tab or window, closes the menu as a plain click does, and a link it focused is hidden with it | 2 | 5 | 1 | 10 | 1, 2 (the modifiers checked in `nav.js`) | the menu closing is in plain sight, and the Menu button opens it again; the link opened where it was asked to |
| `nav.js` is loaded undeferred, so the page under the header waits for it: if that one request stalls while the page's others come, nothing under the header is drawn until it arrives or fails | 2 | 3 | 3 | 18 | 2, 2 (deferred again, which brings back the jump on a slow link; or an inline script, which needs a hash in the CSP) | one rare fault, and the page ends whole when the request ends either way (without the script the links wrap); `site.css`, which the page waits for too, is asked for at the same time from the same origin |
| A change to the header's faces or their sizes moves the width its row needs, and nothing fails: where site.css's two widths are then wrong, the links wrap to a second row, or fold under Menu where they would have fit | 2 | 2 | 3 | 12 | 3, 2 (measure the row in the script, at load, on resize and when the fonts arrive, in place of the two widths) | two faults: a change to the header's look, and no one measuring again, as site.css's comment beside the widths asks; a change to the links' words fails `TestHeaderLinks`, which says so |
| A **Run workflow** of `site-dev.yml` from a branch, while a run from `main` waits on the one deploying, takes that run's place in the workflow's concurrency group and is then skipped by the job's `main` check: the waiting deploy is cancelled, and the dev copy stays one push behind | 3 | 2 | 3 | 18 | 1, 2 (the group moved into the job, or keyed on the ref; no test runs a workflow) | two events at once, on the dev copy only; the cancelled run shows in Actions, and the next push to the site, or **Run workflow** on `main`, puts it right |
| Three release tags within one `site` job's run, the third for an older line: the older tag's job replaces the newest one's waiting job in the `site` concurrency group (one runs, one waits), then leaves the site alone as older than a published release, so the real site stays one release behind | 3 | 2 | 3 | 18 | 2, 2 (the group keyed on the tag, which lets two deploys race into a 409; or deploy the newest published tag whatever tag ran) | each job runs only after the whole CI of its tag, so three tags inside one deploy's minutes take a backport released beside two others; the cancelled job shows in the newest release's run, and re-running it deploys that release |
| A stable tag that is not `vN.N.N` (`v1.0`, or one with a `+build` suffix) passes the prerelease and newest checks and fails the `site` job at `make site-tarball`, which refuses to stamp it | 2 | 5 | 1 | 10 | 2, 2 (a skip for such a tag, a new branch) | red and named ("not a release tag (vN.N.N)"): the page can name no other kind of release, and red says so |
| On a `422` for another architecture, the job log's line (from `examples/node/scripts/deploy.sh`) says to set `MOTEL_RUNS_ON` and "Re-run all jobs": the site's variable is `SITE_ARCH` or `SITE_ARCH_DEV`, and on a release's run "Re-run all jobs" fails at the existing release | 2 | 5 | 3 | 30 | 1, 2 in this repository; the line is in the examples' script, which users copy | over the bar, accepted on the owner's rule that a finding needing the administrator's own mistake (a wrong architecture variable) leans accept, and because the fix would be in the example apps' script; "When a deploy job fails" gives the right remedy |
