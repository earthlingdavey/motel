# motel

`motel`, the laptop client: reads a box over HTTPS, and writes the start
of a box repository or of an app. **Experimental**: every
command, flag, output and exit code may change until a release's notes
say otherwise. The human output is never a contract; `--json` prints the
box's own answer to a read (for `deploys <app>`, the status's `deploys`
array alone, `[]` when it has none; for `logs <app> --follow`, each line
of the app's as the box sent it, one JSON object a line): the same JSON
value, and byte for byte unless the body holds something a terminal acts
on (a line of `logs --follow` loses the white space between its tokens). A server's
encoder writes a C1 control, DEL, a bidi control and the line and
paragraph separators raw in a string: each is printed as JSON's own `\u`
escape, a byte that is not UTF-8 as `\ufffd` (what a JSON reader makes
of it), and a carriage return between values is dropped. `jq` reads the
same value, and a terminal does nothing. `version --json` and
`key --json` print the client's own object.

On a failure, stdout is the box's own body, made safe the same way, on
exit 1 or 6 (but `template`'s exit 1, below, prints the client's own object), on exit 5 when the 403's body was JSON, and on exit 9 (the
last status `status --follow` read). On any other
failure (exit 2, 3, 4 or 8, or a 5 whose body was not JSON) it is
`{"error":"…"}` holding the client's own sentence, the one stderr's
last line prints after `motel: `. For exit 1, 2, 3, 4, 6, 8 and 9, the
exit code says which of the two stdout is. For a 5, go by the object:
the client's own has `error` alone, the sentence on stderr; the box's
access check writes `needs` and `scope` beside its `error` (a plainer
403 of the box's is `{"error":"forbidden"}`). An interrupted command
(130) prints nothing on stdout, and nor does a failure of `logs
--follow --json` once the command runs: its stdout holds the app's
lines alone (a refusal by the command line's parser, before the command
runs, still prints its object: the accepted row below).

```text
motel version                       the client's release and protocol
motel key [--key <path>] [--name <you@example.com>]
                                    the key it signs with, and the person line to send the operator
motel whoami                        who the box takes your key to be, and its roles from here
motel apps                          the apps your key may view, one a line
motel status <app> [--range 1h|24h] an app's status
motel status <app> --follow         the deploy in flight, read until it ends; exits by its outcome
motel deploys <app>                 its deploys, newest first
motel deploys <app> <version>       one deploy's whole record
motel logs <app> [--lines 50|200|1000]
                                    an app's own lines, the newest, as the box's journal holds them
motel logs <app> --follow           then the lines after them, read every 2 s until ctrl-c
motel box status                    the commit the box runs, its Caddyfile's digest, its key for secrets,
                                    and whether that Caddyfile is the one that commit installed
motel box metrics [--range 1h|24h|7d|14d]
                                    the box's numbers over time, for a viewer of the box: every app's
                                    memory and cpu, moteld's own, requests, 5xx share, disk free
motel backup status                 what the box says of its backups, for a viewer of the box: the box's own claim
motel monitor alerts --app <app>    an app's alerts, as the box's Alertmanager holds them
motel monitor alerts                what the box's Alertmanager holds, for a viewer of the box: every alert, and the silences
motel monitor rules --app <app>     the rules that apply to an app, and how close each is, with its numbers alone
motel monitor rules                 every rule the box alerts on, and how close each is, for a viewer of the box
motel metrics <app> [--range 1h|24h|7d|14d]
                                    an app's numbers over time: memory, cpu, requests, 5xx share, p95
motel signer add [--key <path.pub>] [--principal <name>]
                                    in a box repository: your key into every box's signers, and
                                    this checkout's commits signed with it
motel template box <dir>            the start of a box repository into <dir>: examples/box of this release
motel template node <dir>           the start of a Node app into <dir>: examples/node of this release
motel                               on a terminal, screens over the same reads (below)
```

Later than v0.8.0, and not in a client built from v0.8.0's source:
`status --follow` and following a deploy on an app's screen, which
follow a box at v0.8.0 too; `box status`'s word that the Caddyfile is
not the one its commit installed, which a box at v0.8.0 never sends,
so nothing is said either way; and `backup status`, `monitor alerts`,
`monitor rules`, `metrics` and `logs`, with the box screen's backups line and
the screens' `:backups`, `:alerts`, `:rules` and `:metrics` (`g` on an
app's screen), whose reads a box has on each release after v0.8.0
only; and later still, `box metrics` and the box's metrics
screen (`g` on the box screen, `:metrics`), whose read only a box with
`GET /_motel/series` has. A later client asking a box at v0.8.0 for one of those reads is
answered `404`: the command exits 6, and the screen says the box
answered 404.

Each command but `signer add` takes `--json`; `motel` alone, the screens, does not. `whoami`, `apps`, `backup status`, `monitor alerts`, `monitor rules`, `metrics`, `box metrics` and `logs` are asked with your own key
only: with `MOTEL_TOKEN` set, name the key with `--key` (else exit 2,
nothing sent). `<app>` is a name, or the app's URL
(`https://deploy.example.com/blog`, as `MOTEL_URL` holds it), which names
the box too.

`status` says the app's state first (`running`, `throttled`, `stopped`,
`backoff`, `not deployed`) and the version that serves, and while a
deploy is in flight a `deploying` line under it: the version in flight,
its phase once it has one, when the deploy started and by whom
(`deploying    4c2d9e7b1a05 soaking, started 2026-11-19 14:12 UTC  by …`);
its versions line marks the first version with that state when it is
the one serving (`7c1e55d0a913 (running)`).

`status --follow` prints the status, and with a deploy in flight reads
it again every 5 s until the box no longer shows that deploy (the same
version, taken at the same time), printing each phase once as the box
lists it, with the time the box says it began (`14:12:03 UTC  soaking`):
the box lists every phase so far, so none is missed between two reads,
and the last ones come from the outcome's own list. Then it prints the
outcome's record, as `deploys <app> <version>` does (a failure's error,
exit, probe and log tail among it), and what serves (`now     7c1e55d0a913
(running)`), and exits 0 when the deploy succeeded, 9 when it failed,
and 3 when the box's last deploy is not that deploy's: of its version, and
beginning with the phases it was seen in, each begun at the time the
box gave (a push whose upload was never staged leaves none; so does
another deploy that ended after it before the read). With no deploy in
flight it prints the status and says so on stderr, exit 0; a box older
than v0.8.0 in a deploy's phase, which names no deploy in flight,
exits 3. A read that fails ends it, with that read's exit and its
sentence saying the deploy may still run. ctrl-c stops following, not
the deploy, exit 130. With `--json` it prints only the last status
read, the box's own answer, on exit 0 and 9, and on exit 3 the
client's `{"error":"…"}`, as every exit 3 does.

`backup status` prints the box's verdict on its backups first, as the
box's (`<host> says its backups are not healthy (at … UTC)`), then a
row an app (its last run's result, its last complete backup, a restore
proven), the box's own lines, each after its level (`info`, `warning`,
`problem`) and capped, and last that it is the box's own claim, only
as honest as the box: `docs/backups.md` sends the operator to look
from a machine of their own with restic. Its exit is the box's
verdict, as `motel-backup status`'s is: 0 healthy, 1 not (stdout the
box's body under `--json`), 3 could not tell (`could_not_tell`, quoted
in the client's sentence: on a box without backups, `backups are not
set up`).

`monitor alerts --app <app>` reads `GET /_motel/apps/<app>/alerts`, for
a viewer of the app or of the box: the alerts the box's Alertmanager
holds about the app, newest first, each on an `alert` line (its name,
severity, when it began, its state, and when the last silence that holds
it ends or that a deploy of the app holds it) with its summary, the
box's free text, on a `summary` line under it. Not the box's own alerts,
and not the silences. The box asks Alertmanager at most every 5 s, so
an answer can be that old. It exits 0 when it read them, alerts or none,
and when the box has no monitor (nothing is raised there); 3 when the
box could not read what its Alertmanager holds (`"monitor":"unanswered"`;
the box's journal says why) or names
its monitor in a word the client does not know: `--json` then prints
the client's own sentence. It is asked with your own key only, as
`whoami` is. An alert's name is held to `^[A-Za-z_][A-Za-z0-9_:.-]{0,63}$` (an app's
screen shows one outside motel's own shape, `^[A-Za-z][A-Za-z0-9_]{0,63}$`,
as the box's text)
and its severity, its state and the monitor to `^[a-z][a-z0-9_]{0,31}$`; a
severity or a state the client does not know is shown as the box's
word, not refused.

`monitor alerts` without `--app` reads `GET /_motel/alerts`, for a viewer
of the box, and says how many alerts and silences the box's
Alertmanager holds, then each alert: its severity, what holds it (a
silence, until when; the deploy mute, while a deploy of its app runs)
or that it fires, and since when, in the client's words, then the box's
words on labelled lines of their own (its name, the app its `app` label
names, its instance and its summary), each capped; then each silence
that is active or waits to start: its state and times, its matchers
(each label's name, `=`, `!=`, `=~` or `!~`, the value quoted), who
made it, its comment and its id. An expired silence is not listed, nor
the heartbeat, the test alert or the deploy mute itself, nor the two
alerts about a person's key, which go to the operator's channels alone. Silences are
added and expired as root on the box (`moteld monitor silence`,
docs/monitor.md). It exits 0 when the box answered, whatever fires or
is silenced; on a box whose monitor block sends nothing to anyone, or
that has none, it says the box raises no alerts, exit 0; when the box could not read what its Alertmanager
holds (`"monitor":"unanswered"`), or the box names a monitor word this
client does not know, 3; a monitor that is not a lowercase word is not
moteld's answer, 3. A silence's state the client does not know is said
as not known, the box's word quoted, and an operator it does not know
as `?`. The box sends at most 500 alerts, the newest, and 200 silences,
the active ones first and then the soonest to start, and says when it
held more: the first line then says so. That holds up to 4 MiB of what
Alertmanager holds, the most the box reads of it (5,500 to 7,500 alerts
with no details, as motel's own events are; about 1,300 to 1,400 from
`moteld monitor send` with its 2 KiB of details): past it the box reads none, and says
`"monitor":"unanswered"` (docs/monitor.md, "More alerts than motel
reads").

`monitor rules` reads `GET /_motel/rules`, for a viewer of the box, the
remote twin of `moteld monitor rules` without the store's socket and
queries, which are the box's alone; `--app
<app>` reads `GET /_motel/apps/<app>/rules`, for a viewer of the app or
of the box: the rules that apply to it (every app's, and its own `rule`
lines) with its numbers alone, never the box's own checks. The first
line says the box's word for its store (`on`; `off` with no `metrics`
line, or with no monitor that raises anything), and the file vmalert
reads when it is not the config's. Then each rule: a head in the
client's words (its mark, which repeats only a state or a level the box
said: `✖` firing and critical, `▲` firing and a warning, or pending,
`?` a state or a severity the client does not know; its severity, its
kind, its scope: every app, an app, the apps a pinned alert names, or
the box), then on labelled lines under it its name (`rule`, the box's
words), what it fires on (`fires`, the client's words: the op, the
threshold in the rule's unit, `for`), and the box's words (`severity`,
one not motel's; `guard`, each guard's op, value and meaning; `now`,
each number: what it is of, an app or a
filesystem, the number with its age, and for a store rule its state,
`inactive`, `pending` or `firing`, and since when). A share is said as
a percentage, seconds as a duration, bytes in binary units, a unit the
client does not know quoted beside the number; a kind, an op or a
scope it does not know as not known or `?`. The box reads the store's
numbers at most every 30 s for everyone, as vmalert compared them, so a
store rule's number is a minute old or more. It exits 0 when it read
them, with the store `on` or `off`; 3 when the box's store did not
answer it (`"store":"unanswered"`), or the box names its store in a
word the client does not know: the sentence says that the readings of
motel's own checks, which do not need the store, are not printed (the
screens show any: `:rules`, or `:rules <app>` on `--app`), and `--json`
prints that sentence; a store that is not a lowercase word, an app that is not of
the app grammar, and on `--app` a rule or a number of another app, are
not moteld's answer, 3. It is asked with your own key only, as
`whoami` is.

`metrics <app> [--range 1h|24h|7d|14d]` reads `GET
/_motel/apps/<app>/series`, for a viewer of the app or of the box: the
app's numbers over the window (the box's default, the hour, when none is
named), a point a step (a minute over the hour, 5 minutes over the day,
30 over 7 days, an hour over 14), the newest of the last whole step. It
prints the box's window, step and end, then a line a panel it knows
(`memory`, `cpu`, `requests`, `5xx share`, `p95`): its lowest, highest
and newest value, each with its time (the lowest and highest written
alike until they differ, the newest no coarser), and how many of the window's steps have a
point (a rate under 0.001/s written an hour's, `1.0/h`); for the 5xx
share and the p95, beside a requests panel, how
many had requests (a rate above 0), since a step with none has no
point of theirs, and how many have a point when the two differ.
Every word and number is the client's own, written from the box's
numbers. A panel it does not know is named as the box's,
a word of its grammar, and not drawn; the request panels' absence says
the box counts them only for an app behind `observe`. `--json` prints
the points. It exits 0 when it read them, and when the box keeps no
numbers (`"store":"off"`: no metrics line); 3 when the box could not
ask its store (`"store":"unanswered"`) or names it in a word the client
does not know, `--json` then printing the client's own sentence. An
answer is held to its grammars before anything of it is used: the
store's word and each panel's name and unit to `^[a-z0-9][a-z0-9_]{0,31}$`
(the store's `^[a-z][a-z0-9_]{0,31}$`), the window to the client's set
and the one asked, a step and an end with the store's answer, each name
once, no more points than the window has steps, each inside the window,
oldest first, at a whole second; anything else is not moteld's answer,
exit 3. The box asks its store at most every 30 s for an app and window,
so an answer can be that old. The spec's command (motelctl spec row 18,
`motelctl metrics <app> --range <r>`).

`box metrics [--range 1h|24h|7d|14d]` reads `GET
/_motel/series`, for a viewer of the box: the box's own numbers over
the window, as the store holds them, printed as an app's are, a line a
panel it knows (`apps mem`, `apps cpu`, `moteld mem`, `moteld cpu`,
`requests`, `5xx share`, `disk free`): every app's memory, each app's
highest in the step added, and CPU, moteld's own memory and CPU, the
requests and 5xx share of every app behind `observe` together, and the
least free space of the filesystems motel measures. moteld's memory or
CPU, or the disk's free space, with no point in the window (the store
kept none) is said on its line: `no point in the window`; neither apps
panel, as `apps       no point in the window: no app ran, or the box
kept none`. Beside a panel it does not know, which may be one of these
under a newer box's name, none is said absent. The same exits,
holds and words for the store; a panel of an app's name in the box's
answer is one it does not know. A box older than the read answers 404,
exit 6, and a person who is not a viewer of the box is refused, 403,
exit 5, as for any read. `metrics` with no app is a usage error, exit
2: the box's are `box metrics`.

`logs <app> [--lines 50|200|1000]` reads `GET /_motel/apps/<app>/logs`,
for a person with a `logs` grant on the app or the box (docs/people.md,
"Reading an app's logs"): the app's newest lines, oldest first, 200
when `--lines` names no other count (`wire.LogsLines`). Each line is
printed as its time, UTC to the second, and its text, whole as the box
sent it (at most 4 KiB, cut by the box), made safe: a tab as spaces to
the next stop of 8, counted in the text's own columns from its start
(each character one column, an escape as its characters, not a
terminal's cells: a wide character before a tab puts what follows it a
cell past the stop, a combining or zero-width one a cell before; an
accepted row), and every other
control character and colour code the app wrote shown as an escape,
never passed to the terminal (`termtext.Tabbed`, through
`model.LogsLines`, which a screen of the lines uses too). The release is not on every line:
a divider before the first line, and wherever the release or the day
changes, names both (`-- 2026-11-20 UTC, release v42 --`; a line whose
unit the journal did not keep, `release not kept by the journal`). A
read sends at most the count or 64 KiB of lines: when lines older than
the first were left, a divider before them says so (stderr, with
`--json`), and that `logs` does not page back (`--lines 1000`
may reach further, when it was not the count asked and the count, not
the 64 KiB, stopped the read). An answer is held to its grammars: `kept` a word, each
release a version or empty, the cursor `wire.LogsCursor` (the box's own
grammar for it, one copy); anything else is not moteld's answer, exit
3. It exits 0 when it read, and when the box says the app keeps its
output on the box (`kept: off`: `deploy_log_lines 0`), which stderr
says, as it says when the journal holds no line of the app (with
`--json` too, after the box's answer); 3 when the
box names what it keeps in a word the client does not know. A box
running as many logs reads as it runs at once (four) answers `503` with
`Retry-After: 1`: one read is not asked again, exit 3. `--json` prints
the box's answer, its cursor among it: the box's position in its
journal, which the box asks a reader to keep in memory only.

`logs <app> --follow` reads the newest lines, then every 2 s
(`model.LogsEvery`) the lines after the last one read, by the cursor
the last answer gave, kept in memory and never written anywhere; a read
that stopped with lines left after the last one sent is followed by
the next at once. When its first read brings no line, stderr says the
journal holds none, and it waits for one. An answer with no cursor (no
line taken) keeps the one sent. When the box did not honour the cursor (`gap`: its line is no
longer in the journal), a divider says lines since may be missing, and
the lines are its newest; with no cursor beside the gap, the next read
is a tail, or every read would be one. A `429` that stands after the
client's own wait, with a `Retry-After` of at most a minute or none, and
a `503` whose JSON says why with a `Retry-After` of at most a minute (the
box's when its four read slots are taken, or while moteld starts, 1 s),
are waited out (the box's `Retry-After`, or 30 s for a `429` with none),
stderr saying so once in a run of them, with the read's own sentence and
the box's words quoted in it, and the follow goes on; any other read
that fails, a `429` asking for longer among them, ends it, with
that read's exit and its sentence saying following stopped. The box
saying the app keeps its output on the box ends it, exit 0. ctrl-c ends
it, 130. With `--json` stdout is the app's lines alone, each as the box
sent it, one JSON object a line, as each read brings them (the
cursor is not printed); what is not a line (a gap, older lines not
sent, an app that keeps its output on the box) is a sentence on stderr,
and a failure once it runs prints no object on stdout either: the exit
says it. A
follow is 0.5 reads a second, and each read that sends lines is an
`access: person read logs` line in the box's journal, naming the person
("The rate", below).

`signer add`, in a box repository (one made from `examples/box`), puts
your key on a `signer` line under the `# signers` marker of every box's
Caddyfile, and stages each Caddyfile that had no other edits; a box that
lists the key already is left as it is. It takes the keys a box takes,
`ssh-ed25519`, `sk-ssh-ed25519@openssh.com` and `ssh-rsa` (`--key`, the
`.pub`; default `~/.ssh/id_ed25519.pub`), and a principal of letters,
digits and `. _ @ + -` (`--principal`; default git's `user.email`).
Where a box has secrets, the repository's own `bin/secrets` adds the key
to its readers. Then the checkout's own git config signs every commit
with the key: `gpg.format ssh`, `user.signingkey` (the private key file
beside the `.pub`, by its full path, or the `.pub` itself when an agent
holds the key) and `commit.gpgsign true`. Nothing is sent. It writes
what the template's `bin/signer`, which it replaced, wrote. It exits 0
when done, 2 when it refused before writing anything, and 1 when
something failed after it began to write, saying what is written.

Accepted, for `signer add`:

| Residual | S | O | D | Score | Size of a fix | Outcome |
|---|---|---|---|---|---|---|
| Until the release after v0.8.1 is out, the docs on `main` tell a new operator to run `motel signer add`, which the v0.8.1 client does not have: it answers `unknown command "signer"` (exit 2), and the template on `main` has no `make signer` to fall back on | 2 | 5 | 1 | 10 | 1 (text), risk 2 | accepted: it lasts until the next release; refused and named, and "Getting it" says how to build the client from a clone |
| `bin/secrets`' stdout is printed when it exits and its stderr as it is written, so the two could reach the terminal out of order | 2 | 2 | 3 | 12 | 2 (a stdout writer in `local.Cmd`), risk 2 | accepted: `add-reader` checks every box's recipients file before it prints anything and writes to stderr only in that check, so today's script prints nothing out of order; it takes a change to the script and a failure in it |
| With `HOME` unset, the default key and a `~/` key are looked for under the working directory: a `.ssh/id_ed25519.pub` there is listed and signs, where `bin/signer` stopped at `HOME: parameter not set` | 3 | 2 | 3 | 18 | 2 (a refusal when the home directory is unknown), risk 1 | accepted: it takes `HOME` unset and a key file at that path in the repository; the run prints the key it signs with |
| `signer add --key` takes the `.pub` alone, and its default is `~/.ssh/id_ed25519.pub` alone, where every other command's `--key` also takes the private key beside a `.pub` and its default falls back to `id_ed25519_sk` and the agent's only key: a person who named the private key, or has only a hardware key, is refused | 2 | 5 | 1 | 10 | 2 (the other commands' key lookup), risk 2 | accepted: refused before anything is written, naming the `.pub` to give; the owner's call (2026-12-01) was the template script's rules |
| Adding a signer needs the client, which no release carries for an Intel Mac or a BSD, where the template's shell script ran | 2 | 5 | 1 | 10 | 1 (text), risk 2 | accepted: "Getting it" says how to build the client from a clone on any other machine; the owner's call (2026-12-01) |
| A SIGINT sent to `motel` alone (a terminal's ctrl-c reaches the whole process group) ends the git it runs with SIGKILL, mid-write: `.git/index.lock` or `.git/config.lock` is left behind (21 and 1 of 400 timed signals in the final review; a group ctrl-c, 1 of 400) | 2 | 5 | 1 | 10 | 2 (`local.Exec` ending its programs with a signal they clean up after, for every command), risk 2 | accepted: the next git names the lock file and says to remove it |
| When git cannot list the repository's files (`git ls-files` fails, on a corrupt index say), `signer add` says `git ls-files: exit status 128` without git's own words | 2 | 3 | 1 | 6 | 1 (git's stderr in the refusal), risk 2 | accepted: refused before anything is written (exit 2), naming the command; any git command there says git's words |
| The box lookup ("Which box", below, and the key lookup through it) counts as a box every `<host>/Caddyfile` it finds at the repository's top, where `signer add` and `bin/check` list from git: a directory git ignores, a link to a directory, or a repository or submodule inside this one is a box to `motel` and none to them. Two such directories at the top get "this repository has 2 boxes"; one alone is the box a command reads, and makes the repository one whose git `user.signingkey` signs | 3 | 5 | 3 | 45 | 3 (a listing by git), risk 3 | accepted over the bar, by the owner's decision (2026-12-12): listing from git ran a program a repository's config names (`core.fsmonitor`, then the fetch of a partial clone's missing object; #724), and asking git only what it ignores took a committed box for no box under a global rule such as `*.com` (#726) |

`template box <dir>` and `template node <dir>`, later than v0.8.1,
write `examples/box` or `examples/node` as this repository holds them at
the client's own commit (its release's tag, for a release) into `<dir>`,
which they make when it does not exist, and refuse, writing nothing,
when it holds anything (exit 2). Every file is the example's byte for
byte, hidden `.github/` included, executable where git has it so, and
nothing else is written: the example's `go.mod` and `embed.go`, which
make it a module the client embeds, are left out, as the template
repositories leave them out (`.github/scripts/publish-template.sh`). So
what it writes is what that release's template repository holds. It
sends nothing. `--json` prints `{"template":"box","dir":"<dir>"}`,
`<dir>` as typed. A write that fails after the first one exits 1 and
says that `<dir>` holds part of the template; one that fails before
exits 2.

**Which box:** an app URL as `<app>`, else `--box`, `MOTEL_BOX`, the host
of `MOTEL_URL`, or the box repository the shell is in (inside
`<host>/`, or at its top when it holds one box; at the top of one
that holds several, every command refuses, naming them, and `motel`
alone shows them all, "Several boxes" under "The TUI"). A box there is a
directory at the repository's top, or a link to one, named as a
lowercase host name with a dot and holding a file `Caddyfile`, whatever
git makes of it (the accepted row under `signer add`, above). `--box` and `MOTEL_BOX`
take the host name, and `:port` when it is not 443 (digits alone, read
as a number from 1 to 65535, so `:08443` is `:8443` here and in a URL);
the token is for the host, as with an app URL that names a port.

**Which credential:** a token the person's own ssh key signs when
`--key` names the key. Otherwise `MOTEL_TOKEN`, sent as `Bearer`, when it
is set: a deploy token reads its own app on any motel today. With `MOTEL_URL` set too, the token goes to
`MOTEL_URL`'s box only; a command that names another box sends nothing
(exit 2). Otherwise a
token the person's own ssh key signs, made by the system `ssh-keygen -q -Y sign` in
the namespace `motel-access-v1@motel.smallhours.org`. The key is
`MOTEL_KEY`, then git's `user.signingkey` inside a box
repository, then ssh's default Ed25519 files (`~/.ssh/id_ed25519`, then
`~/.ssh/id_ed25519_sk`), then the agent's key when it holds exactly one.
One key per command, never several. A box takes Ed25519 keys
(`ssh-ed25519`, or `sk-ssh-ed25519@openssh.com` for a hardware key) for
now, so the default files looked at are only those: `id_ecdsa` and
`id_rsa` are not read. An RSA or ECDSA key that is named (`--key`,
`MOTEL_KEY`, git's `user.signingkey`) or is the agent's only key is
refused before anything is signed, with a message that names the key
and the remedy (`ssh-keygen -t ed25519`); ECDSA is not accepted yet, so
an agent that makes only P-256 keys cannot be used for now. The client
writes no token, cache or state file: the only files it writes are a
template that `motel template` is asked for, and what `signer add` is
asked to: in the box repository, each box's Caddyfile and, through its
own `bin/secrets`, each box's `secrets/recipients`, with git's index for
what it stages, and that checkout's git config.

**A key an agent holds** (`ssh-agent`, a password manager's agent, a
hardware token's): the client signs with the system `ssh-keygen` and lists
an agent's keys with `ssh-add`, and both reach an agent through
`SSH_AUTH_SOCK` alone. Neither reads `IdentityAgent` from
`~/.ssh/config`, so an agent named only there works for `ssh` and not
for `motel`: set `SSH_AUTH_SOCK` to the agent's socket. Without it a
command that signs stops before anything is sent (exit 2), saying to
name a key, or that `ssh-keygen` could not sign with the one named;
`motel key`, which signs nothing, still prints the line of a key
that is named or has a file. git's
`user.signingkey` may be a path or the key itself, as `key::<line>` or
as a bare line beginning `ssh-`, which git reads the same way; the
agent then holds the key.

**What a box tells a key it does not take.** Nothing: every refusal is
Go's own plain-text not-found (`404 page not found`, `text/plain`), what
any Go server or Traefik with no route sends, with no header that names
motel. The client knows it by that body and media type exactly; a 404 in
JSON is a verified caller's answer (an unknown app, say), and an older
box's refusal, a 401, is known too. Since anything with no route answers
the same, the client cannot tell a refusal from an address with no motel
box, and says both. So after its one retry the client names every cause
it cannot tell apart (no line lists the key, the address is outside
every `from` list, the name is not the box's main one, a moteld too old
for people's tokens), and the clock first when the box's `Date` says it
is off. A 403 whose `needs` and `scope` are the
words a box writes (`needs` one of `viewer`, `logs`, `deployer`, `key`; `scope`
`app` or `box`) is said from those two alone, and names no app; any
other 403, one naming a role a later motel adds among them, is said as
a refusal that did not say what it needs, with the box's `error`, if
any, quoted as the box's. `whoami` lists `viewer` and `logs` as words,
and any other role a box names quoted, as the box's word. The box's words are never the client's own: a value
it prints in a sentence is held to the grammar the box holds it to, or
quoted by the one quoting function (`termtext.Quote`: cut at 200
characters, made safe to print, `"` and `\` escaped, so the closing
quote is the client's own), and no message carries a decoder's error,
which would quote the body. `whoami` takes an answer only when its name,
release, roles and scopes are of the box's grammars and no required
field is missing or `null`; it shows the key this command signed with
and the box it asked, and an answer naming another key or box, whatever else it holds (the other of the two missing, `null` or not a string among it), prints
only a warning quoting the box's value, and exits 3. The release and
the box's protocol are read from whoami's body alone: no header names
motel. So nothing tells a box's own 5xx from a gateway's in front of
it, and every 5xx is said as "Something at <host> answered <code>, not
known to be moteld's own answer", with its `error` quoted, and exits 3:
a box still starting, which answers a deploy token 503, reads that
way too (an accepted residual, below). A passphrase-protected key file with no terminal to
ask on is refused with the remedy, `ssh-add` (exit 2).

**Only https.** The client never sends a request over plain http, and has
no flag or variable that would (`deploy.sh`'s `MOTEL_ALLOW_HTTP` is not
read).

**Exit codes:** 0 read; 1 a failure answered with a sentence (a 4xx
other than the refusal, 403, 404 and 429 below, a 409 for one; said as the
box's: no header tells a gateway's from motel's; and `backup status`'s
not healthy); 2 nothing was
sent (usage, no box or key, an RSA or ECDSA key); 3 could not tell (no answer, not
moteld's answer, any 5xx, a 429 that stood, the box's could not tell of `backup status`, an Alertmanager the box could not read, for `monitor alerts`, a metrics store that did not answer it, for `monitor rules`, and a store that did not, for `metrics`); 4 not accepted (the box's
refusal after one retry, or no motel box at that address: Go's plain
not-found, or an older box's 401); 5 not allowed (403); 6 not found (a
JSON 404); 8 the certificate did not
verify (the client never continues past one); 9 the deploy `status
--follow` followed failed; 130 interrupted. 7 is held for a box too old
for people's tokens.

## Getting it

Each release after v0.8.0 carries the client for an M-series Mac and
for Linux on amd64 and arm64, `motel_<version>_darwin_arm64.tar.gz`,
`motel_<version>_linux_amd64.tar.gz` and
`motel_<version>_linux_arm64.tar.gz`, on the same
[releases](https://github.com/smallhoursorg/motel/releases) page as
the server and in the same `checksums.txt`, with the release's own
number: `motel version` prints `motel v<version>`. Releases up to
v0.8.0 carry no client. In a terminal, this picks the archive for the
machine it runs on, fetches the latest release's, checks it, and puts
`motel` in `~/.local/bin`:

```sh
case $(uname -s)/$(uname -m) in
  Darwin/arm64) p=darwin_arm64 ;;
  Linux/x86_64) p=linux_amd64 ;;
  Linux/aarch64) p=linux_arm64 ;;
  *) p=; echo "no release carries motel for $(uname -s) $(uname -m): build it from a clone" >&2 ;;
esac
v=$(curl -fsSL -o /dev/null -w '%{url_effective}' \
  https://github.com/smallhoursorg/motel/releases/latest)
v=${v##*/v}
f=motel_${v}_$p.tar.gz
base=https://github.com/smallhoursorg/motel/releases/download/v$v
[ -n "$p" ] && cd "$(mktemp -d)" &&
  curl -fsSLO "$base/$f" && curl -fsSLO "$base/checksums.txt" &&
  grep " $f\$" checksums.txt |
  if [ "$p" = darwin_arm64 ]; then shasum -a 256 -c -; else sha256sum -c -; fi &&
  tar -xzf "$f" motel && mkdir -p ~/.local/bin && mv motel ~/.local/bin/ &&
  ~/.local/bin/motel version
```

The `case` names the archive from `uname`; on any other machine (an
Intel Mac, Linux on another architecture, Windows) it says so, and the
block stops before it downloads an archive. The two lines after it take
the latest release's tag without its `v`; for a release candidate, or
any other release after v0.8.0, write the tag in their place instead,
without its `v` and with its hyphen: `v=0.8.1-rc1`. Not an earlier
one: v0.6.0 to v0.7.0 have a `motel_<version>_linux_<arch>.tar.gz`
too, which is the old server, and on Linux the block would install
that as `motel`. The `&&`s stop the block at
the first step that fails, and the checksum step checks the one line
of `checksums.txt` that names the archive, with macOS's `shasum -a
256` or Linux's `sha256sum` (GNU's, or BusyBox's on Alpine): with no
such line either one fails, rather than passing with nothing checked.
When `motel` alone is then not found, `~/.local/bin` is not on your
PATH: `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zprofile` on
a Mac, or `~/.profile` on Linux, and open a new terminal. On a Mac,
unpack the archive with `tar`, as above: a browser's download unpacked
by a double-click in Finder gives `motel` macOS's quarantine mark, and
macOS refuses to run it until `xattr -d com.apple.quarantine
~/.local/bin/motel` clears the mark.

On an Intel Mac, or any other machine no release carries a client
for, build it from a clone of this repository, with Go 1.27.1 or
later. `go
install …/client/cmd/motel@<version>` does not work: the module names
its sibling `liveswap` by a local `replace`, which `go install`
refuses.

```sh
git clone https://github.com/smallhoursorg/motel && cd motel/client
go build -o motel ./cmd/motel
./motel version
```

A build made this way carries no release: `version` prints `(devel)`,
or a version Go derives from the commit.

Accepted, for the release's archive and the block above:

| Residual | S | O | D | Score | Size of a fix | Outcome |
|---|---|---|---|---|---|---|
| Until the first release after v0.8.0 is out, the block reads v0.8.0 as the latest, whose release has no client, and `curl` stops it at a 404 that names only the address; the paragraph above it says releases up to v0.8.0 carry none | 2 | 5 | 1 | 10 | 1 (text), risk 2 | accepted: it lasts until the next release |
| The archive's line in `checksums.txt` is picked by `grep`, where each `.` of the name matches any character: an asset whose name differed from the archive's only there would be picked too, and `shasum` or `sha256sum` would fail on the file not downloaded | 2 | 2 | 1 | 4 | 1 (`awk`'s exact match), risk 2 | accepted: no release has such an asset; it fails red, naming the file |
| That `tar` in Terminal leaves the unpacked `motel` without the quarantine mark of a browser's download rests on Apple's forum answer (the 2026-11-16 research), not a run on a Mac: were it wrong, macOS refuses `motel` and the `xattr` line above clears it | 2 | 5 | 1 | 10 | 1 (text), risk 2 | accepted: the block's own path, `curl` then `tar`, is not concerned; to be tried on a Mac with the first release that has the archive |
| The `case` knows each archive by one `uname -m` spelling: a Linux that prints `arm64` or `amd64`, or a shell under Rosetta on an M-series Mac (`x86_64`), is told no release carries `motel` and to build it from a clone, though an archive would run there | 2 | 5 | 1 | 10 | 1 (text: more patterns), risk 2 | accepted: refused before any archive is downloaded, naming the system and machine it saw, and the build from a clone works there |
| On Linux, the PATH line added to `~/.profile` reaches a new login, not a new terminal window, whose shell does not read `~/.profile` (and bash skips it where `~/.bash_profile` exists, and zsh never reads it): `motel` alone is still not found until the next login, or until `. ~/.profile`; with zsh, not at all, until the line is in `~/.zprofile` | 2 | 5 | 1 | 10 | 1 (text), risk 2 | accepted: `command not found`, after the block has run `~/.local/bin/motel version` by its full path; Debian's and Ubuntu's own `~/.profile` add `~/.local/bin` at login once it exists |
| The block needs `curl`, which some minimal systems lack (Alpine's base image, named above for its BusyBox `sha256sum`): there the first `curl` is not found, `v` is empty, and the download fails | 2 | 5 | 1 | 10 | 1 (text), risk 2 | accepted: red at the first `curl`, `not found` |

## How box text is kept out of the client's voice

Everything a box sends is hostile until shown otherwise, and the
client's own sentences (its advice, its causes, its labels) must never
be ones a box wrote. A value from a box is used in one of three ways
only:

1. **A checked token**: held to the grammar the server holds it to
   (an app or version name, a phase, a deploy's status, a unit, the
   watchdog's state, the metrics' window, a
   commit, a digest, a role and its scope, whoami's name and release,
   a backup's app, the shape of its result and a line's level, each
   with the server code it mirrors cited beside its pattern in
   `internal/client/client.go`), or compared with what was asked (the
   app, the version, the host, the key, the box). A value outside its
   grammar makes the answer "not moteld's answer", exit 3, and is not
   printed. One in an app's summary in the apps list has the TUI leave
   that summary out, and take the list with every name: the app is then
   one the list says nothing of. moteld filters only the app's text,
   where it enters (a failed deploy's log tail, a probe's body and
   Location, a line of `motel logs`), and never changes a value of its
   own, so a marker of its filter (`[redacted:<KEY>]`) is ordinary text
   in those, and outside every grammar anywhere else. A value of
   moteld's that does not decode (a time in a record an older moteld
   wrote, which may hold that moteld's marker) is named and not shown:
   "`<box>` answered, but its `started_at` could not be read.", exit 3.
   A list of deploys shows such a time as `(unreadable)`.
2. **A quotation through `termtext.Quote`**: white space collapsed,
   cut at 200 characters, every control made visible, `"` and `\`
   escaped, and each `'` and `` ` `` that stands beside another (two
   read as one double quote); outside ASCII only the two dashes and
   the ellipsis are written as they are, and every other character as
   a `\u` (or, above U+FFFF, `\U`) escape, whatever it is: a quote mark of any script, a
   letter that looks like one, a blank or invisible character. So the
   closing quote is the client's own; attributed ("the box says: …").
   A box-written backtick command inside a quotation is shown as the
   box's words, by design: it is inside the box's quotation.
3. **A labelled, capped value**: a free-text field (a deploy's error, a
   note, a log tail or probe body line) on a line whose label is the
   client's, made safe by `termtext.From` (an app's own output by
   `termtext.Tabbed`, below) and cut at 200 characters (`…[cut]`; a
   record's screen cuts a tail line at 2000). An app's own output, a
   record's log tail and probe body lines and a line of `motel logs`,
   is made safe by `termtext.Tabbed`:
   `From`, but a tab as spaces to the next stop of 8, counted in the
   text's own columns, so that what the app laid out with tabs (a stack
   frame, a tab-separated log) lines up; a cut is of the text as shown.
   A line of `motel logs`, after the client's time, is not cut: it is
   what a logs reader asked for, and the box cuts it at 4 KiB.

No message carries a transport's or a decoder's error text once a byte
came from the peer: a fixed reason of the client's own is said instead.

This is held by review, the hostile fixtures and goldens
(`internal/cli/testdata/hostile-*.golden`), and one partial source test,
`TestNoHandMadeQuoteMarks`, which finds only a few shapes of a quotation
made by hand. Accepted:

| Residual | S | O | D | Score | Size of a fix | Outcome |
|---|---|---|---|---|---|---|
| A new message could splice box text without a test failing | 2 | 2 | 3 | 12 | 3 (typed message parts) | accepted |
| A later reader of `client.Apps` could use a summary's values unchecked, with no test failing: the check (`client.TakesStatus`) is made where the TUI takes the list (`internal/cli/tui.go`), and `client.Apps` says so in a comment alone. `motel apps` reads the names only | 2 | 2 | 3 | 12 | 2 (the summary's conversion to a status, written a second time in the client package), risk 2 | accepted |
| One app's summary with a value of the wrong JSON type (a `running` that is a text) makes the whole apps list one that could not be read: the TUI says so, and keeps the names of a list it had before, as of its time. No release has sent one | 2 | 2 | 1 | 4 | 3 (a second decode, for each entry), risk 2 | accepted: older than the summaries' use |
| A deploy record that an older moteld (0.8.0 or earlier, before #604) wrote with its filter's marker in a time (an env_file value of 8 or more characters that was a piece of the time, `API_VERSION=2026-11-14` on a deploy that day) cannot be read: `motel deploys <app> <version>` and the TUI's record say "`<box>` answered, but its `started_at` could not be read.", exit 3, and the deploys list shows the time as `(unreadable)`. It stays so until release GC drops the record or the version is deployed again. Very unlikely: it takes such a value, a deploy on that date, and a box upgraded from that version | 2 | 5 | 1 | 10 | 2 (read a record's times as raw text), risk 2 | accepted: loud and named, and it ends by itself; a moteld at main never writes such a record |
| A client of this release reading a box that runs a moteld before #667 (0.8.x and earlier), which filtered every finished answer: a status whose unit, version or watchdog state holds that filter's marker (an app whose env_file holds its own name, `DB_NAME=<app>`) is "not moteld's answer", exit 3, where it printed with the value hidden; and that box's withheld answer (its env_file unreadable) is "not moteld's answer: it has no app and phase", exit 3, where it was exit 1 with the box's sentence. Unlikely: the client and the box are released together, and it takes the client upgraded first and such an app | 2 | 3 | 3 | 18 | 3 (keep the marker reader and the withheld body for older boxes), risk 2 | accepted: red and named; upgrading the box ends it. The owner's rule for this change: no compatibility code for an older box |
| A 5xx in moteld's own words (a box still starting, a box status that cannot read its files) is said as not known to be moteld's and exits 3, not 1: no header tells it from a gateway's, by the owner's decision that no answer names motel. Its code and its quoted sentence are still shown | 2 | 4 | 1 | 8 | 3 (a stamp on the wire again) | accepted |
| A gateway's JSON 4xx (a 403, 404, 409) is said as "the box says", as motel's would be: no header tells them apart, and none ever did for a 4xx | 2 | 5 | 3 | 30 | 1 (say a 4xx's sentence as "it says", not "the box says") | owed: older than this change, and it rewrites every 4xx sentence and its goldens |
| A box built with a release string that is not `N.N.N` with an optional suffix (`make build VERSION=<another shape>`: the Makefile's own default and every tag fit) has every `whoami` called "not moteld's answer: its version is not a release", exit 3 | 2 | 5 | 3 | 30 | 1 (print another shape quoted) | accepted: over the bar, and no doc asks for such a build; the client holds the release to the shape the Makefile links in so that it can print it unquoted |
| The TUI's marks (`▲ ✖ ⟳`, and the `→` of a version in flight) and box-drawing characters may be double width in some terminals, and misalign its columns (a plain-character mode is a later addition) | 1 | 2 | 1 | 2 | 2 | accepted |
| The client's one retry of a refusal is a request the TUI's engine does not count against its rate | 1 | 1 | 3 | 3 | 2 | accepted |
| A client from before #556 against a box from it: every refusal is the box's plain not-found, which that client reads as "Something at <host> answered (HTTP 404, not moteld's answer)", exit 3 not 4, with no resend and none of the refusal's hints; a first token under a new signing key is not sent again | 2 | 3 | 1 | 6 | 3 (a header or body that names motel, which #556 removes) | accepted: the client and the box are released together; upgrading the client ends it, and the release notes say it |
| A box string could reach a tview widget by a writer (`io.Copy`, `WriteTo` into a text view), by reflection, through a type alias, or by a function or method value of a setter, and the TUI's structural tests (`TestOneDoor`, `TestTUIImports`, `TestActionsAreCommands`) be got round the same ways, without a test failing; held by review and the hostile goldens | 2 | 1 | 3 | 6 | 2 | accepted |
| A hardware key that requires its PIN cannot be used in the TUI: the TUI never asks for one, and the agent does not keep it | 2 | 1 | 1 | 2 | 3 (a PIN prompt outside the screen) | accepted |
| The TUI's `post` may leave a few short-lived goroutines after quit | 1 | 2 | 3 | 6 | 1 | accepted |
| A `Retry-After` of an hour makes the TUI wait an hour: the box's word; the title bar says until when. A longer one is cut to an hour: the client's cap, and meant (moteld's 429 says 1 s) | 1 | 1 | 1 | 1 | 1 | accepted |
| A labelled value under the cap keeps its runs of spaces, so on a narrow terminal a long run can wrap the rest of the value to the start of the next row, where it can look like a label (the `hostile-status` golden shows one). Log lines keep their spacing on purpose | 2 | 1 | 3 | 6 | 2 (wrap-aware printing) | accepted |
| An apps-list read that got no answer is asked again at the list's own interval, 60 s: every read that gets none is asked again at its own interval or its backoff (2 s, doubling, to 60 s) when that is longer (whoami at its backoff), and the backoff is never longer than the list's, so the list is not asked sooner for having failed (ctrl-r asks it, at most once in 5 s); while no read is answered the title bar says STALE and the time of the last answer | 2 | 4 | 1 | 8 | 2 | accepted |
| Enter and esc held on a record no read of which has yet ended (a slow box) send a read at each enter and cancel it at each esc: leaving a record that never answered forgets it. The reads stay within the engine's rate, and it was so before the review's fixes | 2 | 4 | 1 | 8 | 3 | accepted |
| A record every read of which the box refused (a 403, a 404, a 409) is read again by ctrl-r, esc, enter in turn, a read for every three keys: leaving it after ctrl-r forgets it, as the row above. The reads stay within the engine's rate | 2 | 5 | 1 | 10 | 2 | accepted |
| A step of the wall clock back that lands between two readings handed to the engine out of order (two goroutines, microseconds apart) moves the engine's times twice: the title bar can say PAUSED until a key, and a 429's wait can end early by the step | 2 | 2 | 3 | 12 | 3 | accepted |
| An answer's time is taken when it is applied on the UI's goroutine: after a terminal that stalled its output, the one answer that waited shows an age short by the stall, until that value is next read | 2 | 3 | 3 | 18 | 2 | accepted |
| The crumb cuts a long app name from its end, so two names that share a long start read alike there on a narrow screen: of a 63-character name it keeps the first 24 characters at 60 columns and 44 at 80 (fewer when the age beside it is longer), and a record's crumb loses its version | 2 | 5 | 1 | 10 | 1 | accepted |
| The row of boxes (`model.BoxRow`) keeps `all` for the stop `[all]` as a short name only: a box whose whole host was `all` would be named `all` on the row. No run has one, since `local.BoxRepo` takes no box directory without a dot | 2 | 1 | 3 | 6 | 2 (a name for such a host), risk 1 | accepted: no host without a dot reaches the row. Found by the first self-review of phase 1's PR B |
| In a pause an app's own screen can be behind the apps tab: the tab goes by the newer of the app's status and the apps list, which is read every minute, and the screen by the status alone, which is not read. So the screen can say `running v1` where the tab says a deploy is on its way or has failed, `deploying v6` for a deploy that has ended, or `has no version yet` for an app whose first deploy has; and it does not say that the list's last read failed. The title says `PAUSED`, the crumb gives the status's age, and the state says `stale` within 20 s of the pause (an app with no version has the age alone) | 2 | 5 | 1 | 10 | 3 (every line of the screen drawn from both), risk 2 | accepted by the owner on 2026-12-23, against the single-fault rule: the apps tab is the one to go by, and the next key has the open app's status read. On a fake clock, reads answered at once or within a second, the answer came within 5 s of the key with 1 to 60 apps, on a box that answers. Found by the first self-review of phase 2's PR 2C4, which tried the list's state on the screen: it stood over lines that belied it |
| A box whose deploy host is an IPv4 address (`10.0.0.1`, which `box.BareHost` and `local.IsHostname` both take) is named on the row of boxes (`model.BoxRow`) by its first octets, when the whole hosts do not fit: with `10.0.0.1`, `10.1.0.1`, `prod.example.com` and `shop.example.com`, the row at 80 columns reads `all  [10.0]     10.1     prod     shop`; with one such box at 60, `[10]`, and the title there can drop the host where its right side is long (signed out, the certificate's or another key's stop, slowed, stale, paused, or waiting for an answer or for the key). The name is the start of the directory's name, no other box has it, and `:box 10` selects it; from 100 columns those four are drawn whole | 2 | 5 | 1 | 10 | 2 (keep an address whole, which changes rule 6 of the phase 1 spec), risk 1 | accepted: the owner's to change. Found by the first self-review of phase 1's PR B, scored by its first final reading |
| After this machine's clock is set back and is then wrong by more than a token can bridge (2 minutes: the client sends a token until a minute before its exp on its own clock, and the box takes it until a minute after on the box's), the box refuses the token within its ten minutes, every read stops, and the refusal screen names the clock first ("This machine's clock differs from the box's by 3600 s (behind it; …"). Until then who am I's token line says the token has the step's length more left than it has. A token signed afresh is stamped on the same clock (`r`'s too: past about 10.5 minutes it is refused at once). A clock that was fast and is set right loses nothing | 2 | 3 | 1 | 6 | 3 (none on this side: the clock is wrong) | accepted |
| After an answer about another key or box and `r`, when no read is answered, the title bar's word gives the age of an answer from before the drop (`slow · 6m ago`, `waiting 6s for an answer · 6m ago`) until one is: the session drops what the box said, but not when it last answered | 2 | 2 | 3 | 12 | 1 | accepted |
| The `--key` of a printed command (`c`, `P`) is the key's path as the TUI shows it (`Key.Shown`: the home directory as `~`, made safe by `termtext`), so a path holding a control character or bytes that are not UTF-8 prints as a path naming another file, and a relative path works only from the directory the TUI was started in; running the line then fails naming the path | 2 | 5 | 1 | 10 | 2 | accepted: the line fails, and says which path, rather than reading another key |
| After an answer about another key and `r`, a whoami that comes back refused (a 403, or a release that is not `N.N.N`, as in the row on such a build above) leaves the stop screen up, saying `stopped` and the old reason until another read is answered, then the whoami's refusal, and offering `r`, while the reads run behind it (the list and every status; the title bar says `asked again: whoami failed`); `r` does nothing there, since no read is stopped; `q` leaves | 3 | 2 | 3 | 18 | 2 | accepted: it takes a box that answers about another key and then refuses whoami, and the screen still says what was refused |
| Opening and closing who am I again and again (`?` then esc: each esc opens it again) reads whoami at each opening while its last answer is over a minute old, or it has never answered, and its newest read failed without being held (a release that is not `N.N.N`, as in the row on such a build above): 41 reads in 10 s were measured, within the engine's rate | 2 | 5 | 1 | 10 | 2 | accepted |
| Per-frame work has no bound in what a box sends: every table and text view is rebuilt at each frame (one a second, and one a key), so a hostile box's list of tens of thousands of names, or a record with hundreds of thousands of log lines, all within the client's 4 MiB cap on an answer, makes every key take seconds (the review measured 55,000 names at 6.2 s a frame, 550,000 log lines at 2.0 s a frame, with the fixture client); an honest box cannot | 2 | 2 | 1 | 4 | 3 | accepted |
| `door.Line` draws each grapheme cluster in the style of the segment it begins in, since tview reads a tag only between two clusters: a character that joins the one before it across two segments (a combining or spacing mark, a Hangul vowel or final, a flag's second half, a pictograph after a zero width joiner) is drawn in the earlier segment's style. So a line of the box's on the backups screen that begins with such a mark shows the mark in its level's colour, as the start of a key's path does after `not asking: `; and text ending in a Prepend character (U+0600, U+0D4E), a Hangul leading consonant, half a flag, or a pictograph and joiner, directly before a dressed segment, would draw that segment's first character in its own style (no screen puts a box's or a person's text directly before a tag: a survey of the model's lines at `58bbd74a`, which read most of them) | 2 | 2 | 3 | 12 | 2 | accepted: one row, the width, and styles closed at a line's end are held for every line (`FuzzLine`, `TestClassesBesideATag`, `TestPairsBesideATag`); a tag inside a cluster is what drew the cluster twice |
| With wrap on, tview does not draw the cluster that overflows a row where a word longer than the row is split, when a grapheme Control follows it directly: the line feed that ends the line, or the zero-width space `door` writes after a `[`. So in a record's tail after `w`, the last character of a long token that ends its line one cell into a new row is not drawn (`abcdefgh` at width 7 draws `abcdefg` and an empty row), nor is a `[` at such a split; on the help and stop pages it takes a word of the client's own wider than the row. It was so before #637, and plain tview does the same. Since #637 it also holds for a Prepend character (U+0600, U+0D4E) that ends a dressed segment at such a split, where `door` writes a zero-width space before the tag: of the wrapped views only the refused screen draws dressed lines, and no dressed segment ends in a box's or a person's text | 3 | 5 | 5 | 75 | 3 (the door wraps a wrapped view itself, by `Width`, and hands tview its rows; or tview sizes a new row's first cluster from the state before it) | owed: a change of its own; found by the review of #637 |
| The cap cuts through the client's own quotation of box text: a failure's sentence is capped (200 characters in an apps row's reason, 400 in a "the last read failed" sentence, 800 alone on a screen) after the box's value is quoted, so a quotation that runs past the cap loses its closing quote before `…[cut]`. On the apps screen, cut to the window on one row, it shows only in a window over about 230 columns; who am I, the box screen and an app's "the last read failed" lay the sentence on rows, so there it shows at any width when the quoted value is long in escapes (200 bidi overrides, each written as `\u202e`, make 1200), on an app's screen only while the sentence fits in half the window (the row on that sentence below) | 2 | 2 | 3 | 12 | 2 | accepted |
| ctrl-z on the `:` line after an answer about another key and `r` brings back what was typed there before (the input field's own undo; the stop empties the line but not its history), which can be an app's name the dropped box gave | 2 | 2 | 3 | 12 | 2 | accepted |
| whoami's name and release may spell one of the title bar's own words (`"name":"PAUSED"`, `"version":"0.0.0-SIGNED-OUT"`): within their grammars; no space, `·`, `│` or `:` can be forged | 2 | 2 | 3 | 12 | 2 | accepted |
| Who am I closed within a second of a 403 that asked whoami again puts that whoami off to its 5-minute turn: closing who am I sets whoami's next read to its last answer and 5 minutes (`Engine.MeOpen`), over the read the 403 made due now, if that read has not yet been taken | 2 | 2 | 3 | 12 | 2 | accepted |
| `c` and `y` judge whether a command line is drawn as it runs from tcell's simulation screen (`door.AsIs`): a real terminal may draw a character otherwise than tcell's tables say, and nothing here can see that | 2 | 2 | 3 | 12 | 3 | accepted |
| Two things whose reads each get no answer for reasons of their own (two routes each failing, while the box answers the rest) begin a session-wide run of no answer when their reads come back to back, none answered between: every read backs off and the title bar says slow, then STALE, until the next answer to any other read says back and asks whoami again. A thing's first read in a row to get none makes it likelier, since it brings forward the read due next, which may be the other failing one. Measured with two of the twelve fixture apps (`api`, `billing`, next to each other in the cycle) answering 500 and the rest answered, over 9 minutes: 6 such runs, 32 s within them (the first 12 s, the rest 4 s each), every read held 4 s each time (once 8 s), the title bar saying slow 24 s, STALE 8 s and back 30 s, and whoami read 7 times where its turn gives 2; the same with a run's retry going first to a read whose last read was answered, since each run ends at the first retry such a read takes | 2 | 2 | 3 | 12 | 2 | accepted |
| After a 403 or a 404 to the apps list, the list read before is kept, not dropped as a status, a record or the box's status is: the apps screen shows its names under "list as of … the last read failed: …", their statuses go on being read (each then answered, or dropped and held on its own refusal), and `y` there offers the old list, said only as fetched at its time; the list is read again only by ctrl-r | 2 | 3 | 1 | 6 | 2 | accepted: the list is said to be old and its last read failed, and no name keeps a status the box has refused |
| A read whose last read was refused without being held (a 409, or an answer the client cannot use) and whose next read gets no answer is not counted as its first in a row to get none: its own count is already 1, so it brings no read of another thing forward and its backoff starts at 4 s, not 2. Measured with one app open, its status answered 409 once and then the box answering nothing: the title bar first says slow 56 s after the box stopped answering (the list's turn), not 1 s after; with 3 apps 6 s. And in a run of no answer such a read counts as failed: it goes after every due read none of whose reads has failed since its last answer, as one that got none does, though the box would answer it | 2 | 2 | 3 | 12 | 2 | accepted |
| With every route but one failing (the box answering one read alone, an app's status), that read waits behind the others: in a run of no answer a read never tried in the run keeps its old due time and goes ahead of it, one at each retry, the retries up to 60 s apart. Measured on the fake clock with the box answering only the last app's status: 12 apps, its first read 9 minutes after, then at most 1 minute apart; 60 apps, 28 minutes, then gaps up to 27; 300 apps, 1 h 42 min, then gaps up to 3 h 13 min. The title bar says STALE throughout, but for the seconds after each answer (back, then slow) | 2 | 1 | 1 | 2 | 3 | accepted |
| A wake into a run of no answer keeps the run's count (by design: the box did not answer before the sleep), so the title bar says at once what it said before the sleep (slow, or STALE), and when the first read after waking gets no answer because the network is not back yet, the next waits out the run's backoff: 60 s once the run had five reads or more before the sleep (measured on the fake clock: 60 s after a 5-minute outage, 32 s after 30 s, 8 s after 10 s), the title bar saying STALE for that long on a network that then works | 2 | 2 | 1 | 4 | 2 | accepted |
| At 60x16 the `y` overlay's own words (what the answer is to, how it is shown and cut, and that `P` prints it whole) take 7 of its 10 rows over the apps screen, 9 and a blank over an app's, and all 10 over a record whose command line is cut, so the answer shows on two rows, or none until it is scrolled; the footer says `↑↓ scroll` | 2 | 5 | 1 | 10 | 2 | accepted |
| An app's screen gives its alerts' command (`all: motel monitor alerts --box <host> [--key <path>] --app <app>`) on one row, cut at the window's edge like any line: at 60 columns, or with a long box or app name, its end is lost (`…`), and the screen's `c`, `y` and `P` give the status's command and answer, not the alerts'. Found by Copilot on #602, which asked for a way to the alerts the window cuts | 2 | 5 | 1 | 10 | 3 (the alerts in `c`'s overlay, or a screen of their own) | accepted: the cut is marked, the command is the status's with `monitor alerts` and `--app`. A screen of the alerts' own is a viewer of the box's only (the alerts-screen PR's `:alerts`), so a viewer of one app has the command alone |
| A refusal said alone on a record's screen or an app's (a 403, a 404) is one row, cut at the window's edge with `…`: a long one (a 403 that did not say what it needs, or one quoting a value long in escapes) loses the box's words past the edge and the client's own after them (`motel whoami` lists the roles you hold from here.). Laid on rows instead (62d41e87, reverted), it took at most half the window's height and lost its end with no mark | 2 | 4 | 1 | 8 | 2 | accepted |
| An app's "the last read failed" sentence is laid on rows within half the window's height, the fields under it: at 60x16 one quoting a value long in escapes (a 409 quoting 200 bidi overrides) fills those 8 rows, the last of them saying how many lines are not shown (`… 10 more lines: y shows the answer; then P prints it whole`), and its end (its cap's `…[cut]`) and every field under it, the state among them, are not on the screen. `y` shows the answer held, fetched before the failure, with the fields' values, but not the sentence's end, which nothing then shows; the deploys stay below it | 2 | 2 | 3 | 12 | 2 (a notice worded by whether the sentence is among the lines cut) | accepted |
| A record's and an app's details are cut to the window, and cannot be scrolled: each line at the window's width, marked by its `…`, and the block to half the window's height, its last row then saying how many lines are not shown, that row's own among them (`… 4 more lines: y shows the answer; then P prints it whole`, an app at 60x16, where the cut was unmarked before #566). The half holds on an app with no deploys too, the rows under it then blank. `y` shows the box's answer as JSON, not laid out as the screen lays it, and itself cut past 2000 lines, said there, where `P` prints it whole | 2 | 5 | 1 | 10 | 3 (a header that scrolls is new screen behaviour) | accepted, by the owner's choice in #566 of the first of its options: the cut is said, the layout left |
| With `--key` in it (whenever the key was named by `--key` or by `MOTEL_KEY`), `c`'s command lines are wider than the overlay at 80 columns for an ordinary key path and box name: `motel status --box deploy.smallhours.org --key '~/.ssh/id_ed25519.pub' -- example` is 81 characters and its `--json` line 88, where the overlay leaves a command line 76 cells (78 inside its border, 2 of indent). Both are cut at the edge and marked, and the overlay says not to copy them and that `P` prints the first whole; with a longer key path (`'~/tui1-trial/keys/trial.pub'`) both are cut before they differ, so they look alike as far as they show | 2 | 5 | 1 | 10 | 3 (a command laid on rows cannot be copied as one line) | accepted |
| A hardware key's touch on the read made after one that waited 5 s or more and got no answer is counted in `waiting`'s seconds: the count goes on from the read that got none until the box answers, and the time a token is signed is left out only of the read in flight's own count, so after a 10 s touch the title bar says the box has been waited for 10 s longer than it has been asked. The word is true (the box has not answered); the number is long by the touch. Starting the count again at the signature would put `live` back for 5 s in an outage | 2 | 2 | 3 | 12 | 2 | accepted |
| `motel` alone on a terminal, with a box and a key found (in a box repository, git's `user.signingkey` among them), signs a token before the screen opens, as every command that asks the box does: a person with a hardware key who typed `motel` to see its commands is asked for a touch, then gets the screen (`motel -h` prints the commands and signs nothing; a run of several boxes opens the screen first and asks each touch in its title) | 2 | 5 | 1 | 10 | 3 (a screen that opens before its first reads, or a key press before the first signature at every start) | accepted, by the owner's decision of 2026-11-19 that `motel` alone is the screen |
| At the top of a box repository of several boxes `motel` alone signs a token for every box the top names and asks each its whoami, list and alerts, however many there are, and again about every nine minutes: a repository unpacked from someone else, with 200 directories such as `x1.example.net/Caddyfile`, has your key sign for each of those hosts, a hardware key touched for each, and each host sees your key. A repository of one box, or `--box`, already sends a token to the host it names, and each token names its host, so none is taken by another box | 2 | 5 | 1 | 10 | 2 (a cap on the boxes, refused above it, naming the count), risk 2 | accepted: phase 1 of the several-box screen puts no cap on the number of boxes, by its plan; the row shows every box, and each signature names its box in the title. Found by the first review of phase 1's PR E |
| `motel` alone, in a run of one box, waits for its first reads before the screen opens ("The TUI" below; a run of several boxes opens it at once): where the box's host does not answer, a person who typed `motel` gets one line on stderr after 3 s and the screen within a minute, where the help came at once before `motel` alone was the screen; ctrl-c quits, and `motel -h` asks nothing | 2 | 4 | 1 | 8 | 3 | accepted |
| `motel tui`, the screen's command before `motel` alone opened it, is refused as any word that is no command (`unknown command "tui" for "motel"`, exit 2), and nothing says that `motel` alone is the screen | 2 | 5 | 1 | 10 | 2 (a hidden command that says so) | accepted, by the owner's decision of 2026-11-19: no release said `motel tui`, and a pointer would keep the name |
| `motel \| jq`, or `motel > file`, meant for the screen and its `P`, prints the help into the pipe or the file, exit 0: with no arguments at all, stdout not being a terminal is how a script's `motel` is told from a person's, and a pipe meant for `P` looks the same. `jq` then fails on the help, whose own words say why only to someone who reads them. With a flag the screen opens (`motel --box <host> \| jq`, "The TUI" below) | 2 | 5 | 3 | 30 | 3 (none within the rule: any other test of a pipe gives a script the screen) | accepted over the bar, by the owner's decision of 2026-11-19 on what `motel` alone does |
| `motel --json` with no command is refused, exit 2 (`motel alone has no --json: it draws screens, and every command takes --json`, and `{"error":"…"}` on stdout), where it printed the help, exit 0, before `motel` alone was the screen: a flag asks for the screen, and the screen prints no JSON | 2 | 5 | 1 | 10 | 2 | accepted |
| What says a screen can be drawn (`cli.CanDraw`) asks only for a terminfo entry for `TERM` that can move the cursor, a locale that names no character set, or one under a name tcell knows for UTF-8 or ASCII (tcell's own rule, which `TestCharsetIsTcells` holds the client's copy to), and `/dev/tty`: in a terminal that draws otherwise than its entry says, or under a locale that names no character set and is not UTF-8 (`LANG=en_US`, which glibc reads as ISO-8859-1), `motel` alone opens a screen drawn wrongly, where it printed its help before `motel` alone was the screen; and ASCII under a name tcell does not know (`LANG=en_US.ANSI_X3.4-1968`) is refused as a character set not supported, before anything is signed. `motel -h` still prints the help | 2 | 2 | 1 | 4 | 3 | accepted |
| `motel 2>/dev/null` alone, on a terminal where no box or key is found: the help, exit 2, and the line that says what was not found is lost with stderr, though the help says a line under it says why | 2 | 5 | 1 | 10 | 2 (the line on stdout too) | accepted |
| `motel help tui`, as `motel help` with any word that is no command, says ``Unknown help topic [`tui`]`` and prints the usage, exit 0, where `motel tui` is refused, exit 2: cobra's own answer, and older than `motel` alone as the screen | 2 | 5 | 1 | 10 | 2 | accepted |
| `motel` alone, where no box or key is found, interrupted (ctrl-c, the terminal closed) in the moment its help is being written: the help is on stdout, the line under it is not said, and the exit is 130, where an interrupted command prints nothing on stdout. The interrupt is looked for before the help is written (`TestSignalBeforeTheScreen`), not during: about 3.5 kB to a terminal, a few milliseconds unless the terminal is held (ctrl-s) | 2 | 2 | 3 | 12 | 2 (the help built whole, then written only if not interrupted) | accepted |
| A client with #577's change reading a box on v0.8.0 or earlier: that box's `memory_bytes.now` is the range's newest point, kept while it is at most three steps old, so under `--range 24h` up to 15 minutes old (three 5-minute steps; 3 minutes at the hour), and its `avg_5m` and `memory_max_bytes` alike. The app's screen shows it as `now` beside `metrics     over 24h` with no age, where the client before this change said `newest point 14:00:10 UTC (12m ago)` under it | 2 | 5 | 3 | 30 | 2 | accepted over the bar, pending the owner (the skill's rule 4): it ends when the box takes this release, and telling the two kinds of box apart needs the client to judge the box's release |
| Following a deploy (#580): a deploy seen only before its first phase (a push's upload) is matched to its outcome by its version and its end alone, so a later deploy of the same version that begins and ends before the next read (5 s on an app's screen and for `status --follow`, 30 s or more for another app) is taken for its outcome: `status --follow` exits by that one, and the app's screen says it; so does a step of the box's clock back between the two. Once the deploy was seen in a phase, its outcome must begin with the phases seen, each at the box's time, which no other deploy's does | 3 | 2 | 3 | 18 | 3 (the box would name each deploy, in `deploying` and `last_deploy`) | accepted: it takes two deploys of one version within one read, the first not yet past its upload |
| `status --follow` ends at the first read that fails (no answer, a 5xx, a 429 that stood after its wait, a moteld restarting), with that read's exit and its sentence saying the deploy may still run, though it may end well a moment later; it is not asked again | 2 | 3 | 1 | 6 | 2 (a retry at its turn, and a count) | accepted: it ends red and named, and run again it follows the same deploy if it still runs |
| `status --follow` signs its tokens as every command does, each lasting 300 s, so a follow of more than about 3.5 minutes with a hardware key asks for a touch on the terminal mid-follow, the reads waiting until it is given; the TUI's tokens last 600 s (`TestForTUI` holds the longer life to the TUI's client) | 2 | 3 | 1 | 6 | 1, risk 2 (a captured token then lasts twice as long) | accepted: a deploy's usual length is under a minute |
| `logs --follow` signs its tokens as every command does, each lasting 300 s, so with a hardware key it asks for a touch on the terminal about every 4 minutes for as long as it follows, its reads waiting until it is given | 2 | 5 | 1 | 10 | 1, risk 2 (the TUI's 600 s: a touch every 9 minutes, and a captured token that lasts twice as long) | accepted: the touch is asked for on the terminal the follow runs in, and nothing is missed while it waits: the next read takes up at the cursor |
| `logs --follow`, which runs for as long as a person leaves it, ends at the first read that fails other than by a 429 or the box's busy 503: no answer in 30 s, a connection closed while moteld restarts (its upgrade), a gateway's 5xx, the box's own 500 when journalctl could not read the journal in time; with that read's exit and its sentence saying following stopped, and nothing after it is read until it is run again | 2 | 4 | 1 | 8 | 2 (a retry at the next turn, and a count of them) | accepted: red and named, as `status --follow`'s row above; run again, it tails, and the lines between are in the box's journal; found by the self-review of `motel logs` |
| A 429 during `logs --follow` is waited out twice before the follow says so: the client's own read waits the box's `Retry-After` once, silently, as every command's does, and when the 429 stands the follow says it and waits it again, so the lines stop for twice the box's wait (60 s for two 429s of 30 s), the first half unsaid | 2 | 5 | 1 | 10 | 2, risk 2 (the follow's reads made with the client's own wait off, which `TestForTUI` holds to the TUI's client alone) | accepted: the second wait is said, nothing is lost, the next read taking up at the cursor; found by the self-review of `motel logs` |
| The plain layout's divider comes wherever a line's release differs from the line before, and the journal keeps no unit for some lines (a child that exited before journald read its line, a crash loop's lines often): lines of one release mixed with lines of none print a divider before nearly every line | 2 | 5 | 1 | 10 | 2 (a line of no known release marked on its own row, the divider left as it was) | accepted: each divider is true, and `--json` has the release on every line; for the owner to confirm with the layout |
| An answer with lines and no cursor is taken (`hold` asks a cursor only to be of its grammar), so a follow's first read, a tail, is followed by another tail every 2 s, and the same lines print again without end. No moteld sends it: a read that sends lines took them, and gives the last one's cursor | 2 | 1 | 3 | 6 | 2, risk 1 (lines with no cursor refused as not moteld's answer) | accepted: it takes another server, or a box's bug to come, and a new branch for it is what the rule's stop is for; found by the coordinator's review of `motel logs` |
| `termtext.Tabbed` counts a column a rune, not a terminal's cells, so on a line with a character that is not one cell wide before a tab the columns after it do not line up: a wide one (CJK, an emoji) puts what follows a cell past the stop, a combining or zero-width one a cell before it, and on the TUI's screen a character the door rewrites as an escape further off | 2 | 5 | 1 | 10 | 2, risk 2 (count cells with a width function the caller passes: the door's on the screen) | accepted: the text is whole and every other character as before; only the alignment after such a character is off. Found by the coordinator's review of the tabs change |
| `motel logs --follow --json` refused by the command line's parser before the command runs (no `<app>`, a flag that does not read, `--lines` with no value) prints its `{"error":…}` on stdout, where the mode's stdout is the app's lines alone; a refusal the command makes itself (a count not the box's) prints none | 2 | 5 | 1 | 10 | 2, risk 1 (Main reads `logs`, `--follow` and `--json` from the arguments, as it reads `--json`) | accepted: exit 2, the sentence on stderr, and nothing was sent; found by the self-review of `motel logs` |
| A follow of an app that writes more than a read sends every 2 s (200 lines, or 64 KiB) reads again at once after each read (the owner's rule for a follow's `more`), so beside an open TUI it takes a person past the box's 2 requests a second: the box answers 429, the follow waits it out (stderr says so once) and the TUI slows | 2 | 5 | 1 | 10 | 2, risk 2 (a floor between reads, which the owner's rule does not have) | accepted, by the owner's decision that a follow's `more` is read at once: each 429 is waited out and said, and no line is lost, the next read taking up at the cursor |
| `motel logs` does not say an answer's `redacted_env` (the keys whose values the box's filter replaced) in the plain layout, nor beside the lines of `--follow --json`; one read's `--json` prints it in the box's answer | 2 | 5 | 1 | 10 | 2, risk 1 (a note naming the keys, from the client's grammar for them) | accepted: each replaced value stands in its line as the filter's marker, which names its key but in its last spelling, `[#N]` |
| A phase a newer box names that this client does not know, in the deploy in flight's phases, makes the whole status "not moteld's answer", exit 3 (on the screens the app is `unknown`), for the rest of that deploy, as one in `last_deploy` already did until the next deploy and one in the status's phase while it lasts: since #580 the phases are printed, and so held to the outcome vocabulary | 2 | 5 | 1 | 10 | 2 (an unknown phase shown in the client's words) | accepted: it is said, and a client of the box's release knows its phases |
| A TUI left without a key for 10 minutes pauses every read but the alerts the title bar counts (the title bar says PAUSED), so a person waiting on an app's screen for CI to reach its deploy sees nothing of a deploy that begins after that until a key; `status --follow` follows only a deploy already in flight when it starts | 2 | 5 | 1 | 10 | 2 (no pause while an app's screen is open: a new rule for the rate and a hardware key's touches) | accepted: the pause is the owner's rule for an unattended TUI, and says itself |
| An app's `ended` line puts its key hint last (`· d opens its record`), and its `phases` line the failed phase's `✖`: at 80 columns the line of a failure in soaking with 12-character versions is 85 cells, so the hint is cut (`…`), and a failed phase of 100 s or more cuts its `✖`; the line still says `failed in <phase>`, and help lists `d` | 2 | 5 | 1 | 10 | 1 (text), risk 2 | accepted: what is cut is a hint and a repeated mark |
| `motel backup status` whose stdout takes none of its human output (a full disk, a closed pipe) exits 2 with the write's error, not the box's verdict (1, 3): every command's human output fails so | 2 | 3 | 1 | 6 | 2 | accepted: red and named; `--json` and the verdict's exit are what a script reads |
| On the backups screen in a window 14 columns wide or less, far below the smallest the screens are laid for (60), a could not tell's quoted why is laid one character a row, each past its 14 columns of indent, so the rows show blank | 2 | 5 | 1 | 10 | 2 | accepted: no screen is laid for such a width; `y` shows the answer |
| After a 404 to the backups (a moteld older than the read) the read is held until ctrl-r, and the screen does not say ctrl-r asks again, as an app's screen does not after a 404: once the box is upgraded it says the 404 until ctrl-r or `r` | 2 | 5 | 1 | 10 | 1 | accepted: the sentence names the cause, and ctrl-r is among the screen's keys (`?`) |
| A rate of 100k/s or more that is not round (123456.7/s) has no compact writing in a plot label's seven cells (`123.5k/s` is eight), so its axis label is cut, marked: `123.5k~`. The head above the plot writes the value whole, and main did the same | 2 | 5 | 1 | 10 | 2 (a writing of its own for rates past 100k/s) | accepted: the cut is marked and the head has the value |
| The metrics screen's plots are braille dots (U+2801 to U+28FF), which every East Asian width table gives one cell, and its axes and marks ASCII; but a terminal whose font has no braille draws each as its fallback glyph, and the plot reads as a row of boxes. The numbers above each plot (newest, highest, lowest, each with its time) still say what it shows | 2 | 2 | 1 | 4 | 2 (an ASCII plot, `.` and `'`, at half the height) | accepted: `motel metrics` and `motel box metrics` print the same numbers in words; the plots are checked on tcell's simulation screen alone, not yet in a real terminal or on a Mac |
| A series point the box sends as other than a pair of numbers (`[t]`, `[t, null]`, `[t, v, x]`) is decoded as `[t, 0]` or its first two (Go's decoding into `[2]float64`), and drawn or printed as such, a zero where moteld would have sent no pair. moteld sends pairs of numbers alone | 2 | 1 | 3 | 6 | 2 (the points decoded as lists of any length and refused unless pairs) | accepted: it takes a box that is not moteld's, which the answer's other grammars mostly catch; found in the series read's first self-review |
| After the box refuses an app's status and then answers it again, a window of the app's series shown again within 30 s of its last answer says "asking…" until that answer is 30 s old, when it is read: the refusal dropped the answer held, and the engine waits out the answer's age | 3 | 2 | 3 | 18 | 2 (the engine told the answer was dropped) | accepted: it takes a refusal and a window shown again within 30 s; the read comes within 30 s. Found in the series read's second self-review |
| A deploy mark on the metrics screen is a column of the window (28 minutes at 60 columns over a day, almost 5 hours over 14 days): two deploys in one column are one mark, and a mark says the deploy was within that column, not at its start. The legend line says how long a column is | 2 | 5 | 1 | 10 | 2 | accepted: the record's own time is on the app's screen (enter on its row) |
| The metrics screen marks the latest deploy of each version the box keeps a record of, from the app's status: a version deployed twice is marked at its last deploy alone, a deploy older than the oldest record the box keeps is not marked, and a failed deploy never is. The legend says "a version's latest deploy that succeeded", and "records from <time>" when the oldest is inside the window | 2 | 5 | 1 | 10 | 3 (a read of every deploy, which the owner's M2 decision rules out) | accepted, by the owner's decision of 2026-11-20 that marks need no new read |
| The terminal's bell is the client's own BEL, written by tcell's `Beep`: the first byte the client itself sends that draws nothing (tcell's own mode sequences aside). A box's text cannot ring it, as `termtext` makes every control visible; `hostile.Scan`'s bare-BEL signature holds that in `TestSafeBytes`, and `TestSafeBytesAlertArrives` finds the one BEL of an alert made of the hostile fixture's attacks | 2 | 5 | 1 | 10 | 1 | accepted: the bell is the decision (#576) |
| The bell is not heard where the terminal is silent (Ghostty's, Alacritty's and VS Code's defaults, a terminal whose bell was turned off), and is not forwarded by a tmux with `visual-bell on` or a screen with `vbell on` (Debian's `/etc/screenrc` sets it), so a person away from the screen is not called there | 2 | 5 | 3 | 30 | 3 (a desktop notification, OSC 9 or 777, per terminal and wrapped for tmux) | accepted over the bar, by the owner's decisions of 2026-11-20 (#576): the bell alone, no OSC 9/777/99; the mark is the channel, the bell its call, and the mark stays reversed until a key |
| A bell rung into a detached tmux session is not replayed when it is attached (tested on tmux 3.5a) | 2 | 5 | 1 | 10 | 3 | accepted: the mark is held reversed, with how many are new, until a key |
| The mark's glyph is the worst alert's: a critical one beside warnings shows `✖` before the count of them all, which does not say how many are critical | 2 | 5 | 1 | 10 | 2 | accepted: `:alerts` lists each, marked by its severity |
| After ten idle minutes the alerts the title bar counts are read every minute, not every 15 s: an alert that fires while the TUI is paused is counted and rung up to a minute after the box holds it (and the box's own 5 s hold); for a person with app grants only each app's at its own interval, longer with many apps (63.5 s at 40) | 2 | 5 | 1 | 10 | 1 (a shorter interval: more reads all night) | accepted: the owner's decision of 2026-11-20 (#576: 60 s while paused); the bar says the alerts are still read |
| A key that cannot sign with nobody there is asked about every nine minutes while the TUI reads through the pause (the alerts, and whoami even with no grant to watch): a hardware key (an `sk-` type, whose touch the box requires: the title bar says `TOUCH YOUR KEY to sign` and the key blinks), and a key in an agent that asks before each signature (`ssh-add -c`; a password manager's agent, such as 1Password's with Touch ID, once it has locked itself; the common setup on a Mac. A Secure Enclave key, Secretive's, is ECDSA, which the client does not take yet: the title bar says `waiting 12s for the key to sign` from 5 s on). No one answers, the signature fails (the authenticator's own timeout, or the TUI's minute), and every read stops, so the person comes back to `NOT SIGNED: r signs again`, the stop line saying why, not to PAUSED, and the alerts were watched only until then, at most about nine minutes into the pause; the mark says its count is old. What such an agent does with a prompt nobody answers (waits for ever, times out, stacks the prompts), and how long an authenticator waits for a touch, are unverified; the client cannot tell an agent that asks from one that signs at once (`ssh-add -L` shows no constraint) | 2 | 5 | 1 | 10 | 2 (a signature that fails while paused stops the watch until a key, rather than every read until `r`) or 3 (a case of its own for a hardware key) | accepted: the stop is said and named, and `r` signs again; the owner's decision of 2026-11-21 is that hardware keys get no case of their own now (`TestPausedHardwareKeyAsAnyKey`) |
| At the pause's first moment an answer applied just after it is judged by the paused minute, though its next read was scheduled 15 s on: if that read then hangs, the mark says its count is old 65 s after it, not 20 s | 2 | 2 | 3 | 12 | 1, risk 2 (the interval each read was scheduled at kept on its entry) | accepted: it takes a read that hangs in the second the pause begins |
| A signature that takes longer than 60 s at the keys (a person slow to answer an agent's prompt, or to touch a hardware key) fails, and every read stops until `r`, where before the reads waited for it | 2 | 3 | 1 | 6 | 1 (a longer deadline) | accepted: a person at the keys answers within a minute, and the stop says why |
| An alert that fires and ends within a gap of the reads (the pause, STALE, a sleep) is never counted nor rung: no read gives what fired before it | 2 | 5 | 5 | 50 | 3 (a read of what fired since, on the box) | accepted over the bar, by the owner's decision of 2026-11-20 (#576: no history of a gap); notify's channels still told it, and the mark says its count was old |
| Against a moteld older than the alerts read (a 404), the title bar says `alerts not known` (`alerts ?`) in the warning colour on every screen until ctrl-r, though the box refused nothing | 2 | 5 | 1 | 10 | 2 (a dim word of its own for a box that cannot say) | accepted: the decision of 2026-11-20 (#576, READS.md section 3): the box cannot say, and the mark never reads as none firing; `:alerts` says the 404 and why |
| While the box says it holds more alerts than it sends (`more_alerts`, past 500), every alert the watch has counted and the box no longer sends is kept as maybe firing until an answer without it, so the keys kept grow for as long as that lasts, and one not yet seen stays counted as new until a key | 2 | 2 | 3 | 12 | 2 | accepted: it takes an Alertmanager holding over 500 alerts, far past what motel posts; the count says `+` |
| For a person with app grants only, two alerts of one app that differ only by instance and begin at one evaluation (an app's rule over two paths) are one in the title bar's count and ring once: an app's alerts carry no instance, so their keys are the same. A viewer of the box, whose read carries it, counts two | 2 | 3 | 3 | 18 | 3 (the instance on an app's alerts: a wire field) | accepted: it takes two instances crossing at one evaluation; the app's screen lists both |
| For a person with app grants only, one app whose alerts read is refused, answered `unanswered` (the box could not read its Alertmanager) or not yet read (an app added or removed on the box, until the list is read again, at most a minute) turns the whole mark to `alerts not known` (or `alerts…`), hiding the other apps' known count, critical ones too | 2 | 3 | 3 | 18 | 2 (the known sum shown as old beside an app not known) | accepted: the mark never reads as a count it does not know; the apps' own screens show theirs |
| For a person with app grants only, on 16 apps or more (fewer not measured), the apps' rows are read later after a pause's first key, after a box is selected again in a run of several, and after a screen is opened or closed, since the statuses wait for the alerts due (#764). Measured on the fake clock at 16 to 40 apps: the last row is read up to 29 s after the key (12 s with the two in turn), 28 s (20 s) at 400 ms a read, and after two or ten minutes paused the last row stops saying stale by 28 s after it; after a return the last row is read by 31 s with no screen open (9 s) and by 89 s with the logs open (13 s), 30 s (16 s) and 75 s (20 s) at 400 ms a read, at 50 to 100 apps by 84 s (49 s) and 5 minutes (73 s), and may say stale until then; and in the four minutes after an app's screen, the logs or the metrics are opened a status is read up to 112 s past its interval (57 s), at 50 to 100 apps 210 s (96 s), no row stale | 2 | 5 | 1 | 10 | 3 (a budget that scales with the number of apps, #764) | accepted: a row says its age, and stale when it is; the alerts are what the title bar counts on every screen |
| For a person with app grants only, where the reads cannot all be made in time, more of the apps' rows say `stale` than if they took turns with the alerts, and some reads wait longer, since a status, or a logs read for lines left, lets the alerts ahead for two intervals (#764). On the fake clock, over 20 minutes at 2 s a read: 0.1 rows of 28 say `stale` on average and 3 at most on the apps screen, 4 and 9 with an app's screen open (none in turn); ctrl-r on the apps screen has every row read in 2m27s (1m39s), 3m49s at 40 apps (2m27s); and the logs of an app that writes faster than a read holds wait 4m44s at most at 40 apps (2m42s); after a box is selected again every status is read again, the last by 3m44s with no screen open (1m24s) and by 7m46s with the logs open (2m48s), and at 1 s a read by 1m53s (41 s) and 3m44s (1m2s); for a box left for 3 s every minute with an app's screen open, at 1 s a read, what a status waited before the box was left still counts, so it goes ahead of alerts already late: the count is old for 81 of 1,140 s at 28 apps and 194 at 40, 128 and 304 from a minute after the screen is opened (none, none, 1 and 64 were the wait begun again at each return, when at 2 s a read no status is read at all). With the logs open in a session slowed by four 429s, 5 rows of 16 say `stale` on average (2), 13 of 28 (14). At 1 s a read, after ten minutes on the apps screen with none opened, none does and the count is not old, at 16 to 100 apps (all the time from 20 apps); in the four minutes after an app's screen or the logs are opened or closed the count reads old for up to 149 s at 16 to 40 apps and 239 s at 60 and 100 (240 s), and after the logs are up to 8 rows say `stale`, 25 at 40 apps when opened two minutes after the start (none); and with nothing opened, from two minutes after the start to six, the count reads old for up to 45 s at 24 to 40 apps and 118 s at 60 and 100 (240 s) | 2 | 3 | 1 | 6 | 3 (more than one read at a time) | accepted: every row is read again, and one not read in time says so; the count is old there too |
| For a person with app grants only, with the logs of an app that always leaves lines open, each return to the box puts one logs read ahead of every alert and status: leaving it for 1 s and coming back for 1 s, again and again for 5 minutes at 1 s a read, 146 logs reads are made and no status nor alerts, and 16 rows of 16 say `stale` (#764) | 2 | 2 | 1 | 4 | 2 (one such read an interval) | accepted: it lasts while the person keeps moving, and the rows and the count say how old they are |
| `ChannelFailed` told to several channels is one alert in the title bar's count, but several identical rows on `:alerts` and in the box screen's count of what fires (the wire does not carry which channel each is), from a box whose moteld is older than `ChannelFailed`'s read-only copy, or from a newer one before that copy is held (vmalert's rules alone, while moteld was not running when the failure began) | 2 | 3 | 3 | 18 | 2 (the channel on the wire, a notify change) | accepted: the owner's decision of 2026-11-20 (#576); a newer moteld sends the read-only copy alone in their place (notify/DESIGN-notify.md, "Failed delivery"), which is what is left: an older box until it is upgraded, and the minutes before moteld's copy is held |
| On a box with the metrics package whose moteld was not running when a failure began, the TUI rings twice for it: once for vmalert's addressed rows, and again when moteld's read-only copy, from a start of its own, takes their place | 2 | 2 | 3 | 12 | 3 (a vmalert rule for the read-only copy, with a series motel pushes while a hold stands: notify/DESIGN-metrics.md, "ChannelFailed, a second source") | accepted: notify/DESIGN-notify.md's row; the row the read ends on is right |
| From a box older than `ChannelFailed`'s read-only copy, with the metrics package, one `ChannelFailed` often rings twice: vmalert's post carries the minute of its evaluation as its start, earlier than motel's, and Alertmanager moves the start it holds to it, a new alert to the watch (measured 2026-11-21) | 2 | 4 | 3 | 24 | — (the box's) | fixed on a newer box: its read carries the read-only copy, which has no vmalert rule, so its start never moves; an older box keeps it until upgraded |
| The box screen's alerts line counts an alert in a state the client does not know (none Alertmanager 0.28 has: `active`, `suppressed`, `unprocessed`) as firing, and marks the line as one that needs a look | 2 | 1 | 3 | 6 | 2 | accepted: `:alerts` says the state as not known, the box's word quoted; counting such a state apart is a fourth count on the line for a state no Alertmanager sends |
| A silence's matcher's label name is the box's text, unquoted, so a name that holds `" = "x", `, which Alertmanager 0.28 takes in a UTF-8 label name, reads on the `matches` row as one more matcher | 2 | 1 | 3 | 6 | 2 | accepted: only root (or the motel user) writes a silence past motel's own route, which takes no label name; the row is labelled and cut, and `y` shows the answer |
| When the box sends its alerts or silences cut at the cap (500, 200), the box screen's line counts those sent and does not say the box holds more; `:alerts` and `motel monitor alerts` do | 2 | 3 | 3 | 18 | 2 | accepted: the line points at `:alerts`, which says so; a box holding 500 alerts at once is far past what motel posts |
| The alerts screen's "the last read failed: …" sentence, which quotes the box's words in the client's sentence, is laid on rows as every screen's failure sentence is, so a quotation in it may go on at column 2 of a row, where an alert's head without a mark begins | 2 | 1 | 3 | 6 | 2 | accepted: as on every screen; the quotation is the client's, its runs of spaces collapsed, and the failure is the client's own sentence (a refusal's, a 5xx's) |
| The backups screen's lines of the box's are cut at the window's edge, the cut marked `…` (an advice at a line's end, `` `motel-backup drill`, as root, … ``, is cut at 80 columns): the screen scrolls up and down, not sideways | 2 | 5 | 1 | 10 | 3 | accepted: the cut is marked, and `y` shows the whole answer |
| A row stopped, throttled or in backoff with a deploy in flight can have the state's word cut from its strip at 80 columns, the deploy before it taking the room: when the row is stale or its last read failed (`1m old, stale: ` or `12s old, failed: ` before it), its name is near 20 characters, or its phase is a long one (`stopping_old`). Its mark and STATE still say it, on the row below the strip | 2 | 5 | 1 | 10 | 2 | accepted |
| Such a row's VERSION says only the version in flight (`stopped  → 9a1b2c3d4e5f`), so the table does not name the version that is stopped, throttled or in backoff, and the row can be read as the new version being the stopped one; the `→` marks it as on its way ("The TUI", below), and the strip and the app's screen name the stopped one | 2 | 4 | 3 | 24 | 1 (keep the running version in VERSION on these rows) | accepted over the bar, pending the owner (the skill's rule 4): VERSION said as a row in flight says it was the owner's chosen fix for #584's item 4 |
| While whoami lists a `logs` grant on an app and the box still refuses its logs read (403), the read held by that 403 is asked again at each whoami answer that follows it (whoami is asked again by the 403 itself, at most once a minute, else every 5 minutes): a refused read, and a Warn line in the box's journal (which the box writes at most once a minute for a person and an app), each time, for as long as the screen is open. It takes whoami and the logs route disagreeing about one key from one address, which neither does by design: whoami lists the grants that apply from the request's address | 2 | 2 | 1 | 4 | 2 (keep, for each refused app, whether whoami has since not listed the grant, and ask again only after that) | accepted, found by the fourth self-review round of the logs screen: the screen says the refusal and that ctrl-r asks again |
| A logs read the box answered busy (a `503` with its wait, `FailBusy`) counts as a failed read of its own (its misses), as a refusal does: a box that then stops answering is seen by that read's backoff from the count it reached (4 s, 8 s… instead of 2 s), and the read of another thing is not brought forward for it | 2 | 2 | 1 | 4 | 2 (a branch in `Done` for a busy answer) | accepted: the other reads see the outage at their own pace, and the title bar says it |
| The logs screen's footer is worked out at its frame, and each logs key when it is pressed, both from the session as it is then. A head says `ctrl-r asks again.` while the reads are neither stopped nor slowed by a 429 (`Engine.CanAskAgain`), so by the clock alone the hint can only appear, when a 429's wait ends: on a follow the box stopped with lines held, the head then grows by a row, and if that takes the lines' last row a key the frame listed does nothing until the next frame (a second at most). The other way, a key not listed that acts once, takes a 429 or a stop recorded between the frame and the key | 2 | 2 | 3 | 12 | 2, 2 (the frame's answer kept for the keys: a stored fact, as #662's third attempt was) | accepted: it takes a 429 on a follow the box stopped, a head one row from the page's foot, and a key in the second the hint changes; the next frame's footer is right |
| While every line held fits on the page, the logs screen's footer still lists `↑↓ scroll` and the scroll keys move nothing, as on a record's tail and the other screens when all fits | 2 | 5 | 1 | 10 | 2, 2 (the rows laid out counted against the page's; the full footer and its golden files change) | accepted: every line is in view, so nothing hidden is offered |
| While the logs screen follows its lines and holds no view, its footer still lists `End follow`, and End changes nothing: the rule above the lines already says `following` | 2 | 5 | 1 | 10 | 1, 2 (End offered only for a hold; the full footer and its golden files change) | accepted: End keeps the follow the rule names, and the full footer stays as #660 made it |
| Below the TUI's smallest window (60x16) the frame says only `window too small`, and the logs screen's keys still act on what it would show: k, ↑, PgUp and Home hold the view where nobody sees it, and `w` turns the wrap | 2 | 5 | 1 | 10 | 2 (a branch in every logs key for a window the TUI does not draw in) | accepted: the frame says the window is too small and what it needs; once it is large enough the rule says `held`, and End follows |
| After a read that stopped every read and `r`, a failure the logs screen said before the stop is said again until the next logs answer, 2 s or the read's wait | 2 | 2 | 3 | 12 | 1, 2 (forgetting it on a stop also cleared the failure of another opening's read) | accepted |
| The logs screen's tail after a skip (a follow more than the 5,000 lines it holds behind, `lines skipped`) leaves out each of its lines at or before the time of the newest line held, so a line of the journal's with that same microsecond, after the last one held, is not shown, nor one stamped earlier after a step of the box's clock back | 2 | 5 | 1 | 10 | 2 (keep the last line's text too, and match on both) | accepted: the skip's note says the lines between were not read, which these are among |
| After a wake from sleep, a frame drawn between a read's answer and its being applied (the clock's tick, between the reads' goroutine recording the read and the screen applying the answer) shows the answer from before the sleep with its age and without `stale`, for that frame alone: the engine clears the read's mark when it records the answer (#639) | 2 | 2 | 3 | 12 | 3 (clear the mark where the answer is applied, on the screen's goroutine, through an engine call) | accepted: the age beside it is the old one, and the answer is applied in the next frame. The apps rows were so before |
| After a wake, a list kept beside a 403 or a 404 is shown with its age and no `stale` (`list as of 14:00:00 UTC, 1h ago · the last read failed`): its read is held by the refusal, and a held read is not marked (`Engine.Woke`). A whoami kept beside one is asked again by the wake itself, which lifts its hold, so who am I's crumb says `stale` until that read is refused again, and then its age alone (`1m ago · stale`, then `1m ago`); that crumb never says the read failed, but the title bar (`whoami failed`) and the screen's last line do (#639) | 2 | 3 | 1 | 6 | 1, 2 (mark a held read whose answer is kept) | accepted: it takes a refusal on those routes, and the failure is said on the screen in the warning colour, the list's on its line, whoami's at the screen's foot and in the title bar: red and named (the rule's single fault) |
| After a wake, an app's alerts or a series can keep `stale` beside an answer applied after the wake (`alerts      as of 0s ago · stale · 2 held`) until that read's next turn: when the screen closes between `drive`'s look at the read's context (`run.go`) and `Done`'s early return for a shown-only read dropped in flight, the answer is applied and the mark stays. The mechanism is main's; the word is #639's | 2 | 2 | 3 | 12 | 2 (clear the mark where such an answer is applied) | accepted: a window between two statements, after a wake, with the screen closed in it |
| `TestTemplatesAreTheExamples` (`internal/template`) and `TestTemplatesEmbedEveryFile` (`examples/templates_test.go`) ask git which files each example holds, and in a git worktree run through `make test` git cannot read the checkout from the container (the worktree's `.git` names a directory outside the `.:/src` mount): both fail, naming `git ls-files` and its exit status 128. CI's plain checkout is not concerned | 2 | 5 | 1 | 10 | 2 (compare with the checkout's own modes when git cannot read it: a second source of truth), risk 2 | accepted: red and named; mounting the main checkout's `.git` at its own path makes it pass. Found by the Fable review of `motel template` |
| With `COLORTERM=truecolor`, or `TCELL_TRUECOLOR` set to anything but `disable`, and `TERM` not `xterm-256color`, the first of the TUI's parallel tests to open a terminal screen has tcell's `LookupTerminfo` write to the entry every such test is given, and the race detector reports it: on nearly every run of those tests alone with the host's Go, seldom on a run of the whole package. `make test`'s container sets neither variable | 2 | 5 | 1 | 10 | 1 (one lookup, kept), risk 2 | accepted: red and named, and outside `make test` only. Run them with `make test`, or unset the two variables |
| `motel template`'s branch for a write that fails after the first one (exit 1, the directory holds part of the template) has no test: as root, which the tests run as in CI, no permission makes a later write fail | 2 | 3 | 1 | 6 | 2 (a seam in `template.Write` to fail a chosen write), risk 2 | accepted: the error is the system's, named with the path, and the branch is three lines. Found by the Fable review of `motel template` |
| When `<dir>` did not exist and the first write into it fails (a quota, a read-only mount below it), `motel template` exits 2, "nothing written", and leaves `<dir>`, with any parents it made, behind empty; when directories went in before it (node's `.github/workflows`), it exits 1, saying `<dir>` holds part of the template | 2 | 3 | 1 | 6 | 2 (remove what it made when no file went in), risk 2 | accepted: red and named, and a run again writes into the empty directory. Found by the second review of `motel template` |
| The examples' `all:` patterns embed every file under their directories on disk, tracked or not, so a client built from a checkout holding a file git does not (an `.age` file made while trying `examples/box`, a `.DS_Store`) writes that file into every template it makes | 2 | 2 | 1 | 4 | 2 (name each file in the patterns), risk 2 | accepted: a release builds from a clean checkout, and in such a checkout `TestTemplatesAreTheExamples` fails, naming the file. Found by both reviews of `motel template` |
| A change of a file's mode alone in git (`git update-index --chmod=-x examples/box/bin/check`) leaves `TestTemplatesAreTheExamples` cached as passing: Go's test cache sees nothing outside `client/`, and the client's build is unchanged; `TestTemplatesEmbedEveryFile` runs again but compares names. Until the client's build next changes, `motel template` writes the old mode, and the next run of the test, or any with `-count=1`, fails naming the file and `Executable` | 2 | 2 | 1 | 4 | 2 (the examples test also reads `Executable` from embed.go and compares it with git's modes), risk 1 | accepted: a script whose bit is lost fails loudly, `permission denied`, and the test names it at the next change of the client. Found by the final review of `motel template` |
| Until a release after v0.8.1 is out, `docs/first-deploy.md` step 3 begins with `motel template box ./boxes`, which the latest release's client does not have: it exits 2, `unknown command "template" for "motel"`. The page's list of what is needed says no release up to v0.8.1 has it, and the step gives the template repository as the other way | 2 | 5 | 1 | 10 | 1 (text), risk 2 | accepted: it lasts until the next release. Found by the third review of `motel template` |
| While `all` is in front the engine seats a box as one of all the boxes (`SeatAll`). For a person with app grants on 19 apps or more, a change of the cycle the apps' alerts are read in can then read the count old: the first reads after it spend the bucket of 30, or find it spent. The longest seen for each, on a fake clock at 10, 18, 25, 28, 35 and 40 apps, reads answered at once or in 200 ms: seated so again after 20 s on the box, 21 s (167 of 1,008 moves, none at 18 apps or fewer), after a minute 12 s (127), after five minutes 10 s (8), and after 20 s on another box 1 s (6, at 35 apps); seated so 5 s to a minute after the start, 12 s, and 14 s at 38 apps; the list's first or second change after the start, 14 s, at 35 and 40 apps; refused alerts allowed again, 22 s; and after a 429's wait has ended, 53 s, in 416 of 432 runs, at 10 apps too (11 s). The count reads fresh again by itself within 1m50s of the change; refused alerts that wait for their own turn, up to 5 minutes, read it old for 1 s more then (2 of 84 runs, at 40 apps). The box selected after a time seated so read none old in 4,032 moves; at 1 s a read it can, for up to 101 s at 40 apps after five minutes. Enter on a list under `all` and esc back make the same moves: six pairs in a row on one box's apps, 15 runs at each number of apps (2, 5 or 15 s on the app and 1, 2 or 3 s on the list after each, reads answered at once, then two minutes on the list), read the count old in none at 10 apps, for 1 s in one run at 20, for 2 s at a time at most in 4 at 30, and in all 15 at 40, for 24 s at a time at most | 2 | 5 | 3 | 30 | 3 (a budget that scales with the number of apps), risk 2 | accepted by the owner on 2026-12-23, as a known fault: the count says it is old, and reads fresh again by itself. Found in phase 2's PR 2A; #764 |
| On the row of boxes, after one read of a box's list of apps that got no answer, or a moment in which the box answered nothing, the box keeps `?` after it answers again until its list is next read: the whole minute after a read that failed alone, up to a minute after a silence. The list is read every minute, and one whose newest read failed counts as old. The count of alerts can hold the `?` alone too: on a box not in front up to a minute (after a silence of 20 s, on a fake clock, 54 s on average with 5 app grants, 58 s at most), on the box in front up to about half a minute; that was so before the row drew the list's marks | 2 | 3 | 3 | 18 | 2 (the list asked again sooner once the box answers), risk 2 | accepted by the owner on 2026-12-23, connections taken to be stable. The list asked again sooner was built and measured on a fake clock, and has the count of alerts read old for longer in other cases: where the list alone hangs, 261 s of the first ten minutes under `all` with app grants on 40 apps (211 s without), and, with the sooner reads kept to a list that fails quickly, on a line that drops about every 2.5 minutes, 414 s of an hour for a viewer of a box not in front (271 s without). Found while building phase 2's PR 2C2 |
| On the row of boxes, after one 403 or 404 to a box's list of apps, the box keeps `?`, whatever its list would say, until ctrl-r is pressed on the list of boxes or on that box's list of apps (on its other screens ctrl-r asks for what they show): the read is held as any other so answered, and a fresh whoami does not ask it again, as it does the alerts (`Session.follow`). moteld never refuses the list alone: it came with whoami (v0.8.0), every verified person may read both, a key not verified gets a plain 404 on every read, which stops them all, and a moteld that is starting gives a 503 or no answer, after which the list is asked again. So it takes something in front of the box, a proxy or a CDN, that answers the list's path with a 403, or a 404 with a JSON error, and later lets it through | 2 | 2 | 3 | 12 | 2 (in a run of several boxes the list never held), risk 2 | accepted by the owner on 2026-12-23. The list asked again each minute was built and measured: whoami has then to be asked at its first refusal, for the title bar to say as soon as today that a key is refused altogether, and two of the fixes that needed brought in another fault. Found by the first self-review of phase 2's PR 2C2 |
| The list of boxes measures each box's whole YOU at every frame though it draws no more than the column holds, so many roles make a frame slow: with ten boxes, 5 ms at 50 roles on each, 16 ms at 200, 73 ms at 1,000 and 1.6 s at 20,000 (measured 2026-12-23) | 2 | 1 | 3 | 6 | 2 (the roles' text bounded before it is measured) | accepted: a role is held on one app, and nobody holds a thousand on a box; a box that sends 20,000 untruly slows the screen of a person who chose to read it |
| In a run of several boxes, for a person with app grants only, with one app's critical alert firing and another app's alerts refused, the title bar says `0+ firing` and the box has `?`, while the list of every box's alerts has the `✖` row and counts `1 firing`. The same for some seconds after the start, while some of that box's apps' alerts are still to be read: the box has `…`, and the title says `alerts…` while no box has all its alerts read, and `0+ firing` once another box has and none of its fires | 2 | 2 | 3 | 12 | 2 (`Total` and the box's count add up the parts that are known), risk 2 | accepted: the title's count is a least one and says that there may be more, and the line above the list says that the box is in part. motel does not refuse one app's alerts alone: a grant changes and a read falls between |
| In a run of several boxes, a box that answers as another key or another box at the very moment `enter` is pressed on its row under `all`: `esc` from its stop screen can then put back the screens, the filter and the cursors that box had before it answered so, which are otherwise forgotten, or an app opened by hand there after `r` says `esc to all`, and `esc` goes to the list. The footer and `esc` agree in both, and no answer comes back with the screens | 2 | 2 | 3 | 12 | 2 (the stop looked at again once the box is in front), risk 2 | accepted: the answer has to be recorded in the microseconds between two looks at the box in one key press, and no test can make it so |
| A frame of the list of every box's alerts is slow with very many of them: a whole frame, laid and drawn, took 3.3 ms at 24 alerts over 6 boxes, 11 ms at 240 and 53 ms at 1,600, in a window of 120x40, without the race detector, in an arm64 virtual machine of 7 cores on an Apple computer (measured 2026-12-24) | 2 | 2 | 1 | 4 | 2 (only the rows in view laid), risk 2 | accepted: no box has that many alerts but for a fault that raises them, and the list says how many there are |
| In a run of several boxes, `c` or `y` opened on a row of the list of every box's alerts stays of the read that row came from until it is closed. Where the person's role on that box changes meanwhile between one on the box and app grants only, or the app is listed no more, that read is made no more: `y` keeps the last answer, with the date and time it came, `ctrl-r` does not make it newer, and `c`'s command may be one the box now refuses, naming why. Where a read of the app's status is refused, its alerts are dropped with it, and `y` says `no answer yet to show` until their next read. On any of the four lists, an answer that turns old while its overlay is open is not said to be old until the overlay is closed and opened again on the row. Where a box answers about another key, `c` pressed in the milliseconds between that answer's end and its being applied gives the command of the app's alerts for a row of the box's: it runs and lists that app's alerts alone, or is refused where the alert is of no app. The role's change is run, in `TestOverlayOfARow`, an answer turning old in `TestOverlaySaysOld`, and the last case with its order forced; the rest is read in the code | 2 | 2 (the role, the list or the box's answers change, while the overlay is open; 1 for the last case) | 3 | 12 | 2 (the overlay closed, or a line in it that says so), risk 1 | accepted: an overlay keeps the read it was opened with, as the spec of these lists has it, the date and time of the answer stay true, and the list behind it says that the row is old or gone |
| After a 403 to a box's backups the read is held until ctrl-r, on the box's own screens and on the list of every box's backups, also once the role is given back, though the box's alerts then resume by themselves: on that list the row says `refused` and `403: ctrl-r asks again` until ctrl-r there | 2 | 4 | 1 | 8 | 2 (the read asked again when whoami next lists the role, as the alerts are), risk 2 | accepted by the owner on 2026-12-24: the row names the cause and the key |
| A 403 to a box's backups while the list of every box's is in front has the list of boxes say `refused` under STATE, and the row of boxes `?` where no alert of that box fires, until the box next answers any read: whoami, which the 403 asks at once unless it answered within the last minute, or else its alerts, 15 s at most at the keys. Not in a pause. Once for each such 403, since the read is then held | 2 | 4 | 1 | 8 | 2 (a refusal of this read alone left out of the box's state, as its 404 is), risk 2 | accepted: the box did refuse a read, the list of backups names it, and it ends by itself |
| On the list of every box's backups, FRESH and OLDEST of a box that is `not healthy` are its figures as it sent them. Where the box's own problem is that it cannot list the repository, or that no run has finished, they can read better than the box stands behind | 2 | 3 | 1 | 6 | 2 (the figures left out for a problem of the box's), risk 2 | accepted by the owner with the list's spec, 2026-12-24: the row says `not healthy`, and `the box` under LOOK AT |
| A box whose backups read hangs has its alerts delayed while the list of every box's backups is in front, since a box is read one request at a time. Over an hour on a fake clock with every such read hanging 10 s, the count of alerts read old 6.1% of the time and the title did not count the box as answering 8.3% of it; at 30 s, the client's limit, 26.9% and 28.6%; at 2 s, the most the box lets its look take, 0% | 2 | 2 | 1 | 4 | 3 (a second request at once to one box), risk 2 | accepted by the owner with the list's spec, 2026-12-24: the screen says old and `waiting`, and the box's own backups screen has the same (6.2% and 28.0%) |
| On the list of every box's backups, one read dropped by the connection leaves the row old until the next, 60 s later | 2 | 4 | 1 | 8 | 2 (the read asked again sooner), risk 2 | accepted by the owner with the list's spec, 2026-12-24: the row says that it is old, and ends correct by itself; the count of alerts is not made old by it |
| In a window too small for the screen, `/` on a list of apps and what is typed after it change its filter unseen, on a box's own list and on the list of every box's | 2 | 5 | 1 | 10 | 2 (the keys that open a line held off there), risk 2 | accepted: once the window is large enough the open line shows what was typed, and the crumb how many apps of all are shown |

Owed, from the reviews of the TUI's first part (#558; scored there), of
their fixes, and of its second part; the others are fixed:

| Owed | S | O | D | Score | Size of a fix | Outcome |
|---|---|---|---|---|---|---|
| Two names over 20 characters that differ only in their middle are shown longer until they differ, which takes the room of LAST DEPLOY, then VERSION, on every row (in an app's deploys, two such versions take every column's room but RESULT's and FINISHED's; in the backups table two such apps every column's but RESULT's). Where the width cannot hold the part that differs beside the widest STATE (with `running · 12s`, from 45 characters at 60 columns, none at 80; with `not deployed · stale`, from 38 at 60, 58 at 80) they are shown alike, and enter on one may open the other (at 80 columns its crumb then names it; at 60 the crumb is cut before the place they differ). The list tests name such pairs as alike, so a change either way fails them | 2 | 5 | 3 | 30 | 3 | the owner's call: over the bar, and no cut within the width tells every such pair apart |
| Wherever LAST DEPLOY gives way, a row deploying over a failed newest record (marked `⟳`, its strip line the deploy, #584) has nothing on the apps screen saying the deploy failed. LAST DEPLOY is the first column to give way (the owner's decision of 2026-12-19, phase 0): for the demo's names at 60 to 62 columns, and with every name shown in 20 cells or less up to 74 at most; never for short names (`blog` shows `failed` at 60); from 75 columns on only beside a name shown wider than 20 cells (two names told apart only at 40 cells at 80x24, two 63-character names alike but for their middle at 100x24). The crumb still counts the row as needing a look | 2 | 5 | 3 | 30 | 2 (the strip carries the failure: tried as phase 0's F2 fix, it failed where another reason's line comes first and where the row's long name cuts it, G1 and G2; or LAST DEPLOY kept while such a row exists) | accepted over the bar by the owner on 2026-12-19, at 60 columns; extended to 79 the same day (finding 4.1); extended on 2026-12-20, after the second final reading of phase 0's PR A (G1, G2), to every width where LAST DEPLOY gives way, and the strip change (F2's fix) taken back. The count still says the row needs a look, and the app's screen (enter) shows the failure |
| Where the backups table is wider than the window it drops LATELY, then RESTORE PROVEN: RESTORE PROVEN under 68 columns for the demo's apps, under 83 for a 15-character app beside `not attempted`, more with a longer app name or wider cells (phase 0's give-way order), so a row marked `▲` for a restore never proven has nothing on its row saying why | 2 | 5 | 1 | 10 | 2 (RESTORE PROVEN later in the order) | accepted: the screen's `▲ problem` line under the table names the app and the restore not proven |
| LAST DEPLOY at its floor of 16 cuts an age ahead of the laptop's clock (`failed    2m fro…`), when the box's clock is ahead of the laptop's and the newest deploy finished within that gap | 2 | 3 | 1 | 6 | 2 (a floor taken from the cells is a new branch; a higher fixed floor drops the column sooner for every row) | accepted: the result and the number show, the cut is marked, and the app's screen gives the time whole |
| The title bar's name, roles and release are whoami's last answer, shown beside the freshness of the newest answer to any read: while whoami answers (every 5 minutes) they can be up to 5 minutes older than that word says, unmarked. While its newest read has failed, the title bar says so and the answer's age before it (below) | 2 | 5 | 3 | 30 | 2 | the owner's call: over the bar; whoami's schedule is the owner's, and who am I shows the answer under its own age |
| Between reads nothing is waited for, so after a box stops answering the title bar says `live`, its age growing, until 5 s into the first read made after it (from the end of its signature, when it signs a token; then `waiting`, as "The rate" under "## The TUI" below says): for the time to the next read due and 5 s more, as long as between two reads of a box that answers and 5 s. Measured on the fake clock: 7 s on an app's screen (its read every 5 s: at most 10 s), 14 s on the apps screen with one app and refusals that come 10 s late (its app read every 30 s: at most 35 s), at most 65 s on an apps screen with no app (the list every 60 s); with more apps their reads are spread over the cycle and it is shorter | 2 | 4 | 3 | 24 | 3 (a read made only to see that the box answers, when nothing else is due: a new schedule, and requests against the rate) | the owner's call: over the bar, and closing it costs requests, which this change was held not to add; the age beside the word is never more than 5 s past what the same screen shows of a box that answers |
| `motel logs` prints each line whole after its time, and a terminal wraps a line wider than itself: an app that writes a line padded to the reader's width, with a time and text after the padding (a request it logs, with what a client sent in it), has that text begin a row of its own, where it reads as a line of its own, or as one of the client's dividers (`-- 2026-11-21 UTC, release v43 --`, a gap). The same mechanism as the accepted row on a labelled value's runs of spaces, scored there at occurrence 1; scored here at 5, since an app's line holds what anyone who reaches it may send | 2 | 5 | 3 | 30 | 3 (a layout that knows the terminal's width and indents a line's continuation rows past the time, so that no row of the app's begins at the left edge) | the owner's call: over the bar, and the fix is a new layout; in a pipe or a file no line wraps, and `--json` holds each line whole. Found while building `motel logs` |
| After a wake from sleep the logs screen's crumb says its newest answer's age and not `stale`, as every other screen's crumb now does (#639): the engine marks the logs read too, and nothing shows it | 2 | 5 | 3 | 30 | 1 (`LogsAsOf` says `Session.stale` beside the age), risk 2 | owed: left out of #639, since its crumb has rules of its own, #662 is about that screen and #667 changes its files; for the change that settles that crumb |
| After a sleep longer than 30 s but shorter than the watch's interval and 5 s (for a person with app grants only, the apps' alerts are read at the statuses' interval, never under 30 s: 31 to 35 s up to about 19 apps, to 53 s with 30 apps (an interval of 48 s), to 5m22s with 200 (5m17s); up to 65 s while paused), the title bar's firing count is not marked old (`✖ 3?`) though the alerts reads behind it are marked stale on the screens that show them: `Firing.Old` judges an answer by its age alone (#639) | 2 | 3 | 3 | 18 | 1 (`Old` also when `Engine.Woke` says the watch's read is marked), risk 2 | owed: a single fault, so fixed by the rule, but #639 leaves the title bar's mark as it is (its rule is #576's); for a change of the mark's own |
| After a wake, an answer to a read that was in flight when the machine slept clears `stale`, though it may be from before the sleep, and it is shown as of when it came, with no `stale`, until that read's next turn (but the backups' answer, when its read took over 30 s by the clock, is dated by when it was asked for, and the list of every box's draws it old until the next): the open app's status 5 s; an app's alerts on its screen 15 s (the box's alerts under a viewer's watch 15 s); the box, its backups, alerts and rules, an app's rules and a series 30 s (the backups 60 s while the list of every box's is in front); another app's status and alerts their cycle, 30 s or more with many apps; the list and who am I 60 s (whoami 5 minutes off its screen, and the wake's ask of whoami, the list and the open app's status is put back to that turn when that read was the one in flight). The apps rows were so before; #639 makes it every screen's | 2 | 3 | 3 | 18 | 3 (a new state, the wake's time, to keep the mark for an answer to a read taken before it, and a re-ask of that read; the one tried in #639 brought in faults in both) | owed: a single fault, so fixed by the rule; the fix tried in #639 brought in faults two reviews found, and was taken out by the owner's decision. #688, which first asks whether it happens on a real suspend |
| After a wake, a fresh answer can be shown as `stale` for up to its read's interval: the wake is seen only at the next tick of the clock, up to 1 s after the machine resumes (`Tick`), and a read taken and answered before that tick is marked by it (`wakeLocked`) and keeps the word until its next turn. Forced on the fake clock: `:box … as of 14:15:20 UTC · 0s ago · stale` for 30 s after a 2-minute sleep; 30 s for the backups, the box's rules, an app's rules and the metrics, 5 s for an app's status, 1 s for who am I, 15 s for `:alerts` after a 1-hour sleep. It takes an answer inside that sub-second window, so a network up at once; after a sleep past the 10-minute pause only whoami and the watch's reads are taken before the tick. The apps rows were so before; #639 makes it every screen's. Not run on a real suspend | 2 | 3 | 3 | 18 | 3 (the wake seen before the reads resume, or the reads in that window kept unmarked) | owed: a single fault, so fixed by the rule; the owner has said no more engine changes in #639. #688, with the row above |
| A fresh answer about the backups whose read took over 30 s with no sleep is dated by when it was asked for, so too early, and on the list of every box's backups its row reads old until the next read, about 60 s later (58 s measured on the fake clock). It takes a key slow to sign, a wait behind other boxes' signatures, the clock set on by over 30 s during the read, or a terminal whose output stalled (ctrl-s, a stuck ssh) while the answer waited to be applied. Such an answer may be from before a sleep, and is dated so for that | 2 | 4 | 3 | 24 | 3 (a sleep told apart from a slow read), risk 2 | owed: fixed by the rule; it ends by itself at the next read, but the row does not name the cause. #688, with the two rows above. Found by the second reading of the list's rows |
| For a person with app grants only, after a wake from sleep the title bar's count reads old for up to half a cycle or so, the apps' alerts being spread over it again, and longer when an app was added on the box while the TUI was paused before the sleep: the wake gives its status, never asked, a place in the cycle too (`wakeLocked`), and every app's alerts wait until that status is read. On the fake clock, an app added in a pause, an hour's sleep and a key at the wake: old for up to 34 s at 16 apps (12 s with none added), 84 s at 40 (28 s) and 126 s at 60 (41 s) | 2 | 5 | 3 | 30 | 1 (the wake leaves a status never asked due), risk 2 | owed: the wake's placing predates #764's change, and is left out of it; for a change of the wake's own. Found by the second final reading of #764's change |
| In a run of several boxes, for a person with app grants only, a box selected for the first time can read its count old while its rows fill: its apps' alerts have been read, its statuses never, and every status goes before any alerts. On the fake clock, selected after 5 minutes: old for 5 s at 40 apps and 27 s at 60 (40 s when selected after 2 minutes), none up to 28; at 400 ms a read for 2 s at 16 apps, 3 s at 18, 4 s at 20, 9 s at 28, 14 s at 40 and 28 s at 60 (40 s after 2 minutes). Selected 1 to 10 s after the start, the count is not known for up to 33 s at 40 apps (34 s at 400 ms a read), its alerts not read yet | 2 | 5 | 3 | 30 | 3 (a budget that scales with the number of apps) | owed: #764, with the bucket's size; the owner's decision of 2026-12-23 keeps the rows first, as the phase 2 spec's table has them |
| In a run of several boxes, for a person with app grants only, the count can read old after a box left with the logs open is selected again, most often where the logs were opened shortly before it was left. On the fake clock, the logs opened 10 s to 5 minutes before, away 5 s to 2 minutes, answers at once, 1,800 returns at each even number of apps from 16 to 40 but 18: old after 89 at 28 apps (12 s at most), 12 at 34 (14 s) and 49 at 38 (27 s), none at the others. Odd numbers have it too: 9 at 27 and 6 at 33. Above 40 apps, 624 returns at each number, away up to 10 minutes: 91 at 43 (38 s), 28 at 44 (30 s), 2 at 45 and 1 at 48 (1 s), 3 at 52 (1 s), 122 at 56 (32 s) and 134 at 60 (49 s), none at 41, 42, 46 and 50; so it does not rise steadily with the number of apps. At 60, by how long the logs were open: 9 of 104 after 10 s (14 s at most), 44 after 30 s (45 s), 50 after a minute (49 s), 28 after 95 s (29 s), none after 2m30s and 3 after 5 minutes (4 s). At 400 ms a read, none at 16, 28, 40, 46 and 52 apps, and 110 of 624 at 60 (31 s). It was so before the alerts' places were laid again when a box is left: fewer returns read old now (150 of 21,600 at 16 to 40 apps, 381 before), and the longest is longer at 34 apps (8 s before), 38 (25 s), 43 (24 s) and 44 (27 s) and, with the logs opened a minute before, at 60 (19 s; 9 s at 400 ms). The count of a box while it is not selected can read old too: at 40 apps, the logs opened a minute before it is left, for up to 10 s in 8 of 15 walks, the same before | 2 | 5 | 3 | 30 | 3 (a budget that scales with the number of apps), risk 2 | owed: #764; the cause is not traced (it needs the leave: none with the box never left) |
| On the apps tab, where the width folds AGE into STATE, the last column can come and go as a fresh row's age gains a digit: `running · 9s` becomes `running · 10s`, the table needs a cell more, and LAST DEPLOY, MEM, OF CAP or 5xx is not drawn until the next read, 10 s of each 30 with it and 20 without. At 27 of 976 pairs of a set of apps and a width from 60 to 120 | 2 | 5 | 3 | 30 | 2 (room for two digits of age kept in STATE), risk 2 | owed: older than phase 2's PR 2C4, whose second final reading found it; the fix changes which columns are drawn at those widths, so for a change of its own |
| In a run of several boxes, on a box older than v0.8.0 (its list of apps says nothing of how each app is), the list of every box's apps says an app's state is old before the list of boxes does. For an app whose status was read before `all` came to the front, which that box's own list of apps does for each app, as opening one does: while that status is between 65 s and 120 s old, its row there says `✖? stopped?`, and its box's row and the row of boxes have a plain `✖`, with a `?` for LOOK | 2 | 5 | 3 | 30 | 1 (`LookAt` takes a status as old at 65 s where nothing newer is known), risk 2 | accepted by the owner on 2026-12-24: the fix changes when the mark of the box goes, on the list of boxes and on the row of boxes, so for a change of its own |
| On such a box a row of the list of every box's apps, and the count and its box's mark with it, can go from old to known with nothing read of that app. An app's screen left open as `all` came to the front: its status counts as old 21 s after it was read, by the pace of an open app; at 30 s another app of that box is opened, and `all` brought back; the first is by then an app like the others, so the same status counts as known again until it is 66 s old: `✖? stopped?`, then `✖ stopped`, then old again | 2 | 5 | 3 | 30 | 2 (`LookAt` and `Engine.Row` keep the age a status was judged by), risk 2 | accepted by the owner on 2026-12-24: the list of boxes has it too, from before there was a list of every box's apps; for a change of its own |
| At 60 columns a crumb that says both `stale` and `the last read failed` (a read failed after a wake) takes the row: `as of 14:12:40 UTC · 46s ago · stale · the last read failed` is 59 cells, and below a tab's first screen (where the left side is empty) the path on its left is not drawn until the read answers. Before #639 the failure alone left 8 cells of it | 2 | 3 | 3 | 18 | 2 (a shorter right side when the row cannot hold the name too) | owed: #639 leaves the crumb's layout as it is; the word is never what is cut. For a change of the crumb's own |
| For a person with app grants only, on 50 apps or more, the title bar's count can read old in the minutes after a screen is closed, while the box answers every read: on the fake clock at 50 to 100 apps, for up to 45 s after the logs are closed (14 of 40 closings; all 40, up to 146 s, with the two in turn) and up to 3 s after an app's screen is (2 of 40), and for 1 s with the logs open at 60 (none of 6,000 openings and closings at 16 to 40): the alerts that come due together then are more than the rate reads in the 5 s they have | 2 | 5 | 3 | 30 | 3 (a budget that scales with the number of apps), risk 2 | owed: #764, where the bucket's size waits for the owner |
| In a run of several boxes, for a person with app grants only, `ctrl-r` on the list of boxes can make a box's count read old for a while: it asks for the alerts of every app at once, the first 30 reads are made at once and the rest at 1.5 a second. On the fake clock, answers at once: one press, none old at 20 to 40 apps, and at 60 old in 41 of 45 presses, for 29 s at most; pressed each second for a minute, old for 4 s at most at 20 and 25 apps, 12 s at 40 and 40 s at 60. `ctrl-r` on that box's own apps tab does it too: 28 s for one press at 60 apps, and pressed each second for a minute 61 s at 20 apps, 75 s at 25, 101 s at 40 and 132 s at 60 | 2 | 5 | 3 | 30 | 3 (a budget that scales with the number of apps), risk 2 | owed: #764, with the bucket's size; reading the oldest first, tried, still leaves it old for 20 s after one press at 60 apps, and would change what one box reads |
| For a person with app grants only, when the reads of the apps' statuses, or of their alerts, get no answer (a 5xx on that route alone) and every other read is answered, the title bar says at times that the box does not answer: two of the failing reads one after the other, with nothing else due between them, begin a run of no answer. On the fake clock at 28 apps, the mean of 20 starts: 15 minutes of 60 with the statuses' route down (34 before #764's change), 26 s at a time at most (39 s), and under a minute with the alerts' (35), 9 minutes in the worst start; at 40 apps 2 minutes with the statuses' (12), 38 s at a time at most (8 s); a minute at 16, where one spell after a pause can last 1m1s (9 s before). In the hour after a box is selected again in a run of several, the route having failed while it was not, the mean of 10 returns at 28 apps: 27 minutes with the statuses' (38 before) and 17 with the alerts' (36), 34 s at a time at most | 2 | 3 | 3 | 18 | 2 (a run begun only by reads of two kinds), risk 2 | owed: a single fault, so fixed by the rule; it needs a change to the run of no answer, which tells a box that is down, so a change of its own. Found by the reviews of #764's change |
| A FIFO where git reads a repository's own files, such as one named by `include.path` or `includeIf.….path` in its config, or as its `.git/config`, `.git/HEAD` or `.git/commondir`, hangs the `git rev-parse --show-toplevel` the client runs (`local.BoxRepo`) when the box or the key is left for the repository to say: a command run inside such a repository (an unpacked archive carrying its own `.git`) waits, saying nothing, until ctrl-c. That interrupt is then read as no box repository: `motel key` prints the default file's key and exits 0 (that effect alone S 3, O 2, D 3, 18). Naming the box (an app URL, `--box`, `MOTEL_BOX` or `MOTEL_URL`) and the key (`--key` or `MOTEL_KEY`) passes by it | 2 | 5 | 5 | 50 | 2 (a deadline on each git call of the box and key lookups, and a refusal that names it and tells a wait that was ended from no repository), risk 1 | owed: pre-existing, found by the reviews of #724, #726 and #729; for a change of its own, with a test of a FIFO in more than one of those places |
| When the repository's top cannot be read (`os.ReadDir` fails, at mode 0311 say), the box and key lookups read it as no box repository, saying nothing: `motel key` prints the default file's key where git's `user.signingkey` is taken in the same repository when it can be read, and a command with no box named says to name the box | 2 | 5 | 3 | 30 | 2 (`BoxRepo` tells a top it could not read from no repository, and the lookups refuse, naming it), risk 2 | owed: pre-existing, and back with the revert of #724, which refused it; found by the reviews of #729; not built there, since the owner chose to go back whole. For a change of its own |
| A command run inside a box's directory that is a link at the repository's top (`a.example.com -> /elsewhere/a`, or `-> real/a` inside the repository) is not taken as inside that box: it says `name the box: --box deploy.example.com, MOTEL_BOX, or run inside the box repository` to a shell that is inside it, exit 2 (run on a scratch repository). `local.BoxRepo` resolves the directory's links before it compares it with the top | 2 | 5 | 3 | 30 | 2 (compare the directory as the shell names it, before its links are resolved), risk 2 | owed: pre-existing, found while building #734; for a change of the box lookup's own |
| A signature cut short (its read dropped by leaving its screen, or the TUI's minute ended) kills ssh-keygen alone, so a hardware key's helper may still hold its request for a touch: the box's next request (the next read, within seconds, where the read was dropped; `r`, where the minute ended), or in a run of several boxes the next box's, to which the turn passes at once, can then reach the key while it waits, or a touch goes to the dead request and a second is asked | 2 | 5 | 3 | 30 | 2 (kill ssh-keygen's process group while it is not yet reaped), risk 2 | owed, by the owner's decision of 2026-12-13: it can be checked only with a hardware key, and the group kill drew a fault in two reviews running (a finished signature thrown away when the cancel met a reaped program; a kill that could reach an unrelated process if pids wrapped round). For a change of its own, made by someone with a hardware key to run it. Found by the outside review of #735 |
| Two alerts of a box that agree in name, app, instance, severity and start are taken for one by the title bar's count and its bell, and by the list of every box's alerts (`alertKey`), which shows the first one's summary. That is so where they differ only in a label the box does not send with an alert: two of a box's channels that start failing in one scrape, of one kind or two, each raise a `ChannelFailed`, and the count is 1. The box's alerts screen and `motel monitor alerts` list both | 3 | 3 | 3 | 27 | 2 (risk 2), on the box: it could send the failing channel as the alert's instance. The summary cannot tell two alerts apart: a rule's holds its present value, so an alert would be new, and ring, each time that changes | accepted by the owner on 2026-12-24, who decided against the change on the box (#584) |
| Two names written in characters two cells wide (Chinese or Japanese, say) that differ at their end alone are shown alike where they are wider than their column: a name is cut in its middle to as many characters as the column has cells (`ShownNames`), and then at its end to the cells themselves (`layList`), so the end that tells the two apart goes. The cell has `…` twice. Hosts, app names and versions are ASCII, so it is the list of every box's alerts that can hold such names, in ALERT and ON: two alerts on two paths, say | 2 | 5 | 3 | 30 | 2 (risk 2): `ShownNames` counting cells, which changes every table that cuts a name in its middle, so in a pull request of its own | accepted by the owner on 2026-12-24 |
| While a refused or mistyped `:` word has its sentence on the crumb's row, until the next key, nothing says that a list with rows is filtered: the count, `2 of 18 apps`, is on that row, and so is how many apps need a look. That is so on the list of every box's apps and on a box's own list of apps. Where the filter hides every row the page itself says so | 2 | 5 | 3 | 30 | 2 (the count kept beside the sentence where there is room), risk 2 | accepted by the owner on 2026-12-24 |

## The TUI

`motel` alone, on a terminal, is a view over the reads above, in the same process. With no arguments at all it prints its help instead when stdout is not a terminal (a pipe, a file, `$(…)`), exit 0, and, with a line under it saying why, exit 2, when it finds no box or key to read with or no screen to draw on; either way nothing is signed or sent. A flag (`--box`, `--key`) asks for the screen, which then fails as a command does. A word that is no command, after `--` or empty (`motel "$CMD"` with `CMD` unset) too, is refused, exit 2, whatever stdout is (after `--` with no nearest command named; with `-h` beside an empty word the help is still printed). Its
packages see the box through `model.Client`, one method per command,
which `internal/cli/tui.go` alone builds over the client's reads; no
package of the TUI reaches the client, a transport or a program
(`TestTUIImports`). Every read goes through the table `model.Actions`,
each entry naming the command whose read it makes
(`TestActionsAreCommands`). It only reads. The apps screen is sorted by
what needs a look, with a strip that says why; in a run of one box a
person with one app opens on it, with the list under it, and the run's first reads, whoami and the list, are made before the screen opens: once they have waited 3 s for the box (a signature, a hardware key's touch among them, and the client's own pause before it asks again after a refusal not counted), one line on stderr says what is asked and that the screen opens when the box answers, or within a minute; an ordinary start, about four round trips of the box, says nothing. Where no screen can be drawn (no terminal, as in a CI job, a `TERM` with no entry or none that moves the cursor, such as `dumb`, or a locale that names a character set other than UTF-8 or ASCII, as `LANG=en_US.ISO-8859-1` does; one that names none, `LANG=en_US`, is taken for UTF-8, which is tcell's rule) it stops before anything is signed or sent, exit 2.
While a deploy is in flight an
app's row (one not stopped, throttled or in backoff) is marked `⟳`,
whatever its newest record says (a failed one
stays in LAST DEPLOY, `d` still opens it, and the row still counts as
needing a look), STATE says the deploy's phase (`deploying` while its
upload is received), VERSION the version in flight, as on its way
(`→ 4c2d9e7b1a05`), and the strip `deploying 4c2d9e7b1a05: soaking`; a
box that names no version in flight (one older than `deploying`) has
VERSION keep the running one and the strip say `deploying: soaking`.
A row stopped, throttled or in backoff keeps that state and its mark
(`✖`, `✖`, `▲`), and sorts by it, while a deploy that may mend it is
in flight; VERSION says the version in flight as above, and the strip
says the deploy before the row's reason (`deploying 4c2d9e7b1a05:
soaking; stopped: 3b8812aa0c4f is not running`): the strip is cut at
the screen's width, and a reason after which it came would leave it
out at 80 columns. Its app's screen says the same
state, with the `deploying` line under it.
A name longer than 20 characters is
cut in its middle, in the table and the strip, its start and its end
kept; two names that would be cut alike are shown longer, alike, until
they differ, as far as the screen leaves room for STATE beside them;
the whole name is what is opened, searched and printed. A list wider
than its window gives way a column at a time, each kept whole or
dropped whole: the apps list drops AGE (its age then in STATE, where
the row has room for it), P95, 5xx, OF CAP and MEM, cuts LAST DEPLOY
to its result and age and then drops it, then VERSION, and only then
narrows NAME below the width that tells its names apart; an app's
deploys cut BY to 6 cells, then drop TOOK, BY and WHERE before VERSION
narrows; the backups table drops LATELY, RESTORE PROVEN, FRESH and LAST
COMPLETE BACKUP before APP narrows. A version in the deploys and an
app in the backups table are whole while they fit, then cut in their
middle as a name is, and the columns dropped for the room the cut
leaves come back where they fit. The strip's ` · +N more (/!ok)` stays whole: the
reason before it is cut; where its row's name, a stale or failed row's age and
the first ten cells of its reason do not fit before it, the count goes instead and
the crumb still counts the rest. An app's
screen shows its state and deploys, and under its state (and under
the deploy's lines below, when it has them; for an app with no
version yet, after its `deployed` line) its alerts,
read while the screen is open (under their count the command that
lists them whole, `motel monitor alerts --box <host> --app <app>`,
since the screen's `y` and `P` give the status; then the first three,
each with what holds it, when it began and, on a `summary` line, its
summary, and the rest counted; the client's own words when the box has no monitor or
could not read its Alertmanager, and on a 404 the box's own (a box older
than the read, or no app of that name now); while a deploy is in flight its
state names the current version as running (one stopped, throttled or
in backoff by its row's word), and a `deploying` line
under it the version in flight, its phase, when the deploy started and
by whom (`4c2d9e7b1a05 soaking · started 25s ago (14:12 UTC) by …`;
under "has no version yet: a deploy of it is in flight." before a first
version serves), and a `phases` line under it the phases it has entered
so far with the box's seconds, the last 4 (`… extracting 0.7s ›
preparing 3.9s › starting 1.0s › soaking 18.0s`; a record lists them
all). Following a deploy is staying on that screen: when a read no
longer shows a deploy the session saw in flight (on any screen), an
`ended` line in its place says how it ended and what serves
(`4c2d9e7b1a05 failed in soaking · 3b8812aa0c4f serves · d opens its
record`; `… succeeded · it serves`; `… ended with no outcome from the
box`, by `status --follow`'s rule), and, while no other deploy runs, a
`phases` line of the last 4 phases it passed through, one `… ` before
them standing for any earlier, the one it failed in marked `✖` (`d`
opens the record, which lists them all). It stays while the next deploy runs, when one was already
in flight at the read that saw it end, and goes when a deploy is seen
to begin after it, or the box's last deploy is another's (one begun and
ended between two reads, which the `deployed` line says). `d` there
opens the newest deploy's record, which for a deploy that failed is its
own (the line says so only then: a relaunch writes no record, nor does
a deploy refused before it began). A deploy's
record is laid out for reading a failure, its log tail last. `g` on an app's screen opens its
metrics (`motel metrics`): the window over the hour at first, `t` the
next (24h, 7d, 14d, then the hour again), esc back to the app; `g`
again opens the window last shown, and `:metrics <app> [<window>]` goes
there from anywhere, in the apps tab. `g` on the box screen opens the box's metrics
(`motel box metrics`) over it, and `:metrics` alone goes there from
anywhere, in the box tab, for a viewer of the box (for anyone else it
opens nothing and says what `1` says); `t` and esc as on an
app's, esc back to the box screen. A window after `:metrics` is an
app's name, since `24h` may be one: the box's other windows are `t`'s.
It is drawn by the same plots, with no deploy marks, which are an
app's, and says why a panel is absent (no app ran; none behind
`observe`; moteld's or a disk's, a gap in what the store kept); a
moteld older than the read is said as the box's other reads say it. It says the window, its step and its end with
that end's age, and what its deploy marks are; then a plot a panel the
box sent and the client knows, as tall as lets the first be whole on
the page, three rows at the least (at 60x16, five rows of four dots
each), above each its
newest value with its time and age and, on a row of its own, its
highest and lowest with their times, those two again at the top and
the bottom of its axis, written alike to more places until they differ
to places fine enough that neither rounds away from its value by
more than the two are apart, both in the highest's unit (cores too
small for the label's seven cells in millicores, `0.04m`; rates in an
hour's, `1.0/h`; a pair no writing fits alike each in its own, so no
label a quiet app's numbers give is cut);
every point of one value is said once (`every point 0%`) and labelled
once, on its line's row, the bottom one at zero (values no label tells
apart, a page of memory, are drawn so too); and under it the time axis with a `^` in each column that holds a
version's latest deploy that succeeded (from the app's status, which
the screen goes on reading), broken (a space) in each column whose span
holds part of a step with no point (a deploy's `^` stands over a
break), and under it the window's two ends and how many of its steps
have a point. Points a step apart are joined; a step
with no point is a gap, never a zero or a line across it, and where a
column holds several steps the axis's break says it. A point joined to
neither is drawn across its step, two dots wide at the least, so it
shows and is never one dot of a bridge. The 5xx share and the
p95 have no point at a step with no request (nor the p95 at one of
cache hits alone): in those two, a step the requests panel has a point
at is no break, the count says how many steps had requests (a rate
above 0) and, when that differs, how many have a point, and two points
with only such steps between them are bridged by a dotted line, a dot
every second cell (with no requests panel, every step with no point is
a gap). A panel absent says why (no point in the window; the request
panels only for an app behind `observe`), and one the client does not
know is named as the box's. The box with no metrics line, a store that
did not answer, a word for the store the client does not know, and a
moteld older than the read (a 404, which the title bar does not call a
refusal) are each said in the client's words. `l` on an app's screen
opens its own lines (`motel logs`), and `:logs <app>` goes there from
anywhere, in the apps tab, esc back to the app, for a person whose whoami lists a `logs`
grant on the app or on the box. Without one the screen says which
grant is needed and asks the box nothing, since a refused logs read is
a line in the box's journal; before whoami has answered about this key
it asks nothing either, and while whoami's newest read has failed it
goes by the answer held (a grant removed since is a 403, which asks
whoami again). It opens on the newest lines (200, the box's default),
read afresh at each opening, and follows them every 2 s (`LogsEvery`)
while it is in front: help, the `:` line and an overlay over it, and
another tab in front, keep its lines and its cursor, and it reads on from the cursor once it is in
front again, as after the idle pause. A read that stopped with lines
left after the last it sent is followed by the next at once; a run of
those that has brought 5,000 lines goes on from a tail, and a note says
the lines between were not read. The lines are laid out as `motel logs`
prints them, from the same pieces (`model.LogsDivider`,
`LogsLine.Clock`, the notes' sentences): each its time, UTC to the
second, and its text, every control character and colour code an
escape; a divider before the first line held, after a note, and
wherever the release or the day changes; the client's notes (older
lines not sent, a gap, lines skipped) as dividers among them. A line
wider than the window is cut at its edge, `…` its last cell; `w` wraps
it, as on a record (one setting for both: turned on here, a record's
tail is wrapped too), the rest on rows of its own indented past the time,
so no part of a line begins a row where a line or a divider does: the
screen lays out the rows itself, by the door's widths (never inside one
of termtext's escapes), and tview wraps nothing. A rule above them says
it follows; a row or a page up (↑, k, PgUp, Home) holds the view where it
is while lines arrive, the rule counting them (`held: 37 new lines since
· End follows`); End, or scrolling down to the newest row, follows
again. Of these keys and `w`, the footer lists only those that apply
to the frame, and one it does not list does nothing. While the page
draws the lines' rule and a row under it, the scroll keys are listed
when a line is held, End when the screen follows the lines (a follow
with no line yet too, not one the box stopped) or holds a view, and
`w`. While it draws no rule (the screen says why it shows no line, or
its head leaves the lines no row), End is listed only to let go a view
held there, which nobody sees (the grant gone, or the head filling the
page), and `w` only while the first read is asked, so the lines that
then arrive come as `w` left them.
It holds the newest 5,000 lines (`LogsKeep`), and at most 16 MiB
of their text as shown (`LogsKeepBytes`: a line of 4 KiB from the box
can be four times that made safe, eight with tabs), and says how many
older ones it dropped. The box saying the app keeps its output on the
box (`kept: off`), or naming what it keeps in a word the client does not
know, is said in the client's words, and nothing more is read until
ctrl-r. A 403 or a 404 drops the lines and the cursor, as a refused
status is dropped. `c` gives `motel logs` for the app, the tail the
screen opens on (with `--follow` it reads on as the screen does), and
its `--json` form; `y` and `P` the newest answer that brought lines
(the newest, when none has or the box said it keeps them on the box),
as `motel logs --json` prints one, its cursor
among it: the box's position in its journal, which the client holds in
memory only and prints only when `P` is pressed. The box screen shows the commit
the box runs, its Caddyfile's digest and its key for secrets, and, when
the box says the Caddyfile is not the one that commit installed, a line
under the digest that says so, as `motel box status`'s first line does.
The box says it when the installed file's digest is not the one it
recorded for the commit: an edit at the console since (the usual case),
or a push whose record could not be written (its result said `unknown`
and named `moteld box baseline`), which the box cannot tell apart;
after `moteld box baseline`, the file is compared with the one the
baseline found. A box older than that answer says nothing of it, and
nor does the screen. The box screen has a line of the box's backups
too, read beside its status: the box's verdict and the answer's age.
`:backups` (a viewer of the box) shows what the box says of them: its
verdict, when it decided (its answer is kept 10 s on the box), a row an
app with its result, its last complete backup and a restore proven,
each time with its age, the box's own lines after their levels, and
that it is the box's own claim, only as honest as the box (look from a
machine of your own: docs/backups.md). The box screen has a line of
the box's alerts as well, read beside its status: the answer's age, how
many fire (those `:alerts` marks), how many a silence or the deploy
mute holds quiet, how many of severity `info` fire when any do, and how
many silences there are. `:alerts` (a viewer of the box) shows what the
box's Alertmanager holds, as `monitor alerts` says it: each alert's
head in the client's words, marked by its severity while it fires (`✖`
critical, `▲` warning, `?` a severity or a state the client does not
know) and unmarked while held quiet, and the box's
words under it, each on a row of its own after the client's label and
cut at the window's edge; then the silences the same way, and that
adding and ending one is root's on the box. An alert's or a
silence's state and a monitor word the client does not know are said
as not known, the box's word quoted (a monitor that is not a lowercase
word is not moteld's answer); a severity that is not motel's is
`other` in the head and the box's word on a `severity` line; an
operator the client does not know is `?`. Against a moteld older than
the read (a 404) the screen and the box screen's line say so, and the
title bar does not call it a refusal. `:rules` (a viewer of the box)
and `:rules <app>` (a viewer of the app or of the box) show the rules
as `monitor rules` says them, the box's or the app's, under the
store's line: each rule's head in the client's words and the box's
words under it, each on a row of its own after the client's label and
cut at the window's edge. A rule is never marked by the client's own
reading of a number against its threshold: only a state or a level the
box said. Against a moteld older than the read (a 404) the screen says
so (an app's: or no app of that name now), and the title bar does not
call it a refusal. An app's screen does not list its rules: a box's
listing is ten to thirty rules, more than its details have room for,
and reading them would add a read to every app screen opened. `r` there
opens them over it, and esc goes back to the app. The apps screen's marks and its
strip are judged from the statuses alone, as before. The title bar, the tab row, the crumb, the
apps strip, an app's fields, a record's head and its log tail (while `w` is off) and who am I's and the box screen's lines holding a box's value are fitted to the
window in the screen's cells, as the door draws them (a wide character
takes two, a combining mark none, and a character the door writes as
an escape as many as the escape has): a line too wide is cut, `…` its
last cell, and the title bar's and the crumb's right side is cut only
when it alone takes the whole window or more, the same way (the apps' summary takes a shorter form first).
The title bar's left side is not cut as one line: its parts give way
in turn while it is too wide, the mark to its short form, the release,
`motel · `, the roles (cut at their end), the mark to its tiny form,
the who words to their short form, the host (cut in its middle, to 10
cells), the mark to its glyph, the person (cut at its end, to 12
cells), the host, the person, and the who words, so the mark is left;
then each part gets back what the room left gives, the last to go first (`✖ 2 · deploy.example.com │
alice@example.com` at 60 columns with the fixtures). `motel · ` and
the release are never drawn without the host, nor the roles without
the person.
Under the title bar is a row of tabs, `1 box  2 apps  3 alerts ✖2
4 backups  5 rules  6 me`, and a run opens on the apps tab. The
digits `1` to `6` open a tab, and Tab and Shift-Tab the next and the
previous one the person may view; no other key changes the tab. The
tab in front is in `[ ]` and reversed, so it reads without colour and
without reverse video. A tab the person may not view is dim: someone
who is not a viewer of the box may view apps and me only; a digit for a
dim tab opens nothing, and the crumb's row says why (`3 alerts is for a viewer of the box; 6 me lists your roles`); Tab
and Shift-Tab skip it. When whoami's answer leaves the person unable to view the tab in
front (a role on the box taken away), the apps tab comes to the front
and, a `:` line or an overlay open closed, the crumb's row says why, in
the same words; that tab's screens are kept as they were left, for a
role that returns. What the crumb's row says (a dim tab's sentence, or
what the `:` line said of what was typed) lasts until the next key,
until a stop screen, or until an answer changes which tabs the person
may view (a role given or taken, or whoami's first answer about this
key): that answer clears it, whatever it says, and when it takes the
tab in front the move above then puts its own sentence there. The alerts tab carries the title bar's count of
what fires, in its tiny form (`✖2`, `✖2?`, `?`), from the reads the title bar
already makes, and only where the person may view the box's alerts.
Each tab keeps its own screens, one over another, and where each was
scrolled: a digit, Tab or Shift-Tab opens a tab as it was left. An
app's screens are in the apps tab, and the box's metrics over the box
screen in the box tab; help is over the screen it was asked on, in that
screen's tab. esc goes back one screen inside the tab in front: it never
changes the tab and never quits, and on a tab's first screen it does
nothing but close `c` or `y`, so that screen's footer leaves it out; but
in a run of several boxes, on the page `enter` opened from a list under
`all`, it goes back to that list (**Several boxes**, below). On a tab's
first screen the crumb's left side is empty, since the tab row names
that screen; deeper in a tab it is the path (`apps › billing`, `box ›
metrics 1h`). On a stop screen, and help over it, the
tab row is drawn dim, the tab in front still in `[ ]`, and no digit or
Tab opens anything. Under 80 columns the tabs are one space apart, two
from 80: at 60 the row is whole with the widest count the box can
send (`✖500+?`). `:` goes to a view in the command words (`:status blog`,
`:deploys blog <version>`, `:me`, `:box`, `:backups`, `:alerts`, `:rules`, `:rules blog`, `:metrics`, `:metrics blog 24h`, `:logs blog`); what is typed is held to the client's grammars, and a version to the box's own (at most 64 characters; `motel deploys` sends a longer one for the box to refuse), before anything is asked, and
what is wrong is said on the prompt's row, which it takes whole (the
crumb's right side left out), until the next key, a stop screen, or an
answer that changes which tabs the person may view; Enter runs what is typed, Tab takes a completion. A word of
the box's (`:me`, `:box`, `:backups`, `:alerts` and `:rules`, with no
app) opens its tab afresh, on its screen alone; for a tab the person
may not view it opens nothing and says what that tab's digit says
(`3 alerts is for a viewer of the box; 6 me lists your roles`;
before whoami has answered `not known yet whether you view the box:
whoami has not said`, and once its first read has failed `not known
whether you view the box: whoami failed`). `:metrics` alone opens the box tab on the box's
metrics over the box screen, and for someone who may not view the box
tab says what `1` says; `:apps` opens the
apps tab afresh, on its list. A word with an app (`:status`,
`:deploys`, `:metrics`, `:logs`, `:rules`) opens the apps tab afresh, on
the list, the app's screen and the view asked for, whichever tab it
was typed in; neither the list nor the app's screen is drawn on the way.
The views a tab held are left as esc leaves them. Typed where it would
change nothing (the tab in front, on what the word opens) a word changes
nothing. A screen that scrolls as a page (not the apps, an app's
screen, a record or the logs) keeps where it was scrolled across `c`,
`y`, `?`, the `:` line, a return to it from a view over it and a change
of tab and back, and the box screen across `:metrics` typed on it
(which puts it back under the box's metrics) or on the box's metrics
over it. A view a `:` word opens starts at the top, and so does the box
screen `:metrics` puts back from under help (`?` then `:metrics`, on the
box screen or on the box's metrics), and another window by `t`. `?` lists the keys of the screen below it,
written from the table the keys are bound from, its rows wrapped to the window (an entry's words under its words), and scrolls, as its footer says. On a screen that reads
the box (not help or a stop screen), `c` shows the `motel` line for it,
every argument quoted for a
POSIX shell, `--box` naming the port when it is not 443 and `--key` the
key when it was named with `--key` or `MOTEL_KEY` (on the apps screen, a row's line
too, `<app>` for the app). A command line wider than the window, in the
screen's cells, is cut at its edge (it is not wrapped: a line drawn on
two rows copies with a line feed in it), the cut marked `…`, and the
overlay says not to copy it and what prints it whole: `P` for the
screen's command (its `--json` line is that with `--json` added), `c`
then `P` on an app's screen for a row's. A command line not drawn as
it runs (a character the door writes as an escape, as below, or one of
no width, which tview draws as nothing: a soft hyphen, a zero-width
space; a `[` is drawn as it is) copies as another
command: the overlay says so, and not to copy it, and what prints it,
in the same way; it offers selecting the lines only when every one is
drawn as it is. The overlays' own words are laid on more rows to fit
the window. `y` shows the box's answer under
its command, which is cut as `c` cuts it, which it says not to copy, as
`c` does, when it is cut or not drawn as it runs, and which `c` then
`P` prints whole; the answer is indented (at most 10 levels deep, and the overlay says when a line is deeper), its strings made safe to show; its long
lines and long answers are cut for display (a line wider than the
window at its edge, as there is no scrolling sideways; lines over 2000
characters and answers over 2000 lines here), and the overlay says so
and that `P` prints it whole. `P` quits and prints what the overlay
names: the command line, or the answer. Into a pipe or a file (the
screen started with a flag, `motel --box <host> | jq`, since `motel`
alone prints its help there) the answer goes as the command's `--json` prints it: the box's JSON, with
the characters a terminal acts on that JSON lets a string carry raw (C1
controls, bidi overrides, DEL) written as JSON's own escapes, since a
pipe may end at a terminal; to a terminal it goes indented (as on the overlay) and made
safe, every line whole, and stderr says so. ctrl-r asks again for what
the screen shows, and nothing else; held down, it reads the list, a
record, whoami or the box at most once in 5 s, and the other reads keep
their turn. whoami is read every 5 minutes, every minute while who am I
is open, and soon after a 403, so a removed grant shows in the title
bar; one that got no answer is asked again at its backoff (below), not at its turn, until it answers. While the session runs and whoami's newest read has failed (an
answer the client cannot use, a 403, a 409, no answer), the title bar
puts that the read failed, and the age of its last answer, before it
(`whoami failed; 21m old: v0.7.0 · alice@…`; `whoami failed; 46s old,
stale: …` while that answer is stale, after a wake); with nothing held
of whoami and no read of it failed it says `whoami requesting…`, and an answer held and
stale comes after `stale: `, the release with it; and who am I says why (the
client's own lines there and on the box screen, a failure's sentence among them, are laid on rows to fit the window). An
answer about another key or box (the `whoami` command's rule) stops
every read, like a refusal, and the session drops everything the
box said, before it too (who you are, the list, every status and
record, the box's answer): a box that does not answer about this key
gives no grounds to show any of its answers as yours. After `r`, the
session fills again from empty. A stop screen takes `r`, `?`, `q` and
the keys that scroll it alone, `P` on a refused key's, and esc where it
goes back to a list under `all`; help over it takes esc, `r`, `q` and
the keys that scroll it alone; nothing opens from either. A refused
key's screen names every cause the client cannot tell apart and the person line to send the
operator, which `P` prints. ctrl-c is a key while the screen holds the terminal, and quits as `q` does, exit 0; a
SIGINT, SIGTERM or SIGHUP sent to the process, or the terminal closed under the screen, ends it as an interrupt, 130, nothing said.

**Several boxes.** Run at the top of a box repository that holds several
boxes, with nothing naming one (an app URL, `--box`, `MOTEL_BOX`,
`MOTEL_URL`, or a shell inside a box's directory), `motel` alone shows
every box in one run; each command there still refuses and takes
`--box`. The boxes are those found when it starts, in the order of their
directories' names: one added, removed or renamed during the run is not
seen until the next. The key is found once, and each box signs a token
of its own (a token names its box), one box at a time: a box whose token
is due while another's is being signed waits for that signature to end,
so a hardware key is touched for each box in turn, at the start and
about every nine minutes after. A signature the client gives up on (its
minute ends, or its read is no longer wanted) ends ssh-keygen, but what
ssh-keygen started may go on (a hardware key's helper, holding its
request for a touch), as an agent that holds the key goes on with what
it was asked: the next box's request can then reach the key or the agent
while that one still waits (the owed row on a signature cut short). The
screen opens at once, nothing written before it, and every box is read
from the start with your key, so each box sees your key in that first
minute: a box whose operators are told of a key's first read from a new
network tells them, and a box whose Caddyfile does not list the key logs
a refusal of it. A row of boxes under the title names each, after `all`,
which stands for every box at once and is in front at the start, on its
first tab: a list with a row for each box, those that need a look first.
Its second tab lists every box's apps, a row for each, worst first and
then by name, and its third every box's alerts, a row for each, worst
first and then the newest; the first column says which box a row is of.
No app's status is read for these two: each box's list of apps is, every
minute, so an app's numbers are not there. An alert that is silenced, or
that the box holds back, is listed last and says that it is held. A line
above the rows of these two names each box that may have more than is
shown and says why, or counts it where it does not fit: a box with no
row that does not answer, whose list or alerts are not read yet, were
refused or failed, or whose last answer held nothing and is old; for
alerts also a box with no monitor, one where you have no grant that
shows them, and one that has more alerts than are in. A row that is old
says so itself. That nothing is firing is said only when every box has
just said so. Its fourth tab has a row for each box, by what it says of
its own backups, worst first: its verdict, how many of the apps in its
backups have a fresh one, how old the oldest last backup is and how long
ago the box said so, both where there is room, and what to look at,
which is what the box's own backups screen marks. A row says `healthy`
with `none` to look at, and has no mark, only while the box's answer is
fresh and holds nothing against it: no app without a fresh backup,
nothing the box marks, no warning, and at least one app. An answer that
is old says so in its row. A box that has not said, and one whose
backups are not yours to view, has its row too, with why. Apps of a box
that are not in its backups are not counted there. No cursor is on any
of the four lists when it comes to the front, and its top is in view,
but where `esc` comes back to it (below). `↓` or `↑` puts one on the
first row in view, and it then stays on that box, app or alert however
the rows sort. When its row goes the cursor goes too, to no other row,
and the list stays scrolled where it was. A key takes the row as it was
last drawn, whatever has been read since. On the list of apps `/`
filters by name over every box, and `/!` keeps only the apps with a mark
of their own: one marked only because its row is old goes. The count of
apps then says how many of all are shown; the other counts and the line
above the rows stay of all. That filter is the list's own: it changes no
box's filter, no box's changes it, and it stays until it is cleared, as
`esc` does while it is typed. On the list of boxes `enter` selects the
box and opens its box screen, or its list of apps where the box tab is
not yours to view or whoami has not said yet. On the list of apps it
selects the row's box and opens the app; a filter of that box that would
hide the app, or that keeps only marked rows, is cleared. On the list of
alerts it selects the row's box and shows that box's alerts, from the
top; where you have app grants only, it opens the alert's app as from
the list of apps, or that box's list of apps where the app is no longer
in it. On the list of backups it selects the row's box and shows that
box's backups, from the top, or its list of apps where they are not
yours to view or whoami has not said yet. A stopped box shows its stop
screen, over that page. The page is opened afresh. `esc` from it, or
from the box's stop screen, goes back to the list under `all`, with the
cursor on the row `enter` was pressed on, or with none if that row has
gone, and the list scrolled where it was; the box's tab, with its filter
and cursors, is put back as it was before `enter`, but for a log left at
older lines, which starts again at the newest if a log was opened from
the page, that app's or another's. While `esc` does so the footer says
`esc to all`. A key or word that opens another tab or box, or a word
that changes the screen, forgets the way back, and what the box had on
that tab with it: `esc` then goes back inside the tab as on any box,
from the app to that box's own list with the cursor on the app. A box
that stops keeps the way back; a role on the box taken away, on a page
that needs it, does not. `←` and `→` move to the stop before or after
the one in front, round `all` and the boxes, from every screen, a stop
screen's among them, and show a box as it was left, `:box <name>` to the
box a host names, or a leading part of one that begins no other's, and
`:all` or `:box all` to the list. `enter` on a list and `esc` back to it
move along the row as said; nothing else does, and in a window too small
for the screen nothing does. With a box in front every key and `:` word
acts on that box alone: its screens and reads, `c`'s command and `y`'s
answer, `r` on its stop screen. On the lists of boxes and of apps `c`
gives the command that reads the apps of the box the cursor is on, and
`y` what that box said of them. On the list of alerts they are of that
box's alerts, or, where you have app grants only, of the alerts of the
row's app. On the list of backups they are of that box's backups. `P`
prints what is shown. The overlay names the box and gives the date and
time the answer came, with `old:` before them where the list drew that
answer as old or the box's stop screen is up. It stays of that box, and
of that app, until it is closed, though the row may go meanwhile. With
no cursor none of these does anything. ctrl-r on any of the four asks
every box again for who you are, its apps and its alerts, and on the
list of backups also for its backups where they are yours to view, but
for a stopped box. `r` there asks every stopped box again, with a token
signed afresh for each, so a hardware key is touched once for each, in
turn. Under `all` the title counts every box's alerts (with a `+` after
the count where a box's own is not known, so that there may be more) and
how many boxes answer, every tab but the first four says to go to one
box first, as a `:` word about an app and `:metrics` alone do, and on
those tabs `enter`, `r` and ctrl-r do nothing, nor do `c`, `y` and `P`;
any key under `all` marks the new alerts of every box as seen. The tab,
the apps' sort, wrap and the metrics window are the run's, and any key
counts as a key on every box, so all of them pause and wake together.
Each box keeps its own screens in each tab, and a box not in front is
read only for its place on the row and what the lists under `all` show
(help's BOXES paragraph says how the row and the tab follow a box). The
row marks a box for its alerts and for its apps that need a look, by the
list of apps, so in a pause the box in front goes on reading its list
every minute, as the others do. With one box (`--box`, `MOTEL_BOX`,
`MOTEL_URL`, an app URL, a run inside `<host>/`, or a repository of one
box) there is no row.

- **The rate.** A box allows a person 2 requests a second with a burst
  of 60. The TUI keeps to 1.5 a second and 30 at once, each box of a
  run of several to its own; a box not in front reads only whoami, its
  list and the alerts its row marks, and while `all` is in front each
  box's alerts are read every 15 s, or longer for a person with app
  grants only on 19 apps or more there. The box's status,
  its backups and its alerts are read every 30 s, each only while a
  screen that shows it is open (the box screen shows all three); each
  box's backups, for a viewer of the box, every 60 s while the list of
  every box's is in front, in a pause too, and not under help; but
  a viewer of the box reads its alerts every 15 s whatever screen is
  open, for the title bar's count (below: the same read the alerts
  screen and the box screen make, then every 15 s too), and a person
  with app grants only reads each app's alerts beside its status, at
  the status's interval and never under 30 s. Both are counted in the
  budget the other apps share: they keep 30 s to about 12 apps, and at
  40 a status comes every 33 s for a viewer of the box and every 63.5 s
  for a person with app grants only, whose alerts then come as often
  (measured on the fake clock, `TestWatchRates`), each one due read ahead
  of the other apps' statuses once every status has been asked (that of
  an app new to the list is read first), since the
  count is old 5 s past an alerts read's interval and a row stale only
  after four of its own. A status lets them ahead until it has waited two
  intervals since it was due, the time of a pause, or of another box
  selected in a run of several, left out of the wait, so
  neither starves the other when the reads cannot all be made in time;
  one whose last read failed does not wait; and after a read that got no
  answer the next is of another kind, when one is due; and
  the rules, the box's or one app's, every 30 s while their screen is
  open (the box evaluates the store's numbers at most every 30 s). The
  metrics screen's window is read every 30 s while it is shown
  (`SeriesEvery`, the box's own 30 s per app and window), and the app's
  status every 5 s beside it, for the deploy marks; another window is
  read in its place, the first not. The logs screen's lines are read
  every 2 s while it is in front (`LogsEvery`), 0.5 a second, counted in
  the budget the other apps share as the open app's reads are (its app
  is not the open one meanwhile: its status is read in the background);
  a read made at once for lines left takes its turn among the other
  apps' reads, by when each is due, so a chatty app's run of them
  starves none (for a person with app grants only it lets their alerts
  ahead as a status does, but not the first after a pause or after a box
  is selected again). With it open, a viewer of the box's other apps keep 30 s
  to about 23 apps (the engine's own sum, `background`). A logs `503`
  with the box's wait (its four read slots taken, by anyone, or moteld
  still starting after a restart, which the client cannot tell apart)
  waits that read alone, for the wait or 2 s when that is longer, and
  slows nothing else; it is not counted as an answer from the box, so a
  run of no answer goes on through it; its screen says the last read
  failed, and the title bar says nothing of it. The
  open app is read every 5 s, and its alerts every 15 s while its screen
  is open (`AlertsEvery`, after the box's own 5 s of Alertmanager's
  answer). Following a deploy costs no read of its own: it is the open
  app's. `status --follow` reads once in 5 s, 0.2 a second, so one
  beside a TUI keeps a person to 1.7; each person's reads count against
  their own 2, so several people following one deploy cost the box 0.2
  a second each. `logs --follow` reads once in 2 s (`LogsEvery`), 0.5 a
  second, so one beside a TUI brings a person to the box's 2, and the
  reads it makes at once after a read that stopped with lines left go
  past it, until a 429 is waited out; and each
  of its reads that sends lines is an `access: person read logs` line in
  the box's journal (docs/people.md, "What the box records"). Every other app takes its turn in the rest of the
  budget, every 30 s, or longer with more apps than that covers (about
  55 s for 60 apps, 3 minutes for 200; 57 s and a little over 3
  minutes while an app's screen is open, its alerts read too), each at
  its own place in the
  cycle. A 429 is waited out for every read, by its `Retry-After`, or
  30 s with none (the time the box's whole burst takes to refill), and
  slows the rest of the session; no answer backs off from 2 s to 60 s:
  that read alone, at its own interval or the backoff when longer (whoami at the backoff), while
  the box answers others (a 5xx on one route); every read, the title bar
  saying slow, then STALE, once reads of two different things got none,
  none answered between (a box nothing has been heard from, at the start or after `r`, says `slow · never` at the first read that gets none) (a thing's first read in a row to get none brings the read of another thing next due forward to then, once, so a box whose reads fail at once, a connection refused or a 5xx, is seen within seconds: slow about 1 s after it stops answering, STALE 5 to 31 s after, the most with one app; a host that does not answer at all, each read waiting out the client's 30 s timeout, one read at a time, is seen 5 s into the first read made after it stops: from 5 s into any read not yet answered (an answer from a box that answers takes well under a second; a 429's wait, a read cancelled by leaving its screen and a stop are not waited for, nor is the box while a token is signed, a hardware key's touch among them, or the machine sleeps: a read is waited for from the end of either) the title bar says `waiting` and how long the box has been waited for, the last answer's age after it (`waiting 12s for an answer · 15s ago`), and goes on saying it after a read so waited for gets none, through the read that brings forward, until an answer or a wake; slow about 60 s after the outage begins, STALE from about 94 s, up to 120 s with one app, measured on the fake clock with up to 300 apps; until that first read nothing is asked, and the title bar says `live`, its age growing, the owed row above),
  one read at each retry: of the reads due, one of a thing none of whose reads has failed (got no answer, or was refused) since its last answer or `r`, or never read (a 429 or a read cancelled leaves the count as it was), or, when none is, the one tried longest ago, so a thing whose own route fails does not take every retry,
  until any answer from the box ends that run, the
  title bar says back, and whoami is asked again
  (a read the client fails without sending, such as one no command
  makes, ends nothing).
  A refusal, a token not signed, or a certificate that did not verify stops
  every read and says why; `r` asks once more, as a new start: no read before it counts as one in a row after it (for the backoff, the read brought forward, or `stale`), and one that failed before it is due at once, after whoami, not at the end of its backoff. A 403 or a 404 stops
  that read alone until `ctrl-r`. A deploy's record is read each time it
  is opened, and by `ctrl-r`, at most once in 5 s once the box has
  answered with it (asked sooner, it is read when the 5 s have passed,
  if it is still open); a read of it that fails, a 5xx too, is not asked again by
  itself, and the record read before stays on screen beside a failure
  that is not a refusal: a 403 or a 404 is said alone, as on an app's
  screen and the box screen, and drops the status, record or box's status held (not who am I's: the title bar and who am I say its age and that it failed; nor the apps list: the apps screen shows it as of its time, says the last read failed, and `y` there still gives it, which is bearable since it is said to be old and failed and each name's status is still asked, and dropped on its own refusal), so `y` and `P` have no answer of it to give (`y` says the box refused the read, or answered it 404). Ten idle minutes pause it (the logs screen's follow too, its rule then saying paused, and it reads on from its cursor at the key that resumes): every read stops but the backups while the list of every box's is in front, and the alerts the title bar counts, which go on at a minute or more (a viewer of the box's every minute, 470 reads in the 7 h 50 min after the pause of 8 hours away and about 54 signatures, as at 15 s; a person with app grants only, each app's at the interval it had at the keys and never under a minute: 0.017 a second with 1 app, 0.083 with 5, 0.2 with 12, 0.63 with 40, measured on the fake clock, `TestAppWatchThroughThePause`; with the apps list every minute and whoami every five, which say which apps are watched, so one added or granted meanwhile is; in a run of several boxes every box's apps list goes on every minute, for its mark on the row; whoami is read through the pause, whatever is watched, so a grant removed by a push and given back while away is seen, and a read a 403 held is asked again; a grant limited by `from` that drops out on another network is seen too while another grant still lets the key in, but with none left the box refuses the key, every read stops, and only `r` asks again), and the title bar says `PAUSED (idle 10m), alerts still read: any key resumes` (while their newest reads answered: one that failed has it say `PAUSED (idle 10m): any key resumes`, and the mark its count old; one waited for, `waiting`); an alert new meanwhile moves the mark and rings the bell as at the keys, and the mark stays reversed until the key that resumes. Every key is read for so, a hardware key too: one that cannot sign with nobody there stops the reads at its next signature (the accepted row on a key that cannot sign with nobody there).
- **What fires.** The title bar's first cells, on every screen, count
  the alerts that fire that this person may see, after the glyph of the
  worst (`✖ 3 firing`; `▲ 1 firing` when none is critical; `✖ 3` and
  `✖3` where the window is narrower, and the glyph alone where nothing
  else fits beside the freshness word, which is never cut for it). A
  viewer of the box counts the box's alerts (`GET /_motel/alerts`), a
  person with app grants only each app's (`GET
  /_motel/apps/<app>/alerts`), summed; which follows whoami's roles as
  they change. Counted is what `:alerts` marks (critical, warning, a
  severity or a state the client does not know), each once however
  many identical rows the box sends (a box whose moteld predates
  `ChannelFailed`'s read-only copy sends one a channel told; a newer
  one sends that copy alone in their place, notify/DESIGN-notify.md,
  "Failed delivery"), and not what a silence or the deploy mute holds, nor an alert
  of severity `info`; `✖ 500+` when the box held more than it sent.
  With none firing nothing is drawn; with a box that has no monitor, a
  dim `no monitor` where the long form fits (once that answer is old,
  as an old count of none: a monitor may have been added since); before the first answer
  `alerts…`. Where the count is not known (its read refused: a 403 is
  asked again when whoami next lists the role, a 404 by ctrl-r on a
  screen that shows the read (`:alerts`, the box screen, an app's
  screen for its alerts) or on the list of boxes); the
  box could not read its Alertmanager; a monitor word the client
  does not know; a read that failed before any answer; an answer about
  another key or box) it says `alerts not known` (`alerts ?`, `?`),
  never a zero, and the title bar's word is not turned to `refused` by
  it. Where the count held is old (the reads stopped; its read's last
  try failed, a 429, or its answer older than its interval
  and 5 s: a read or a signature that waits, a sleep) it is shown with
  `?` (`✖ 3?`, `✖ 3 firing as of 10m ago`, `0?` for none). An alert is
  new when it is counted and was not at the last answer that said what
  fires, told apart by its name, app, instance, severity and start, so
  a refire, a silence ending, the deploy mute ending and a change of
  severity are each new; nothing is new at the first answer, and after
  a gap (the pause, STALE, a sleep, an Alertmanager the box could not
  read) what is new against the last answer known is new once.
  While something is new and not seen the long form says how many
  (`✖ 3 firing, 1 new`) and the mark is drawn reversed, which reads
  without colour: on alternate seconds of the clock for 5 s, then still
  until a key is pressed a second or more after it arrived (any key,
  the one that resumes from PAUSED among them); the count stays while
  they fire. A read that brings something new rings the terminal's
  bell, a lone BEL (tcell's `Beep`), once however many it brings; never
  at the first answer, on a resolve, or while the count is not known;
  and at most once a minute: a bell due sooner is held, and rung once
  when the minute ends, unless by then what it was for has been seen,
  has resolved, or is no longer watched (an app no longer listed), and
  held on while the count is not known. `MOTEL_BELL=off` in the
  environment (or `no`, `false`, `0`, in any case) turns the bell off,
  and the mark is the same. What the terminal does with a
  bell is its own setting (a sound, a flash, a badge on its tab or its
  Dock icon). No desktop notification and no window title is written.
  The mark and the bell carry only the client's own words and numbers:
  no text of an alert's reaches them. `motel --demo` fires a critical
  alert 20 s after it starts and a warning one at 70 s, and resolves
  the first at 130 s, each shown at the next read.
- **The token** lasts 600 s, the longest a box takes, and is signed
  again a minute before it ends: a hardware key is touched about every
  nine minutes, and the title bar says when. It is signed for the
  alerts read through the pause too, about as often, with nobody there
  to touch a hardware key (the row on a key that cannot sign with nobody
  there). A signature
  waited for 5 s or more has the title bar say so (`waiting 12s for the
  key to sign`, an agent that asks first, say), and one that takes over
  a minute fails (in a run of several boxes, which sign one at a time,
  a minute from its turn): every read stops, the screen says why, and `r` signs
  again. The TUI never asks for a
  passphrase or a PIN: every signature runs ssh-keygen in a session of
  its own, with no controlling terminal, and with
  `SSH_ASKPASS_REQUIRE=force` and an `SSH_ASKPASS` that fails, so a key
  that needs one fails at once. That stops the reads with the advice to
  add the key to the agent (`ssh-add <path>`; a key the agent alone
  holds is given no such advice); `r` signs again, afresh, at most once
  in 5 s. A key file with a passphrase the agent does not hold (matched
  by its bytes) is refused before the screen opens, exit 2. A hardware
  key that requires its PIN cannot be used in the TUI for now: the agent
  does not stop the PIN being asked for each signature. The commands may
  still ask on a terminal. Nothing is written to disk.
- **Every value shows its age** (on a screen too narrow for the AGE
  column, in its state: `running · 12s`, unless STATE so widened would
  leave no room for NAME at 20 and VERSION, or would drop VERSION or
  draw names alike that are apart without it, when the age goes), and a row whose last three
  reads, by its own interval, failed or did not come says `stale` in
  its state; one whose last read gave no answer the client can use (a
  5xx or a 409 among them), after one that did, says `failed` until the
  next answer (`running · failed`). With nothing held a 403 says
  `no access`, and a 404 or another failure `unknown`.
  An app has one status, the newest usable answer about it: where the
  apps list was read after the app's own status, the mark, STATE,
  VERSION, LAST DEPLOY and the reason in the strip are the list's, and
  the row of boxes goes by the same. They are then called old by the
  list's age: `stale` past 65 s, after a wake or with every read
  stopped, `failed` when the list's newest read failed. MEM to P95 and
  AGE stay the status's, so AGE can say `stale` beside a state that is
  not; where there is no room for AGE, a `?` follows each number that AGE
  would call stale (`14M?`). With
  no status held they are `-`, and AGE is the list's. A status that
  failed or was refused before the list came is said after the list's
  state (`running · failed`, `running · status refused`). An app's
  own screen is its status alone, with that answer's age, and can be
  behind the apps screen in a pause (the accepted row above). The apps
  screen's crumb counts the rows still asking,
  those `not read` (in a pause, or with every read stopped, an app of
  which nothing is held), the stale and the failed ones (by the answer
  the state is from: a status that fails beside a newer list that reads
  well is said on its row alone), and says how many need a look when
  some do, or when every row's answer is fresh or refused and at least
  one is fresh (`0 need a look`);
  where the window is too narrow it says the counts shorter
  (`2/12 · 1 look · 1 stale`), never cut. The strip says a stale or
  failed row's reason as old (`1h old, stale: stopped: …`,
  `12s old, failed: …`), counts them when no row needs a look (`the
  last read failed for 1 of 4 apps`), its clauses one a row when they
  do not fit one, and says every app runs only when every row's
  answer is fresh. Nothing says all is well (`running`, `0 need a
  look`, `nothing needs a look`, every app running) without a fresh
  answer to prove it or the read's token beside it; the all-well
  line's rows read as one line, so a token on any of them counts. Ages are on the wall clock, so a laptop's sleep
  counts. A step of the clock back is seen at the first time read after
  it, and every time kept of the reads moves back by it, to within the
  second between two readings; a sleep, or a step back past 30 s, makes
  every answer kept that is still being read stale until read again,
  whatever screen shows it (one held by a 403 or a 404 waits for
  `ctrl-r`, and a deploy's record, read once, is not marked): an apps
  row says `stale` in its state, and the crumb of an app's screen, who am I, the box, the
  backups, the alerts, the rules and the metrics says `stale` after the
  answer's age, as do the box screen's lines of the backups and the
  alerts, an app's line of its alerts and the apps screen's line of a
  list whose read failed; the logs screen's crumb does not. Any answer
  clears the mark: a read in flight through the sleep that answers after
  the wake clears it, though its answer may be from before the sleep
  (the owed row above). A step of the clock forward cannot be told from a short sleep: one that leaves no more than 30 s between two of the clock's ticks (one a second) is counted as time passed, so the bucket fills by the step and a 429's wait or a backoff ends early by it; a longer one is a wake.
  Colour only repeats a mark (`✖ ▲ ⟳ ? ·`) or a word; `NO_COLOR`
  turns it off.
- **Box text on tview.** tview reads `[...]` as tags in table cells,
  titles and text views, and a URL tag makes a real OSC 8 link.
  `tview.Escape` does not stop that (its pattern skips a tag holding a
  `/`), so every string reaches a widget through one package,
  `internal/tui/door`, which puts a zero-width space after each `[` on
  top of `termtext`. Its setters take `door.Shown`, a struct only it
  can make. That rests on two tview internals, held by
  `TestEscapeHolds` in every widget kind used. tview also begins a row
  of a text view, or of an input field, wherever uniseg reports a
  mandatory line break, wrapping or not; `termtext` escapes every
  character that is one, but uniseg v0.4.7 reports one too after an
  emoji modifier that ends a cluster begun by an emoji base (a
  thumbs-up with a skin tone), so box text could begin a row of its
  own. `door` finds where tview would begin a row inside a text and
  writes the character before each such break as an escape
  (`\U0001f3fd`), as `termtext` writes one it will not pass; the input
  field's text that the person typed is put back as it was. A tag
  changes where: tview judges the break after a cluster a tag follows
  by the one character after the tag, where uniseg would read two (no
  break before a hyphen a digit follows), so a thumbs-up with a skin
  tone before `-0` began a row once a tag stood after it or after the
  hyphen. So `door` asks uniseg, of each cluster, what tview asks with
  a tag after it (`rowbreak.At`, a package of its own only for the
  time `go test -cover` takes: its comment says why): that finds every break tview begins with no tag as
  well, since uniseg reads the second character only to take a break
  away, and the drawn tests below hold it. The escape is written in
  every text, tagged or not, so that the width measured is the width
  drawn. uniseg also takes no break before a hyphen a digit
  follows, the mandatory one after a line feed among them, so a line
  that began `-1` was drawn on the row above it; `door` writes a
  word joiner (U+2060), which tview draws nowhere, after each line
  feed it joins lines with (`Lines`, `Texts`, `LitLines`): a
  zero-width space there let a wrapped line break straight after its
  indent, and `TestJoinedLinesWrapAsAlone` holds a joined line to wrap
  as it does alone.
  `TestOneRow` has tview draw every code point, every
  Extended_Pictographic character with each modifier, and a modifier
  after a combining mark, in every widget kind used, each on one row.
  `TestClassesOnOneRow` draws one character of each Unicode line
  breaking and grapheme cluster class beside each other in pairs (and
  in triples in the widgets that can begin a row or are measured), on
  one row, and as wide as `door.Width` says in the widgets that hold
  the box's text; `FuzzInert` holds any string so in the same widgets,
  and that no tag in it is read; and `FuzzLine` and
  `TestClassesBesideATag` hold whole lines: one row, each cell in its
  segment's style, styles closed at the line's end, and as wide as
  `Width` says. `TestPairsBesideATag` holds one row with two
  characters after a tag, the tag before the two and between them,
  for each cluster of two or three code points before it after which
  uniseg can report a mandatory break (the others are left to
  `FuzzLine`). `TestLinesEachOnARow` holds each joined line to a row
  of its own, whatever begins the line under it, and `FuzzLine` draws
  its line first and last with `-0` between, and between two lines
  through `Texts` and `LitLines`. `FuzzOverlay` and `FuzzPrintedCommand` hold the
  overlays and the printed command to the rules above, the second
  reading the line back as a POSIX shell does.
  `TestOneDoor` fails if the screens hand tview text or make a widget
  off a short list, and `TestSafeBytes` draws the hostile fixture on a
  real terminfo screen and finds none of its attacks in the bytes.

`motel --demo` (hidden) shows the test fixtures, marked SAMPLE
DATA in the title bar, with no box.

## Layout

| Package | What |
|---|---|
| `cmd/motel` | `main`: the process's environment, signals, exit |
| `internal/cli` | the command tree (cobra), and the one place a box's strings become views |
| `internal/client` | the box and the credential, one GET with the retry rules, what each answer means |
| `internal/sshkey` | which key, the person's token, signing with `ssh-keygen` |
| `internal/render` | the human output; it takes views of `termtext.Text` and never a wire type |
| `internal/termtext` | `Text`: a string a box sent, made safe to print |
| `internal/local` | the programs it runs and the box repository it may be in |
| `internal/signers` | `signer add`: a key into the box repository's signer lines, and the checkout signing with it |
| `internal/tui` | the TUI's screens, on tview |
| `internal/tui/door` | the one way text reaches tview |
| `internal/tui/door/rowbreak` | where tview would begin a row inside a text, for the door to escape |
| `internal/tui/model` | what the screens read and when (the refresh engine), and what they show, with no terminal library |
| `internal/tui/demo` | a box made of fixtures: `--demo`, and the TUI's tests |
| `internal/tui/hostile` | test support: the hostile fixture's attacks, and a terminal that records bytes |

A release build must be made with the workspace off (`make
build-client`, `GOWORK=off`, which `make package` runs for each
release's archive), so the binary links exactly the versions this go.mod
records, the ones Dependabot, govulncheck and a reader go by: in the
workspace Go takes each module at the highest version any workspace
module requires, which can be another. `TestWorkspaceAgrees` fails, naming
the module, when a build in the workspace would link a version this
go.mod does not record.

The module links no Caddy (`TestLinksNoCaddy`): the wire types come from
`liveswap/wire`, which imports only the standard library. The tests that
run the client against the real `liveswap_webhook` and `box_webhook`
handlers are in those modules (`liveswap/client_test.go`,
`box/client_test.go`), which may import Caddy.
