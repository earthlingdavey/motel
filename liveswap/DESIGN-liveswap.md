# DESIGN — liveswap

This document describes the present: what is built, why, and what it
promises. History lives in git (`git log -- liveswap/DESIGN-liveswap.md`);
the "History" section at the end holds only dated one-liners.
Amendments are for decisions still fresh or contested and get folded
into the body once they settle.

This is the handover brief: why the module exists, its normative
behavior, the architecture decisions and their traps, and what was
deliberately left out.

## Why this module exists

The predecessor stack ran a single VPS with Nomad as orchestrator, a ~490-line Deno
webhook to download GitHub release tarballs and drive `nomad job run`,
and Caddy configured through a Nomad template that re-rendered
upstreams from the service catalog. It worked, but three systems and a
custom webhook existed to deliver one behavior: *start the new version,
health-check it, move traffic, stop the old one.*

liveswap folds that entire loop into the reverse proxy that was
already there. The webhook, the artifact fetch, the health gate, the
cutover and the process supervision are one Caddy module set. Target
user: indie hackers, solo devs and small businesses deploying from
GitHub/GitLab to one server. Guiding principle: **simple and intuitive,
but powerful and helpful.**

Concept map from the Nomad-era stack:

| Nomad-era piece | liveswap replacement |
|---|---|
| `update { canary = 1, auto_promote }` | deploy pipeline: start → gate → atomic cutover |
| `min_healthy_time = "30s"` | `soak` (default 15s) |
| `auto_revert = true` | failures before promote never move traffic |
| webhook downloads GH release, `nomad job run` | webhook payload carries the artifact URL |
| `nomadService` template + SIGUSR1 | `http.reverse_proxy.upstreams.liveswap` atomic socket swap |
| versioned dirs + keep-6 GC | `releases/<version>/` + `keep` GC |
| prestart migration task | `pre_start` |

## Behavior specification (normative)

- The webhook MUST authenticate every request: a deploy token, by
  verifying an `Authorization: Bearer <JWT>` against the app's
  `deploy_trust` sources (OIDC against an issuer's public JWKS, or a
  local public key); or a person's token, `Authorization: Motel …`,
  which only a `GET` may carry, against the people the box admits,
  read from its installed Caddyfile when the running config was loaded
  (access/DESIGN-access.md, "The registry", says which keys those
  are). On a box that admits no one the `Motel` scheme is not looked
  for, and every request is judged as a deploy token's. Its answer
  MUST NOT reveal whether an app exists to unauthenticated callers (unknown apps verify against the global trust
  sources, then 404; a refused token gets the same refusal, Go's own
  not-found, either way). Nor MUST any answer to a caller the webhook
  has not verified name motel (#556): it is Go's not-found exactly,
  what a Go server with no route sends.
  No verification MUST wait on an issuer (#306): each check is local,
  against the discovery and keys the process holds once per issuer
  and `allow_insecure_http` setting for every source that trusts it,
  fetched in the background — at start and at each reload
  (`deploytrust.Warm`), the held keys in use meanwhile, then for a
  token under a kid none is held for, at most once a minute per held
  state, which that token does not wait on. A token longer than
  `deploytrust.MaxTokenLen` (8 KiB) is refused before any source reads
  it. The time to the refusal can still differ by the local work a name's
  sources do, a fraction of a millisecond per source: the residual
  DESIGN-threat-model.md accepts ("Webhook endpoint"). No shared
  secret is stored on the box.
- On a start of moteld, and for an app a reload adds, a token that
  verifies against the sources the config built for its app MUST NOT
  be refused because liveswap's Start has not yet installed the app
  (#473). Caddy starts its apps in map order, so the http app may serve
  before liveswap's Start has installed the apps (the manager probe and
  the sandbox measurement come first, some tens of milliseconds); until
  then the handler checks the token against the sources the config
  built in Provision, the ones its Start installs. A token that
  verifies then waits for the install, at most 5 s and no longer than
  the request, and past that is answered 503 with `Retry-After: 1`.
  Nothing waits before a token verified: a refused one is the same
  not-found, at once. A person's read of an app waits the same way, once
  `Decide` allowed it (access/DESIGN-access.md, "The registry"). An app already installed does not wait: across a
  reload, a token is checked against the serving config's sources
  until the new config's Start installs its own (an accepted residual
  when the reload changes them). An OIDC token under a key the process
  has not fetched yet is still refused at once, as the first rule says.
- Config load MUST fail if any app resolves to zero `deploy_trust`
  sources.
- Config load and every launch MUST warn when an app's `env_file` is
  world-readable or world-writable (the documented mode is 0640
  root:motel; owner and group are not checked), and MUST NOT refuse
  on it: a mode changed between loads is not a reason to fail a
  relaunch. The launch reads the mode from the descriptor it rendered
  the environment through, so it reports the file the unit got. At
  load, an absent file is silent (the launch that needs it fails and
  says so), one the loading account cannot reach is noted at info
  level (`validate` runs unprivileged by design), and any other
  failure to check is warned about as such — never reported as fine.
- Config load MUST warn, once per block, when a `github` or `gitlab`
  `deploy_trust` that some app inherits or names pins an identity but
  no branch (`ref` — on GitLab only beside `ref_type` — `ref_path`,
  `sha`, `workflow_ref`, a `ref_protected` not pinned false, or a
  default-form `subject`), and when a `local` one has no audience.
  Both load — each is the documented minimum — and each is wider than
  it reads: any ref of the identity deploys; a token minted for any
  box trusting the key is accepted. An `environment` as the only
  binding is noted at info level, since it binds only as far as the
  provider's deployment-branch rule for it. A claim that resolved
  empty admits no token and MUST be warned about as that, not as
  width. The generic `oidc` preset is not read: it requires `sub`,
  whose shape is the issuer's.
- The deploy MUST be rejected (409) if one is already running for that
  app; other apps' deploys proceed independently.
- A deploy, push or rollback MUST be refused (500) before it reads or
  writes anything through the app's dirs when the app dir, or a dir
  it makes (`releases/`, `shared/`, `tmp/`, `run/`, `proxy/`), is a
  link, is not a directory, or cannot be checked for a link
  (`writeRefusal`): through `<root>/blog -> shop` it would stage in
  shop's `tmp/` and extract into shop's `releases/`. The refusal's error
  names the path as the app spells it, never what a link resolves to;
  the status the response carries still reads through the link
  (Accepted residuals). An alias on the liveswap root itself is no
  refusal.
- A deploy or rollback naming the version that is running MUST
  relaunch it from its release on disk through the deploy pipeline
  minus fetch and extract (`preparing` runs no `pre_start`): a second
  instance of the installed release under a fresh nonce, soaked,
  promoted, the first drained and stopped — so a changed `env_file`
  value or app definition reaches the app without a new version. A URL
  or push deploy relaunches only for the same artifact: its digest
  (the URL deploy's `sha256` pin; a push's upload, hashed as it is
  staged and recorded as its pin) MUST equal the version's recorded
  pin (`recordedPin`). A request without a digest, a version whose
  record has none (an unpinned pull; a push made before pushes were
  hashed), or a different digest MUST be refused (422) without fetching
  anything to compare, in a message that says how a new value reaches
  the app; a URL deploy whose digest matches MUST still pass the url
  checks a fetch gives it (scheme, `artifact_allowlist`), so a URL
  that could not deploy cannot relaunch either. A rollback to the
  running version needs no digest: it is the same release by
  definition. A relaunch MUST write no deploy
  record — the version's record stays the deploy that put it there,
  with its pin and its times, whether the relaunch succeeded or failed
  — and MUST say what it did in `last_deploy` and the response
  (`note`: `relaunched <version> (same artifact); it reads its env
  file now`). A relaunch never writes under the release: it can only
  run the bytes already there.
- Artifact downloads MUST enforce `max_artifact_size` both via
  Content-Length and the streamed byte count, MUST default to https
  only (enforced on every redirect hop), and MUST match the required
  `artifact_allowlist` — host, optionally with a literal port (no
  wildcards; default-port-only otherwise), a path prefix (mandatory in
  spirit on multi-tenant hosts), and declared query parameter names
  (queries are refused unless every name is vouched for) — first hop
  only. The outgoing URL is constructed from the entry's own config
  bytes; the payload contributes only the canonical-form path suffix
  and vetted query.
- Extraction MUST reject: absolute paths, `..` traversal, symlink and
  hardlink targets resolving outside the archive root, special files
  (devices/FIFOs; setuid, setgid and sticky bits are stripped, not
  refused — `rootWriter.write`), decompressed content beyond 10×
  `max_artifact_size` — as decompressed stream and as the content the
  entries declare, since a sparse entry expands from no stream, and in
  both readings the budget is the archive's, so one entry may
  legitimately be all of it — more than `max_artifact_entries`
  filesystem objects (files, directories and links, implied parents
  included: the byte cap bounds the stream, not the inodes and blocks
  extraction consumes), and names or link targets over PATH_MAX under
  the release directory or with a component over NAME_MAX. Validation
  is a full pre-pass; nothing is written unless every entry is clean.
  A successful deploy reports the entry count and decompressed size
  and warns past 75% of either cap, so the cliff is visible deploys
  ahead. Extraction goes to a staging dir renamed into place on
  success.
- Failed webhook authentications MUST be throttled in the journal:
  per client address (10 failures logged per minute) and process-wide
  (100 failures logged per minute, every line included), so an
  unauthenticated flood has a bounded journal cost from any number of
  sources. The throttle MUST NOT change the answer: every refusal is
  the same not-found whatever the budgets say. A request with no
  bearer token (no `Authorization`, or another scheme) is a scanner's:
  it is refused before any parse and neither logged nor charged. A valid token MUST still
  be admitted from a throttled address — the throttle bounds lines,
  never deploys. A source the box cannot consult (discovery, key
  fetch) is charged like any failure but MUST be named in
  the journal once per window per source however spent the budgets
  are and whether or not another source then accepted the token, so
  an issuer outage never leaves the journal quiet.
- `pre_start` (if configured) MUST run to completion in the release dir
  before the new instance starts; non-zero exit aborts the deploy. It
  runs under `deadline`, not under the request: a client that hangs up
  MUST NOT stop it midway (a half-applied migration harms the app's
  data); the health gate then fails the deploy on the cancelled
  request, before any traffic moves. Its unit carries `deadline` as
  its own `TimeoutStartSec=`, so it ends on time when no motel is
  watching it. A moteld stop or restart MUST NOT stop it midway
  either: the manager runs it on past motel, and every sweep but
  an app's removal leaves a running `pre_start` unit alone and
  reports itself unconfirmed, naming it, so recovery, the watchdog
  and the next deploy start and delete nothing until it has ended
  (recovery retrying on its backoff).
- The new instance MUST be continuously healthy for `soak` before any
  traffic moves (`soak 0`: the first healthy probe; refused at load
  with `health_path off`, where nothing is probed), and MUST be
  stopped and the deploy failed if not healthy within `deadline`. A
  flapping health check resets the soak. The gate is judged once per
  `health_interval`, so it ends within `deadline` plus one
  `health_interval` and two `health_timeout`s; a soak that falls due
  on the first tick past `deadline` still passes if that tick's probe
  does.
- Any failure before the promote step MUST leave the old version
  serving, untouched. The webhook response MUST be synchronous and MUST
  carry a 5xx on failure: as its status (CI turns red; `curl
  --fail-with-body`), or, for a client that sent `Accept:
  application/x-ndjson`, as the last line's `http_status`. That client
  gets the deploy streamed — a line per phase, then the single
  response's body with its code as `http_status` — and the status line
  is 200 once the first line has gone out.
- The cutover MUST NOT trigger a config reload; it is an atomic value
  swap read per-request by the upstream source.
- After cutover the pipeline MUST wait `drain`, then SIGTERM the old
  instance's unit — SIGTERM to its whole cgroup, then SIGKILL after
  `grace`.
- Release GC MUST run only after successful deploys and keep the
  `keep` most recently deployed releases, the one the deploy promoted
  first — so the serving version is never deleted and counts toward
  `keep` — and the one it replaced next, the way back, by what served
  rather than by its record (a rollback whose record write was lost
  leaves that version's record at an older deploy). A release's
  deploy time MUST be one no app can write: its deploy record's write
  time (`deploys/`, outside every view; the version's latest deploy or
  rollback), never the release dir's own mtime, which the app running
  from that dir can set to anything. A release whose latest deploy
  failed (a failed rollback to it) comes after every release whose
  latest deploy succeeded: that deploy never served, and takes no
  place from one that did. A release with no record that proves itself
  one (deployed before records existed, or its record write failed)
  comes after every recorded release, ordered among its kind by its
  dir's mtime, and the status MUST name it in `ordered_by_mtime`: that
  mtime is the app's to set, so it decides nothing among recorded
  releases, and such a release is the first GC candidate after the two
  held by rank, and a rollback target while it is on disk. A version's
  first deploy writes its record as the deploy returns, so from the
  cutover until then the status names the running version in
  `ordered_by_mtime` too. `available_versions` lists the releases in the
  same order, the running version first — it is what the next deploy
  keeps beside the new one — so the rollback targets an operator sees
  are the ones the next GC keeps. GC MUST delete no release, and log
  why, when the app dir or `releases/` is not the directory it names
  (`linkAt`, as for the deploy's refusal above: through a link it
  would delete another app's releases) or the records dir cannot be
  read (refused the same way: the whole order would be the app's to
  set). A release whose
  own record is there but cannot be read (permissions, I/O, not a
  regular file — not the same as none) MUST be held: neither deleted
  nor counted toward `keep`, and named each GC, while the rest are
  pruned by their records. Crash-orphaned `.extract-*` staging dirs
  are removed whenever GC runs, since no order decides them. A staged
  artifact (`tmp/artifact-*.tar.gz`, `tmp/push-*.tar.gz`) a moteld
  stopped mid-transfer left is removed at each start, once recovery
  has settled the app and before any deploy of the start could stage
  one — never through a link at the app dir or at `tmp/` (`linkAt`,
  as GC asks of `releases/`), which would reach a sibling's upload:
  its deploy would have removed it as it ended, `tmp/` is in no
  app's view, so nothing else does, and left there it could fail the
  next upload on the disk it holds. A dir
  under `releases/` whose name is not a version sorts after every
  release and holds no `keep` place, so it is removed whenever GC
  prunes. Nothing could deploy it or roll back to it, and the status
  does not list it, so it never takes the place of a version the
  status lists. A failed URL or push deploy's freshly extracted release dir is
  removed (a rollback, or a relaunch of the running version, launches
  an existing release and never deletes it), so its version stays
  retriable — unless the failed instance
  may still be running (the
  dir is kept rather than pulled from under a live process; the next
  launch's sweep stops the stray unit, or, for a `pre_start`, waits
  for it to end) or the removal itself fails;
  either way release GC (after a later successful deploy) removes it
  once it falls outside the newest `keep`.
- A URL or push deploy cut short by moteld stopping (a crash, a
  restart, an upgrade) MUST leave its version deployable, and MUST
  NOT leave a release a rollback could launch without its
  `pre_start`. Before it extracts, the deploy writes
  `<app>/deploying.json` (its version and start time; outside every
  view, through `ownfile.go`), and removes it once its record is
  written, whatever it came to; a rollback or a relaunch writes none.
  A marker found by the next recovery or the next deploy, each after
  a confirmed sweep, is a deploy no motel finished: if it names
  the version `state.json` names or the instance kept, that deploy
  reached the cutover, and the marker is only removed; if the
  version's record carries the marker's start time, that deploy was
  recorded and the marker is stale, only removed; otherwise the
  release is removed (refused through a link, `linkAt`), a failed
  record names the restart, and then the marker goes. Settling
  refuses nothing and removes the marker whatever it decides (a
  removal that fails is logged), since the next deploy's marker
  would overwrite it: a release that cannot be
  removed is recorded as a failed deploy's left on disk is
  (`cleanup of failed release`), and a record there that cannot be
  read may be that deploy's, so nothing is removed or written over
  it. A `state.json` that cannot be read vouches for nothing (recovery
  refuses it, so nothing serves from it): the record decides. Through
  an app dir that is not the directory it names (`linkAt`) nothing is
  settled, not even read: the marker and the releases there are a
  sibling's, and the sibling's own deploy may be holding that marker.
  A marker that does not prove itself one (it does not parse, names
  no version or start, or is not a regular file) is acted on for
  nothing and removed where it can be: a non-empty directory at its
  name cannot be, and every extracting deploy then fails writing its
  own marker, naming the path, until it is removed by hand. While a
  running `pre_start` holds launches, the watchdog leaves an
  unhealthy instance serving rather than stop
  it, as while a deploy runs.
- Config reloads MUST NOT restart running apps. Changed app definitions
  apply at the app's next launch: a deploy, a rollback, or a relaunch
  after a crash, a sustained health failure, or a reboot.
- A reload that removes an app MUST leave none of its units running:
  a deploy of it in flight is waited for, then everything the manager
  holds for the app is stopped, and the removed app takes no deploy
  after.
- On Caddy start, each app with recorded state MUST be relaunched (or
  reattached, if the runner supports it) and published as soon as the
  process is up — the health gate is a deploy gate, not a boot gate.
- Every relaunch — a restart's recovery, a watchdog restart, a
  rollback — MUST run the deploy's pre-flight on the spec it starts,
  and a refusal (a release built for another machine; a command not
  there, or outside the sandbox view) MUST end it once, red and
  named, never in a loop: a rollback is refused as a deploy is (422),
  recovery gives up, and the watchdog drops the instance — nothing
  current, nothing routed — and parks. The journal says so once, and
  the status (`watchdog.last_failure`) until a launch replaces it.
- Deploy secrets, `auth_header` values, and artifact URL query strings
  MUST NOT be logged.

## Architecture

Four cooperating modules, flat package `liveswap`:

1. **`liveswap`** (`liveswap.go`) — a `caddy.App`, registered as a
   Caddyfile global option. Owns app definitions, defaults
   (Provision), invariants (Validate), boot recovery (Start), and pool
   reference lifecycle (Cleanup).
2. **`http.handlers.liveswap_webhook`** (`handler.go`) — resolves the
   app module via `ctx.App("liveswap")`; authenticates; `POST /<app>`
   deploys (synchronous), `GET /<app>` reports status. The app name is
   the last path segment so the directive works under any mount path.
3. **`http.reverse_proxy.upstreams.liveswap`** (`upstreams.go`) —
   implements `reverseproxy.UpstreamSource`. `GetUpstreams` reads an
   atomic socket path, returning `unix/<path>`. This was chosen over (a)
   rewriting config via the admin API — a reload per deploy, config
   drift, races with operator edits — and (b) a bespoke proxy handler —
   reimplementing reverse_proxy badly.
4. **`http.handlers.liveswap_observe`** (`observe.go`) — the response
   observer, the `observe <app>` directive: counts an app's responses
   by status class, times them to their headers and reads the cache's
   verdict, per release (notify/DESIGN-metrics.md, "The response
   observer").

### The reload trap (the one Caddy-specific thing you must not break)

Caddy provisions the NEW config before cleaning up the OLD one on every
reload, and module instances are always rebuilt. Anything owned by a
module instance dies on reload. Therefore all live state — the running
process handle, active socket, deploy mutex, last-deploy record — lives
in `managedApp` objects stored in a package-level `caddy.UsagePool`
keyed by app name (`liveswap.go`). Provision takes a pool reference;
Cleanup releases it; the refcount never reaches zero across a reload,
so `Destruct` (which stops the child) only runs at real shutdown or
when an app is removed from the config. The integration suite pins this
with a reload-keeps-PID test; the e2e suite reloads via the admin API
mid-traffic.

Corollary: `App.Stop()` is deliberately a no-op — on reload the old
config's Stop runs *after* the new config serves, and stopping children
there would defeat the pool.

### Concurrency model

- `managedApp.specMu` guards the spec and collaborator wiring
  (re-wired each reload); deploys take a `snapshot()` once at start, so
  a mid-deploy reload never tears the config.
- `deployMu.TryLock` serializes deploys per app; 409 instead of queue.
  `Destruct`, removing the app, takes it with a blocking `Lock` and
  keeps it: a reload stops the old config's servers without waiting
  for their requests, so a deploy of the removed app can still be in
  flight, and past Destruct's sweep it would start a unit nothing
  supervises, routes or stops. The wait is the deploy's remaining
  run. Once the artifact is on the box the app's own settings bound
  it — `deadline` for a `pre_start` and again for the health gate
  (plus one `health_interval` and two `health_timeout`s), `drain`,
  and each stop's `grace` — with the runner's fixed allowances (30 s
  for the start job, 30 s past a stop's grace); a download's or a
  push upload's transfer has no bound of motel's own, only the
  artifact host's or the client's pace and the server's read
  timeouts. The removing reload's cleanup, and so its response, waits
  that long, and says so in the journal when it has to wait. Kept, the
  lock leaves the removed app no further deploy: a request the old
  config still serves gets a 409.
- `mu` guards current instance/phase/last-deploy.
- `activeSocket` is the single atomic the proxy hot path reads: the
  current instance's pinned socket, or nil while nothing serves.
- `requests` is the response observer's counters ("The response
  observer"): an atomic pointer to the current release's, read on
  every observed request, and the release before's under its own
  mutex, which only a release change and a gather take. Whether they
  are pushed is the running config's: while one of its observe
  handlers names the app (`App.observed`, set at Provision), the
  current release's counts are pushed even at zero (`AppSample.Observed`);
  while none does (its `observe` line taken out), nothing of its counts
  is pushed: pushed unchanged, they would read as an app no request
  reaches. The running config's and not every loaded one's, since the
  old config's handler stays until its requests in flight end and its
  Cleanup runs, and meanwhile the counts grow by those alone.
  `observers` counts the loaded configs' handlers naming the app
  (Provision adds one, Cleanup takes it back): the first after none
  zeroes the counts in place (the instances' sockets keep their
  counters), as a moteld restart starts them from zero: resumed, their
  first push after the gap would be every response since moteld
  started, read as one window's.
- `ownerLock(app)` (one mutex per app name) makes "stop what nobody
  owns, then prune its socket dirs" one step with respect to recovery:
  the start-time sweep of unconfigured apps holds it across the manager
  sweep and the prune (and a single ownership veto during the sweep
  disables the prune, since ownership is not monotonic), `ensureRunning`
  across the whole of recovery, so a reload adding an app back cannot
  adopt dirs the sweep is removing — and one app's slow recovery holds
  up no other app's.
- The runner's logger sits behind an atomic pointer because the
  per-unit watcher goroutines outlive the config that created them.
- The two seams the start-time sweep reads — `caddyExiting` and
  `appConfigured` — sit behind atomic pointers for the same reason:
  that sweep is deliberately detached, joined by nothing, so a test
  restoring a seam can overlap a sweep still reading it.

### Runner abstraction (`runner.go`)

```go
type runner interface {
	Preflight(spec startSpec) error
	Start(spec startSpec) (handle, error)
	RunOnce(ctx context.Context, spec startSpec) error
	Alive(h handle) bool
	Wait(h handle) <-chan struct{}
	Exit(h handle) string
	Stop(h handle, grace time.Duration) error
	Reattach(st handleState) (handle, bool, error)
	Sweep(app string, keep handle) error
}
```

`Preflight` is the launch's resolution run before any unit exists:
`command[0]` resolves (`resolveInView`, shared with `unitFor`) to a
file inside the sandbox view, and an ELF built for another 64-bit
machine is refused naming the box's architecture and the `runs-on`
to build on, and a 32-bit ELF naming the architecture to build for,
since units allow the native system-call ABI only (`elf.go`, twenty
bytes of header, no dependency); an environment or a command whose
line in the unit's file would pass half of systemd's 1 MiB line limit
is refused too, naming the largest variable, since a `daemon-reload`
could not read such a unit back (`checkUnitLines`, #380). The
deploy runs it for the command and the `pre_start` in phase
`preparing` and reports a refusal as a 422; every relaunch
(`launchVersion`: recovery and the watchdog) runs it for the command
after its sweep, and a refusal there is permanent; `unitFor` still
resolves at launch, as the last word before the manager acts.

`Exit` is how the instance's main process ended ("exit status 3",
"killed by signal 9 (killed)"), "" while it runs, and non-empty
whenever `Alive` is false: a runner records the exit before it
declares the handle dead. A failed deploy's response reads it
(`failureDetail`, app.go), so a runner that cannot observe the exit
must still say so in words rather than return "". `Start` and
`RunOnce` report a unit that ran and failed as a typed `exitError`,
which the same detail reads for the `pre_start`'s and a failed start
job's exit.

The one implementation is `systemdRunner` (`runner_systemd.go`, D-Bus
client in `systemd_dbus.go`): every instance is a transient service
unit under the **motel user's own systemd manager**
(`user@<uid>.service`), reached over that manager's private socket
(`/run/user/<uid>/systemd/private` — no session bus, no polkit, no
root). There is no other runner: an exec runner would need a page of
init-system emulation for what cgroups do natively, and would tie app
lifetime to the binary's.

What the unit gives us: `KillMode=control-group` makes stop and crash
cleanup mean the whole process tree (npm → node → workers), the
journal captures stdout/stderr under `SyslogIdentifier=motel-<app>`,
`Restart=no` keeps the watchdog the sole restart authority, the
command is set as `ExecStartEx` with `no-env-expand` so its argv execs
byte for byte (systemd substitutes no `$VAR` into it, and no shell is
in the way either), `NoNewPrivileges` is on, and `LimitCORE=0` on both limits means a
crash writes no core dump of the app (DESIGN-threat-model.md, "Where
`env_file` values sit"). `handleState.Unit` (persisted in
`state.json`) is what `Reattach` looks up after a moteld restart: a
running unit is adopted with the socket its recorded nonce names —
pinned afresh, so a name that no longer holds a socket refuses the
adoption — and a failed one is
logged, reset and relaunched. On process exit `Destruct` leaves units
running for exactly that reason; only removing an app from the config
stops it.

What the unit does not give us by itself, on systemd 257, is the grace
on a stop of a one-process app. Under `PrivatePIDs=` the manager forks
an intermediate that sends it the app's pid and exits; a manager that
reads the app's parent before that exit records the pid as not its
child ("Supervising process … which is not our child" in the
journal), counts it as nothing to wait for, and with nothing else in
the cgroup follows its SIGTERM with SIGKILL at once
(`unit_kill_context_one` returns `!is_alien`; `service_enter_signal`,
v257), on every stop path: a deploy's, a sweep's, an operator's
`systemctl --user stop`, the manager's own shutdown at a reboot.
Measured 2026-10-31 in the dev-systemd lane (257.13): 22 of 36 stops
of a one-process app lost that race, and each of those lost its SIGTERM
handler; with a `sleep` child in the cgroup 11 of 12 lost the race and
none lost the handler (#380). The manager's own shutdown, which is what
a reboot does to the user's units, measured the same day in the same
lane with twelve such apps: `systemctl stop user@0.service` from the
system manager drained 5 of 12 without the sibling (7 lost the race)
and 12 of 12 with it; a `systemctl poweroff` of the container's
systemd drained 6 of 12 without and 12 of 12 with. systemd 258 fixes the fork (commit
`698ac172aa`, `FORK_DETACH`); Debian 13 ships 257. So every unit's
command runs behind `/bin/sh -c 'unset PWD; /usr/bin/sleep 0 || exit
127; /usr/bin/sleep infinity & exec "$@"'` (`withSibling`,
systemd_dbus.go): the shell forks one
sleeping sibling into the cgroup and becomes the app, which is still
PID 1 of its namespace with its own pid, argv and exit status, and the
manager has something to wait for, so it holds `TimeoutStopSec=` as
configured with no motel in the path. To the app the sibling is one
child it did not spawn (the fork survives the exec; under `PrivatePIDs=`
any extra process is the app's child or is reparented to it): it dies
at the stop's SIGTERM with the rest of the cgroup, so the app gets one
SIGCHLD then, as a prefork master does from a worker. It costs one task
(`tasks_max`'s floor is 2 for it) and about a megabyte, and shows in
`systemctl --user status` beside the app. `unset PWD` keeps invariant 8
(dash exports it), and the four names dash resets at its start
whatever it inherited — `IFS`, `OPTIND`, `PPID`, `PWD` — are refused
as `env` and `env_file` keys (`shellOwnedEnvKey`), named (and every
`NOTIFY_` key in an env file the box writes, notify's channel URLs, is
withheld and named in a launch warning, `notifyOwnedEnvKey`:
notify/DESIGN-notify.md, "Secrets"); measured,
every other inherited variable passes byte for byte and nothing is
added. Both tools are Essential on Debian and under /usr,
which every view binds; Preflight checks them all the same
(`siblingToolsPresent`), and the script runs `sleep 0` once before the
fork and exits 127 if it cannot, because a shell whose `sleep … &`
failed would otherwise exec the app alone, the race open and the unit
green. The argv the manager reports
is read back with the shell stripped (`appArgv`), so status,
`state.json` and a reattach see the operator's command. A stop
motel drives is still the plain stop job, and `Stop` returns nil
only once the unit is observed gone, as before.

The runner's invariants are written in its doc comment. The ones the
state machine leans on: a handle is declared dead only on an
*observed* terminal unit state (a D-Bus outage never becomes a phantom
crash and a duplicate instance), and an active state is a running unit
whatever became of its file — a `daemon-reload` that cannot read a
unit's transient file back (`error`, `bad-setting`, or `not-found`
once the file is gone) leaves its process running, so the watcher
follows it, `Stop` ends it and a sweep stops it (#380); `Reattach` reports an unreadable unit
as an error, and recovery retries rather than launching beside it;
`Stop` returns nil only once the unit is observed gone; a start or
pre_start whose D-Bus call failed is reconciled by unit name and, if
even that is impossible, reported as "may still be running" so the
deploy keeps the release; and **the manager is the ledger** — every
unit is named `motel-<app>.<version>.<nonce>.service` (the `.`
after the app is the one character an app name cannot contain), and
`Sweep(app, keep)` stops every other unit of the app but a running
`pre_start`, which it leaves to finish and names, unconfirmed.
Recovery sweeps after reattach/relaunch, deploys sweep before a
`pre_start`, a start and GC, removing an app from the config stops
all of it (`StopAll`, sparing nothing), and `App.Start` stops the
units of any app the config no longer names — so nothing motel lost track
of (a failed `state.json` write, an unconfirmed stop, an app renamed
while moteld was down) survives the next start or the next deploy
but a running `pre_start`, which nothing is launched beside until it
ends (on its own `deadline` at the latest), and no release is deleted while the manager still runs something out
of it. There is
deliberately no persisted "leaked releases" ledger: systemd already
knows what is running, and asking it is cheaper and truer than
remembering.

Why the user manager and not the system one: a polkit rule granting
`org.freedesktop.systemd1.manage-units` cannot inspect unit
properties, so it would let a compromised moteld start a root unit.
Per-app UIDs — the one thing the system manager would buy — are a later
milestone behind a small privileged helper. Isolation between apps
and motel comes from systemd's per-unit sandboxing on every unit
(probe-gated at start: a host without unprivileged user namespaces is
refused, and there is no setting that runs an app without one), see
`DESIGN-sandbox.md` and `DESIGN-threat-model.md`.

Packaging consequences: `libpam-systemd` (pam_systemd hands the user
manager its `XDG_RUNTIME_DIR`) and `dbus` are hard dependencies;
postinstall enables lingering and drops in `Wants=/After=user@<uid>`
on `moteld.service`; preremove stops the user manager (and with it
every app) on real removal only. Start fails loudly if the manager is
unreachable — there is deliberately no fallback runner; the check is
in Start rather than Provision so `moteld validate` (which
provisions and cleans up without starting) works as any user.

Config commit is transactional in the way Caddy's activation demands:
Provision only takes pool references, Start installs the definition
on the pooled app, and a candidate Caddy rejects after our Start
(another app's Start failing) has its definition rolled back by its
own Cleanup — last-writer semantics, so a config replaced by a
successful reload is untouched. Destruct stops a removed app's units
only when another *started* config is live, and only once a deploy of
the app in flight has ended (Concurrency model); a rejected candidate,
`validate`, and process exit leave them to whoever is or will be
serving them, and wait for nothing. Boot recovery is owned by the config that started it,
retried with backoff for anything not explicitly permanent, and
cancelled/joined by that config's Cleanup.

### Layering

The package is flat, so the compiler cannot report a dependency
pointing the wrong way: an import cycle is unreachable and every file
sees every other. Nothing enforces the order below — it is written
down because #60 found eight edges running backwards, and the only
reason they were found at all was somebody building this map by hand.

| Layer | Files |
|---|---|
| 0 | `clock.go`, `names.go` |
| 1 | `appdirs.go`, `ownfile.go`, `socket.go` (+`_linux`/`_other`), `extract.go`, `elf.go`, `allowlist.go`, `health.go`, `journal.go` |
| 2 | `runner.go`, `sandbox.go`, `download.go`, `state.go` |
| 3 | `runner_systemd.go`, `systemd_dbus.go` |
| 4 | `app.go`, `deploys.go`, `redact.go`, `watchdog.go`, `sweep.go` |
| 5 | `liveswap.go`, `handler.go`, `upstreams.go`, `caddyfile.go`, `trustwarn.go`, `deploytoken_cmd.go` |

A file may use a lower layer or its own. Sideways is fine: a layer is a
concern, and a concern is sometimes split across files — `appdirs.go`
and `socket.go` are one path vocabulary; `runner.go` and `sandbox.go`
hand each other value types.

Six edges run upward on purpose. They are listed here so a seventh has
to justify itself rather than blend in:

| Edge | Why it is right |
|---|---|
| `app.go` → `liveswap.go` (`caddyExiting`, `liveStartedApps`) | process-lifecycle facts live with the module that owns the pool; `Destruct` reads them to tell a shutdown from an app being removed |
| `sweep.go` → `liveswap.go` (`appPool`, `poolKey`, `caddyExiting`) | the pool is the ledger the sweep asks what is still configured |
| `download.go` → `app.go` (`appSpec`, `deployRequest`, `validationError`) | `app.go` holds the `fetcher` interface and `download.go` implements it, so the call points down; only the value types it is handed point back |
| `sandbox.go` → `app.go` (`appSpec`) | `sandboxSpecFor` is a method on `*appSpec` — methods live with the concern, not the receiver |
| `sandbox.go` → `liveswap.go` (`App`) | `validateEnvFileIsolation` is a whole-config `Validate` rule: checking one app's `env_file` against every other app's dirs needs the whole config |
| `systemd_dbus.go` → `liveswap.go` (`managerClient`) | the interface is declared where it is consumed and asserted where it is implemented — Go's normal direction |

A machine-checked version of this table was built and rejected (#75):
resolving "which file declares this name" from the syntax tree alone
takes a guess at every construct that shares a shape with another —
map keys against struct fields, generic instantiations against
collections — and six review rounds each found another. Doing it
properly needs the type checker, which is a real dependency for a
property no operator ever sees. The trigger for revisiting is
backwards edges reappearing *despite* this table.

### Who may take which action

The webhook's methods and query shapes are a route table (`routes`,
`handler.go`): each row a method, the shape of its query or body, an
action, and the function that answers. The handler authenticates
first, as the behaviour specification requires; answers 404 to a token
a global source accepted for a name that is no app, whatever the
method; finds the row, or answers 405 with `Allow: GET, POST`; then
asks `access.Decide` whether the principal may take the row's action,
and calls the row's function. `box_webhook` holds its own table for
its `/` and finds the row first: a method with no row is the refusal,
before any token is read and neither charged nor journaled, so it
tells a stranger nothing a refused token does not; then it authenticates, asks `Decide` and calls the
row's function (box/DESIGN-box.md, "Handler contract").

`access/` holds the actions (`app.status`, `app.deploy_record`,
`app.deploy`, `app.rollback`, `box.status`, `box.push_result`,
`box.push`, and `box.whoami`, `box.apps`, `box.backups`, `box.alerts`, `app.alerts`, `box.rules`, `app.rules`, `box.series`, `app.series` and `app.logs`, served
here under `/_motel/`; `app.logs`'s row arrives with the logs read), the principal kinds and `Decide`, which refuses every pair
its table does not list. A deploy token's principals: a deploy source
of the app in the path, which may take every app action on that app
and on no other, and the box channel's source, which may take the three
box actions; a token a global source verified names no app and, on an
app's path, gets the 404 before the table. A person, admitted by a token their own ssh key
signs, may read what their grants cover; a path under `/_motel/` names
no app (access/DESIGN-access.md has the person's way in, the routes
there and the answers). For a deploy token on an app's path,
authentication already chose the sources by the path's app, so `Decide`
refuses nothing it accepted there and every answer is the one the
method switch gave. Under `/_motel/` a token a global source accepts,
a deployer of no app, is refused the people's routes; and a person
`Decide` refuses is told so. Each gets a 403 that names what is needed
(`wire.Forbidden`). A refusal with no such word, which no principal
meets, would be a 403 `forbidden`. The tests hold the tables to each other both ways
(`TestEveryRouteHasAnAction`, `TestEveryActionHasARoute`), but for the
actions `arrivesWithItsRead` names, whose row arrives with their read
and which `TestArrivesWithItsReadHasNoRow` fails once it has one; write the
decide table out cell by cell (`TestDecideTable`), and drive every
method, path and query for each kind of caller (`FuzzNoRouteNoAnswer`,
in each webhook): a request that matches no row is answered the
refusal, a JSON 404 or a 405 where it should be, and reaches no row's function.

### The response observer (`observe.go`)

`observe <app>` is a handler the operator writes first in an
app's site or route. It counts each response under its release ("Which
release") by status class (`1xx` for 101 alone, `2xx` to `5xx`, and
`aborted` for a request no headers went to: its client gone first, or
its handler aborted), times it to the headers the client is sent
(behind the cache, after Souin has buffered the whole body) in a fixed
histogram, and reads the cache's verdict from `Cache-Status` (hit,
stale, miss, bypass). It exists because Caddy's request metrics carry a
server and a handler, never a liveswap app (notify/DESIGN-metrics.md,
"The response observer"). The directive is `observe`; the module
(`http.handlers.liveswap_observe`, what an adapted JSON config names)
keeps liveswap's prefix, as `liveswap_webhook`'s does, so that no other
plugin's handler can take its ID.

- **Where.** Ordered before `redir`, the earliest standard anchor
  (box_webhook's), so that at site level it sorts outside `cache`
  (before `rewrite`) and `hint_penaltybox` and counts what they answer;
  in a `route`, first by the written order. The app is named on the
  line, not learned in `GetUpstreams`: a cache hit never reaches it.
- **Which release.** A response counts under the release whose
  instance served it: `publishInstance` and the reattach set the
  release and give its counters to the instance's socket before routing
  it, and `GetUpstreams` marks the request's observer, found in the
  request's vars, with the socket it selected (the last selection, on a
  retry). A request selected before a cutover stays the old release's
  however long it runs. One that reached no upstream (a cache hit,
  penaltybox's refusal) counts under `current` as it began, and so does
  one with no socket routed: an unroute does not change `current`, so a
  release that crashed owns the errors that follow it (502s while its
  socket is routed and refuses, 503s once it is unrouted). Only a
  response that went to the upstream, or that the cache fetched from it
  (a miss Souin coalesced onto another request's call too), is timed. A
  return to the release before (a rollback) swaps the two back; neither
  restarts from zero. Responses before any release count under `""`.
- **What it keeps.** Atomics per release (classes, buckets, a sum,
  cache results), the current release's and the one before's, for the
  app's life in the pool. Nothing of a request: no path, query, header
  or client.
- **What it costs.** 280 ns and two allocations a request on the dev
  VM's arm64 (`BenchmarkObserve` as it was first, to a handler that
  writes a status; one of the two is the benchmark's own handler). With
  the upstream mark (/code-review pass 1 on slice three), the benchmark
  prepares the request as Caddy's server does and selects the upstream:
  410 ns and five allocations, against 375 ns for the same benchmark
  before the mark (`GetUpstreams`' own allocations are three of the
  five), so the mark costs about 37 ns; the parser that reads up to
  Souin's `key=` (/code-review pass 2) about 430 ns with a real key in
  the header. Through the e2e stack (e2e/bench/observe.sh, ab
  keep-alive, the median of three runs) the observed site against the
  bare one in the same run, at the branch's last commit (0d02d5f, load
  0.3): c=1 5 428 against 5 437 req/s, p50 0.180 against 0.180 ms;
  c=16 51 900 against 53 533 (−3 %), p50 0.235 against 0.236 ms, p95
  0.772 against 0.699. Behind the cache, 10 830 against 10 951 at c=1,
  122 105 against 122 190 at c=16. The bare site measured before the
  handler existed (9228935): 5 127 and 51 786 req/s, within the runs'
  spread. The three buckets under 5 ms (0.5, 1 and 2.5 ms, added after
  hotserve-1's example read p50 2.5 ms and p95 4.8 ms for responses of
  about 0.5 ms) leave the benchmark as it was: 441 ns against 441 ns,
  five allocations each, the median of five runs of each on the dev VM
  on 2026-11-12. The benchmark's handler answers at once, so its
  response finds its bucket at the first comparison, as one under 5 ms
  did before; one over 5 ms makes three comparisons more than it did,
  which the benchmark does not measure (a float comparison each, beside
  a response that took 5 ms).
- **What it never does.** Write, buffer or change a byte, or fail a
  request: an error from the handlers after it is returned as it came.

### File-by-file

| File | Concern |
|---|---|
| `liveswap.go` | App module, config structs + defaults, Validate, pool wiring |
| `names.go` | the app-name and version alphabets, and the two helpers over them; shared by every layer |
| `app.go` | `managedApp` state machine, Deploy pipeline, recovery, env building |
| `appdirs.go` | `appDirs`: the on-disk layout for one app — path arithmetic, and the one check that a dir of it is the directory it names (`linkAt`, by Lstat), which every place motel writes or deletes in an app dir runs. No state, no lock |
| `ownfile.go` | how a file motel keeps in an app dir is written and read — temp file + rename; no link followed at the name, no FIFO held, size-bounded — shared by the deploy records, `state.json` and the deploy marker |
| `caddyfile.go` | all Caddyfile parsing (global option, directive, upstreams) but the `deploy_trust` block, which is `deploytrust.Parse`; NO defaults here — Provision owns them, reading a zero field as unset, so a value below an option's minimum (0 included) is refused here, named; `soak` and `deploy_log_lines`, whose 0 is a setting, are pointers |
| `handler.go` | the webhook: payload validation, deploy dispatch, the status endpoint, and every body written as marshalled (`RespondJSON`); authentication is `deploytrust`'s |
| `access/` | leaf package: the webhooks' actions, the principal kinds and `Decide`, the one table of who may take which action; the `person` and `grant` lines, the registry of people and the person token's checker (access/DESIGN-access.md); `handler.go` and the box webhook each hold a route table that names an action per row ("Who may take which action") |
| `people.go` | `AdmitPerson`: a person's way in on both webhooks (the token, the address list, the failure budgets, the rate) |
| `people_networks.go` | the networks each person's key was used from, and the two events a stolen key should set off; told, never a gate (access/DESIGN-access.md, "A key used from somewhere new") |
| `motel_routes.go` | the box-wide rows under `/_motel/`: `whoami`, `apps`, `backups`, `alerts`, `rules` and `series`, and the dispatch to the app-scoped rows |
| `motel_approutes.go` | the app-scoped rows, `/_motel/apps/<app>/<read>`: `alerts` (served here), `rules`, `series` and `logs`, and the query keys each row takes |
| `motel_logs.go` | `GET /_motel/apps/<app>/logs`: `kept` off, the four reads at once, each line's text through the app's filter before it is cut (`door.logLine`), no pass over the body, the journal line per read and the one per refusal (access/DESIGN-access.md, "Safeguards") |
| `logs.go` | the logs read's journal side: journalctl's JSON read entry by entry and bounded, an app's lines by its identifier, uid and transport, a follow honoured only from the cursor's own entry, the oldest kept on a follow and the newest on a tail, an entry of another unit passed over |
| `motel_series.go` / `series.go` | `GET /_motel/apps/<app>/series`, an app's numbers over time, and `GET /_motel/series`, the box's; `SeriesSource`, the metrics store's, which notify installs |
| `motel_alerts.go` / `alerts.go` | `GET /_motel/alerts`, the alerts and silences a viewer of the box reads (access/DESIGN-access.md, "The answers"); `AlertsSource`, what Alertmanager holds, which notify installs |
| `motel_rules.go` | `RulesSource`, the rules the box alerts on, which notify installs, and the two rules rows |
| `motel_backups.go` | `GET /_motel/backups`; `BackupsSource`, which moteld installs (cmd/moteld/main.go); `allowBox` and `boxHandle`, which the backups, alerts, rules and series rows are given |
| `wiretypes.go` | liveswap's names for the bodies, which are package `wire`'s types |
| `wire/` | leaf package: every body liveswap's webhook answers with, and the box webhook's `GET /`, which a client decodes into without linking Caddy; `testdata/wire` pins the bytes |
| `redact.go` | the app's filter (`Redactor`) and the doors where the app's text enters an answer or a record (`door`); known `env_file` values in their encoded forms and ten shape rules; the only place a string becomes a `wire.AppText` |
| `deploytrust/` | leaf package: deploy auth — the `deploy_trust` grammar (`Parse`), its sources and verifiers (OIDC + local-key JWT verification), the webhook preamble (`Limiter.Authenticate`) and what a failed attempt costs the journal (`Limiter`, on an injected clock). Imports nothing of liveswap's; the box webhook authenticates through it too. `trusttest/` beside it mints tokens and runs an issuer for tests |
| `internal/dispenser/` | leaf package: the one Caddyfile rule the parsers here and `deploytrust.Parse` apply alike — a repeated subdirective is refused — in one place so the two cannot drift |
| `upstreams.go` | dynamic upstream source (the cutover read side) |
| `observe.go` | `observe`: the response observer's handler and writer, and the per-release counters on `managedApp` ("The response observer") |
| `lifecycle.go` | the lifecycle events liveswap tells a `Notifier` (notify's), the alerts an app stands in (`<app>/alerts.json`) and `ReportStanding` |
| `appmetrics.go` | what the metrics store reads of liveswap: `AppSamples` (each app's instance and its request counts) and the `MetricsSource` hook that adds `metrics` to `GET /<app>`, with the `?range=` windows |
| `runner.go` / `runner_systemd.go` / `systemd_dbus.go` | runner interface + the systemd transient-unit implementation + its D-Bus client |
| `sweep.go` | `App.Start`'s reconciliation against the manager: stop the units, and prune the dirs, of apps no loaded config names. Module-layer (the pool is the ledger), driving the runner |
| `socket.go` / `socket_linux.go` / `socket_other.go` | the per-instance socket: nonce, path checks, stale-socket pruning, the unix dialer; the link that never follows a symlink is Linux's (elsewhere, an error) |
| `sandbox.go` | the per-unit sandbox: view spec, base view, bind-source checks, capability probe (see DESIGN-sandbox.md) |
| `harden/` | leaf package: the supervisor goes non-dumpable at init, before `os` |
| `backupsources.go` | the files a backup declaration was read from, which validate and reload hold to the backup run's view |
| `backupdecl/` | leaf package: what an app declares about its backups (its SQLite databases and plain files), standard library only |
| `allowlist.go` | `artifact_allowlist` parsing, canonicalisation and URL pinning |
| `download.go` | capped, redacted artifact download; `releaseFetcher` (download+extract orchestration) |
| `extract.go` | validate-then-extract hardened tar handling |
| `elf.go` | the pre-flight's ELF check: a release's command built for another machine, or 32-bit, is refused before any unit exists. It also declares `preflightError`, the type every pre-flight refusal shares, reported as a 422 |
| `health.go` | prober with soak/deadline arithmetic on an injected clock |
| `journal.go` | the journal tail a failed deploy's response carries: `journalctl` run with argument lists built here and an empty environment, its output bounded; the journal cursor's grammar, which the logs read's `after` is held to |
| `watchdog.go` | continuous crash/health supervision: per-app loop, restart budget, backoff, the wait for a deploy holding the lock |
| `state.go` | `state.json` atomic persistence; the release order (deploy time) that keep-N GC and `available_versions` share |
| `deploying.go` | the deploy marker, `<app>/deploying.json`: a URL or push deploy in flight, so the next start or deploy removes the release of one moteld stopped during, and records it failed |
| `deploys.go` | the deploy record store, `<app>/deploys/<version>.json`: the deploy's result written once, its app text already filtered, served as written, pruned with the releases; its three rules head the file |
| `trustwarn.go` | the load-time pass that asks `deploytrust.WarnUnboundSource` about each `deploy_trust` block once, the global ones only when some app inherits them |
| `deploytoken_cmd.go` | the `moteld deploy-keygen` / `deploy-token` subcommands |
| `clock.go` | `Now()`/`Sleep()` clock seam |

## Security posture

- Keyless webhook auth; CI never gets SSH, and no shared secret lives
  on the box. Deploys carry a short-lived JWT verified against public
  material only — CI OIDC (issuer JWKS + a claim allowlist) or a local
  public key. Verification uses vetted libraries (`go-oidc`,
  `go-jose`), never hand-rolled JWT crypto.
- Tar hardening is a pure-Go port of the predecessor webhook's
  `validateArchive`, extended with a decompression-ratio cap and
  setuid stripping, and unit-tested against crafted malicious archives.
- Apps listen on a per-instance unix socket in their own `run/<nonce>/`
  dir; `SOCKET` is injected. Nothing motel runs listens on a port,
  so there is no sibling port to reach. The socket and the unit share
  a nonce, which is what `state.json` records; a record whose nonce is
  not the unit's, or whose socket is not there to dial, is treated as
  nothing recorded. motel never dials the socket by its
  app-writable name: the first connect verifies the inode
  (`O_NOFOLLOW`, `S_IFSOCK` only), hard-links it to
  `<app>/proxy/<nonce>.sock` — outside every view — and proxy and
  prober dial that from then on; retiring an instance unlinks it. So
  bind once per instance. Retiring an instance removes its run dir and
  socket with the pin (the unit has one `Exec*=` and removes nothing
  itself, #311; an instance that dies while moteld is down keeps
  its socket until the next recovery or confirmed sweep, and nothing
  routes to it); a confirmed sweep prunes any left behind, but never through a link: if the app dir, `run/` or
  `proxy/` is one (`<root>/blog -> shop`), is not a directory, or
  cannot be checked for a link, the sweep logs it and prunes nothing.
  The health probe is `GET <health_path>` with `Host: localhost`.
- `Authorization` (`auth_header`) follows a redirect only while the
  hop's host is the first hop's or a subdomain of it, and is dropped
  for good at the first hop outside that domain (Go's
  `shouldCopyHeaderOnRedirect`) — exactly right for GitHub's asset→S3
  redirect, which leaves github.com's domain.
- `artifact_allowlist` is required — there is no "deploy from
  anywhere" mode. Host+path entries pin the tenant on shared hosts
  (a bare `github.com` would admit anyone's artifacts), and the
  request host is rebuilt from the config's own string after the
  match, so the attacker-steerable part of a deploy URL is a path
  suffix under an operator-pinned origin.
- Nothing secret is logged: URL query strings are redacted, and the
  deploy token arrives via `Authorization: Bearer` (Caddy-redacted).

## Testing acceptance criteria (all implemented)

Every lane but the first runs against **real systemd** (a privileged
container with the host cgroup namespace); only unit tests use a fake
D-Bus connection. Tests are written from the invariants, adversarially
where the real system can be made to misbehave — a fake encodes the
author's beliefs about systemd, and only the real thing corrects them.

1. Unit (`make test`, race, goleak): the deploy state machine (happy
   path; pre_start abort; health abort keeps old serving; 409;
   same-version relaunch — a matching pin, a push of the same bytes, a
   rollback onto the running version — and its refusals — no digest
   on either side, a different digest — with the version's record
   untouched either way and a failed relaunch leaving the old
   instance serving; GC gated on a confirmed sweep); recovery
   (reattach, relaunch, no-state sweep, transient vs permanent
   classification, retry loop on the fake clock, refusal of a foreign
   unit name in state.json, Cleanup joining recovery); the pre-flight
   on every relaunch path, on the spec it starts, and a refusal ending
   each once; Destruct's
   live-config gate, its wait for a deploy in flight (nothing left
   running whatever the deploy came to, no wait on exit), and rollback
   of a rejected candidate's definition;
   the runner over a scripted manager (unit properties and naming,
   watcher terminal states and transport-error immunity, PID backfill,
   Stop/RunOnce outcomes, reconcile of an ambiguous start, concurrent
   guarded sweeps, unknown-app sweep judged against the live pool);
   watchdog crash/health/throttle/unconfirmed-stop paths, and the
   ledger of a restart meeting a deploy over a dead instance (one
   crash Warn however long the deploy, the instance back on the fake
   clock's same instant after a failed deploy, a nudge ending no
   step), with every lock holder waking the watchdog as it lets go; env
   precedence, placeholders and key validation; malicious-tar table;
   download caps/allowlist/redaction; prober soak/flap/deadline;
   parser and Validate tables.
2. Fuzz (`make fuzz`, weekly in CI; seed corpora run in `make test`):
   artifact extraction, path containment, URL redaction — and, for the
   runner: unit-name round-trip (a name parses back to exactly its app
   and never matches a sibling; anything invalid is refused),
   env_file keys (every key handed to a unit is one systemd accepts),
   and the D-Bus value parsers (no overflowed budgets, no "infinity"
   sentinel from the parsers that feed a budget or a limit —
   `parseManagerLimit` alone keeps it, by design, as the lift target
   for a manager whose `DefaultTasksMax=` is infinity — no panics).
3. Integration (`make test-integration`, caddytest under a real user
   manager): webhook deploy v1 → proxied body; v2 cutover; broken v3 →
   500 and v2 still serving; reload keeps the app PID; keep-N; OIDC,
   push and rollback deploys; watchdog restart and throttle recovery;
   a relaunch of a release built for another machine refused once by
   the watchdog and by recovery, with no unit started; a reload that
   removes an app mid-deploy leaves no unit of it running. Caddy
   outlives each scenario, so each one ends by loading a config that
   names no app (`integrationServer`): its apps stop before its root
   is removed, and none is alive at the next one's start (#534).
   The runner's own suite: a leader+worker tree is gone after Stop and
   after a leader crash; SIGKILL lands after grace, not before; exit
   statuses as systemd reports them; a second runner adopts a live
   unit and never a failed one; Sweep stops strays; a manager
   SIGSTOPped past a poll timeout is not a crash.
4. e2e (`make e2e`, the packaged unit under systemd as `User=motel`,
   laid out by `packaging/postinstall.sh`): module-linked build guard;
   auth; 5xx-before-first-deploy; **continuous curl loop through the
   v2 cutover with zero non-200s**; broken-v3 containment; 409;
   **admin-API reload under traffic with unchanged app PID**; status;
   watchdog after crash and after health failure; push and rollback.
   Then, inside the container: the app is a unit under `user@<uid>`
   with `Restart=no`; `systemctl restart moteld` keeps the same app
   PID (reattach), and so do moteld's own deaths — SIGKILL, exit 2,
   an OOM kill — which the unit undoes on its own, while a start
   moteld refuses stays down; stopping a version takes its whole
   process tree; a crash leaves no failed unit; a unit gone behind
   motel's back is relaunched on start; removing the app via reload
   stops its units and re-adding it relaunches; an app removed while
   moteld was down is swept on the next start; app output is in the
   journal. Finally the recovery suite from the runner's side.
5. Package (`make install-test`, the built `.deb` on debian:13 — the
   support matrix, on both arches): Depends resolution (`libpam-systemd`,
   `dbus`), user manager active with lingering, a deploy under the
   shipped unit as a transient unit with its output and `LimitNOFILE`
   in the journal and `LimitCORE=0` on the unit and inside it,
   `moteld validate` as root and as motel leaving
   the running app alone, the app keeping its PID across the upgrade
   restart, and removal taking the apps, drop-ins and linger flag.

## Watchdog

Design summary (full operator docs in README.md "Watchdog"):

- One goroutine per pooled `managedApp` (`watchdog.go`), started at
  first Start, torn down in `Destruct` **before** the child is
  stopped — that ordering is the invariant that makes a mid-restart
  watchdog unable to orphan a freshly started process. Reloads never
  touch the goroutine; it re-snapshots the spec every cycle.
- Triggers: unit exit (the runner's per-unit watcher, exposed as
  `runner.Wait`; a nil channel degrades to `Alive` polling) or
  `watchdog_failures` consecutive failed probes. A health verdict on
  an instance that is dead by restart time is recorded as a crash —
  which signal noticed first is only probe interval vs. unit poll. `watchdog_grace` re-arms after every start; crashes count
  even during grace.
- Restarts take `deployMu` and re-check instance identity — promote
  swaps `current` before stopping the old handle, so a deploy-stopped
  handle never reads as a crash. A restart that finds the lock held
  waits for its holder to let go rather than re-entering supervision
  per backoff step: every holder but the watchdog lets go through
  `unlockDeploy`, which pokes `wdNotify`. A promoted deploy has
  installed its own instance; after any other end the restart goes at
  once. A deploy that ends after the failure was found and leaves the
  instance current (`endDeploy`, counted in `deploysEnded`) also ends
  the backoff step, so a dead instance is back about a second after a
  failed deploy rather than at the end of a step of up to 72 s; a
  throttle, the budget's, still stands, a config nudge ends no step,
  and the step is never refunded (refunding it made a 0.8 s loop,
  #150). While it waits for the lock the state stays `backoff`. The
  relaunch path is `launchVersion`, shared with boot recovery: the
  record pins the **version**, and command, env and sandbox render
  from the spec as it is now, so an app definition edited since the
  deploy reaches the next crash restart — the same rule
  `watchdogDisabled` follows for the same event, and the same exposure
  a reload has always had. The record deliberately holds no launch
  disposition: reproducing a stale instance faithfully would close the
  one way an operator has to fix a crash-looping app without a
  deploy, make "every unit is sandboxed" a property of a file rather
  than of the code, and write env secrets to disk. What makes the
  drift survivable is visibility, not fidelity — status reports the
  argv the manager holds for the running unit (`ExecStart`, read back
  at adopt and at reattach, never persisted), so a definition that has
  drifted from what is running is visible rather than inferred from an
  app that changed behaviour at a restart.
- Pacing is fixed: 1s exponential backoff, 60s cap, ±20% jitter,
  reset only after sustained health. The budget
  (`watchdog_restarts`/`watchdog_window`, shared by crash and health
  triggers) is a rate limiter, not a give-up point — Nomad's
  `mode="delay"`, chosen over hard-fail so an app killed by a
  transient incident recovers unattended once the incident ends. A
  full window throttles (dead instances are unrouted during the wait)
  until the oldest restart slides out; a successful deploy resets the
  budget immediately. The rate bound is also the DoS bound on induced
  health failures. Alerting on a sustained restart loop is deferred
  to the events/metrics milestone.
- Never giving up is for failures a retry can fix. A relaunch its
  pre-flight refuses (the release is for another machine; its command
  is not there or not in the view) is not one: the watchdog drops the
  instance (`dropIf`: nothing current, nothing routed), records the
  refusal as `last_failure`, logs it once and parks, as recovery gives
  up on the same refusal. A deploy, or a reload's recovery once the
  cause is fixed, launches the app again; `state.json` keeps the
  version, so a restart meets the same refusal.
- The watchdog is the **single restart authority**: the systemd
  runner creates every unit with `Restart=no`, or systemd and
  liveswap would fight over the same failure.

## Accepted residuals

Findings scored by the repository's triage rule
(`.claude/skills/triage/SKILL.md`) and accepted; the scores are
severity × occurrence × detection, then the fix's size and risk.

| Failure | Where | S | O | D | Product | Fix | Why accepted |
|---|---|---|---|---|---|---|---|
| A relaunch of the running version starts a second instance of the same release in the same release dir, bound read-write (`sandbox.go`), for the overlap — `soak`, then `drain` and the old instance's stop. An app that keeps mutable state in its release dir rather than under `HOME` (its shared dir) may see its two instances contend there. | `deployLocked`, relaunch | 3 | 5 | 3 | 45 | size 3, risk 2 (a copy per instance, or a stop-then-start branch) | Scores to fix; accepted by decision (#234, 2026-10-16). Both fixes cost what the feature exists to avoid: stop-then-start drops every request for the launch time, which the watchdog's restart already does and a deploy never does; a copy per instance doubles the disk of each relaunch and makes two paths to one release (`{release_dir}`, status, GC). The shared dir is already shared by both versions in every deploy, so an app's state there meets the same overlap today; the release dir is the app's code, and nothing of motel's writes under it during a relaunch. An app that conflicts fails the health gate or crashes in the watchdog's view, red and named; the silent case needs state the app chose to keep where every deploy already discards it. |
| A relaunch matches the request's digest against the version's record, not the release's bytes (`recordedPin`'s known limit: a version release GC pruned, deployed again, whose record write then failed). A request carrying the old digest then relaunches the bytes on disk. | `relaunchRefusal` | 3 | 1 | 3 | 9 | size 3 (a pin kept with the release) | The relaunch introduces no bytes: whatever the match decides, what runs is the release that was already serving. Closing it is the same fix the known limit names for rollbacks. |
| A request cancelled before or during `pre_start` does not stop it: the migration runs to its end, then the deploy starts the new instance and the health gate fails it on the cancelled request (phase `soaking`, `deploy canceled while waiting for health`). The new instance runs its startup for that moment, the release is removed, and a retry runs `pre_start` again, as it does after any gate failure that follows a `pre_start`. | `deployLocked`, after `pre_start` | 3 | 3 | 1 | 9 | size 2, risk 1 (a request check before the start); size 3, risk 3 (run the rest of the deploy detached) | Rule 2 holds (it ends red, the cause named); under rule 3 the product is under 20 and neither fix is size 1, risk 1. The shape is the owner's decision (#295, 2026-10-17): the gate aborts the deploy as it does for any client that left. The old instance serves throughout, and a migration that cannot run twice already meets the same retry after any gate failure. |
| A watchdog restart whose command cannot be looked up at that moment for a reason a retry would fix — its runtime under `/usr` (`/usr/bin/node`) missing while its package is removed and reinstalled, or the lookup failing with an I/O error or a passing `EACCES` (`resolveInView` reports every `exec.LookPath` error as a refusal) — is refused at the pre-flight as permanent: the app stays down, unrouted, until a deploy or a reload launches it. | `handleFailure`, a pre-flight refusal | 4 | 3 | 1 | 12 | size 2, risk 2 (retry a lookup refusal under the budget, a branch on the refusal's kind) | Rule 2 holds (it ends red and named: the journal and status carry the lookup's error); under rule 3 the product is under 20 and the fix is not size 1, risk 1. An upgrade never opens the missing-runtime window (dpkg replaces a file by renaming over it), and restart recovery has always given up on the same refusal. |
| A health-failure restart stops the instance — unhealthy, but serving — before its relaunch's pre-flight runs, so a release made unrunnable meanwhile (a reload's edited `command`, an executable the app rewrote) is refused only once nothing serves: the app is down until a deploy or a reload launches it. | `handleFailure`, the stop before `launchVersion` | 4 | 4 | 1 | 16 | size 3, risk 2 (prepare the launch and run its pre-flight before the stop) | Rule 2 holds (it ends red and named: the refusal in the journal and in `last_failure`); under rule 3 the product is under 20 and the fix is not size 1, risk 1. The order predates the pre-flight on relaunch: before it, the same stop was followed by a relaunch that failed at every step. |
| A reload that removes an app waits for a deploy of it in flight (`Destruct`), and every config change after it waits too: a caller with a deadline of its own (`systemctl reload`, the box applier) can give up first though the reload then completes, and a push upload from a client that stalls without closing holds it until the connection ends, since no bound of motel's covers a transfer. | `Destruct`, the blocking `Lock` | 4 | 3 | 1 | 12 | size 3 (`Destruct` cancels the deploy's transfer; or a time bound on uploads, a new limit) | The shape is the owner's decision (#297): the wait is what keeps a removed app's deploy from starting a unit nothing stops. It is named in the journal; under rule 3 the product is under 20. A bound on uploads could fail a legitimate deploy and wants its own sizing. |
| A recovery that gives up records its reason (`recover`) after `ensureRunning` has let go of `deployMu`: a deploy that succeeds in that moment can be followed by the stale reason in `last_failure`, beside a running instance, until the watchdog's first healthy probe of it or the next launch. | `recover`, `setLastFailure` | 2 | 2 | 3 | 12 | size 2 (record the reason at each permanent return, under the lock) | Under rule 3 the product is under 20. It takes a deploy landing within the microseconds between the two, and status shows the instance running beside the reason. |
| A deploy request the old config was still serving when a reload removed its app, reaching the deploy lock after `Destruct` took it, gets a 409 ("a deploy is already in progress") rather than the answer for an app that is gone. | `Destruct`, the lock kept | 2 | 2 | 3 | 12 | size 2 (a removed flag with its own refusal) | Under rule 3 the product is under 20. Only a request already inside the old server as it shut down can meet it (a slow authentication, an HTTP/2 stream opened before the GOAWAY), and the retry the 409 invites reaches the new config, which answers for the app truthfully. |
| A watchdog restart that waits for a deploy holding the lock keeps the budget slot it claimed before the wait: a wait longer than `watchdog_window` lets the slot slide out before the restart happens, so that restart goes uncounted and a crash loop right after gets one restart more than the budget. | `handleFailure`, the wait for the lock | 2 | 2 | 3 | 12 | size 2 (re-stamp the slot once the lock is taken) | Under rule 3 the product is under 20. It takes a deploy longer than the window (ten minutes by default) over a dead instance, and costs one restart per such deploy. |
| A `pre_start` that exits within milliseconds of `deadline` can still read as timed out: `jobResult` prefers a job result already received when the context ends, but not one whose signal is still in flight. The deploy fails red naming the deadline, and the release of a migration that ran is removed. | `jobResult` | 2 | 3 | 1 | 6 | size 3 (a second completion source: a oneshot's transient unit is unloaded on success, so no `Result` is left to ask for) | Rule 2 holds (red, named); under rule 3 the product is under 20. A migration that ends on its deadline has used its whole budget; raising `deadline` is the remedy. |
| A Debian 13 host that passes the tutorial's step 2 (apt's `systemd (>= 257)` floor, `systemd-detect-virt --container`) but whose kernel or container refuses the sandbox's namespaces installs and serves the starter config, and first fails at step 3: `moteld init`'s reload is liveswap's first start. That reload is refused, the probe's error names the cause, and the starter keeps serving; the box's repository, signer and workflow carry over to a fixed or new host. | `probeSandboxCapability`, from `App.Start` | 2 | 5 | 1 | 10 | size 3, risk 1 (a sandbox-check subcommand that step 2 runs as the motel user) | Rule 2 holds (it ends red and named); under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#274, 2026-10-17; #225 scored the same case at occurrence 3, but a host is the operator's choice, so it scores as input). The probe needs the motel user and its lingering manager, which the package's postinst creates, so the earliest any check could run is the end of `apt install`, minutes before step 3, with the same refusal and the same fix. A check in postinst could only warn, since a failed postinst leaves the package half-configured: one line in apt's output, after up to two 30-second probe budgets inside dpkg. And liveswap with no apps runs no probe (`len(a.managed) > 0` in `App.Start`), so the starter config cannot carry one. |
| Releases with no deploy record that proves itself one (deployed before records existed, or whose record write failed) sort after every recorded release, ordered among themselves by their dirs' mtimes. A compromised instance running from one of them can set its own dir's mtime, keep its release, and have another unrecorded one pruned first. No recorded release is affected, nor the two GC holds by rank (`TestReleaseOrderLedger`, "the fallback's limit"). | `newestFirst`, state.go | 2 | 2 | 3 | 12 | size 3 (a birth-time key, with its own fallback where a filesystem reports none) | Rule 2 holds. Under rule 3 the product is under 20 and the fix is not size 1, risk 1. What moves is only which of the releases already first in line for pruning goes first, and each is named in the status (`ordered_by_mtime`) and in the GC line (`placed_by`). It needs two unrecorded releases on disk past the held pair plus a compromised app running from one of them. On a box with records since its first deploy that means two failed record writes as well (occurrence 1). Sorting these releases last is the owner's decision (#299, 2026-10-18): it leaves no app-writable input deciding a prune among recorded releases. |
| A deploy that finds no instance in memory (the watchdog dropped one whose relaunch was refused for good, `dropIf`, or recovery has not launched the app) gives GC no replaced version to hold by rank. If the version that last served came in by a rollback whose record write was lost, its record is at an older deploy, and with `keep 2` that GC can prune it. | `deployLocked` → `gcReleases`, `previous` | 3 | 2 | 3 | 18 | size 2, risk 2 (fall back to `state.json`'s last-served version) | Under rule 3 the product is under 20 and the fix is not size 1, risk 1. It takes two independent faults: the lost record write, and no instance in memory at the next deploy. With `keep 3` or more, that version stays among those kept unless newer ones were deployed since. The GC line names what it prunes (`placed_by`). |
| A deploy token sent just after a start whose liveswap Start takes longer than 5 s (a sandbox probe unit slow at boot or under load; its own timeout is 30 s) is answered 503 with `Retry-After: 1`, and so is a person's read of an app (the client, `motel`, quotes the box's sentence); the templates' `deploy.sh` sends it once more after that many seconds, so the run is red only when the Start takes longer than both waits (two such answers). A request that verified for an app a rejected reload adds (its liveswap Start failed) waits out its 5 s for nothing; the reload is not held (Caddy 2.11.9's http app Stop, on a reload, returns once its servers' shutdowns have begun), and only that server's shutdown goroutine lives on until the request ends. | `Handler.awaitInstalled`, `Handler.awaitRead` | 2 | 3 (a slow start); 2 (a rejected reload) | 1 | 6; 4 | size 2, risk 2 (a longer bound, or a channel the config's Cleanup closes) | Under 20, rule 3. Red and named: the 503 says the box is starting and when to ask again, where the 401 it replaces said the token was bad; a re-run goes through. A bound longer than 5 s would hold a CI run longer on a box that may not be coming up (#473, 2026-11-16). |
| A `scripts/deploy.sh` copied into an app repository from a template of v0.4.0 to v0.7.0 sends the request once more only after a 401, and one from an earlier template never, so the 503 of the row above fails that run, where the templates now send it once more after its `Retry-After` (#524); docs/upgrading.md and liveswap/README.md's status table say the templates' `deploy.sh` does, which is not true of such a copy | `examples/node/scripts/deploy.sh`, `examples/deno/scripts/deploy.sh` (`send`), in an app repository's copy | 2 | 2 | 1 | 4 | size 1, risk 2 (a line in the release's notes; motel cannot change a copy) | Under 20, rule 3. Red and named: the run fails on the box's own sentence, that moteld is starting, and a re-run goes through. It takes a restart and a Start slower than 5 s (the longest window seen on hotserve-1 is 124 ms). docs/upgrading.md says how to refresh a copy (the client-app deploy report, finding 7, 2026-11-16). |
| A reload that changes an app's `deploy_trust` refuses a token that only the new sources accept, with the not-found, from the moment the new config serves until its liveswap Start installs them (0.2 to 0.5 ms measured for a reload's Start, the sandbox verdict being cached): until then the handler checks the pooled app's sources, the serving config's, as before #473's fix. | `Handler.ServeHTTP`, `managedApp.trust` | 2 | 5 (an operator's reload) | 3 | 30 | size 2, risk 2 (check the new config's sources as well, and wait for its Start: a branch every reload's requests run through) | Over 20, so the rule says fix; accepted pending the owner's confirmation, 2026-11-16 (#473's review). The window is under a millisecond, the token is refused at most once in it, and the templates' `deploy.sh` sends a refused token once more 3 s later, when the new sources are installed: a run ends green. In exchange every token the serving config accepts is answered at once across every reload. |
| A deploy that takes the lock after a moteld start, before the background recovery has recorded the instance, sweeps with nothing to keep, so it stops the recorded instance's unit: recovery then relaunches that version where it would have reattached it. Nothing was routed before the deploy either; recovery cannot reattach while the deploy holds the lock. | `deployLocked`, its sweeps (`old` is nil) | 2 | 2 | 3 | 12 | size 3, risk 2 (the deploy recovers first under the lock it holds, or sweeps keeping `state.json`'s handle) | Under rule 3 the product is under 20 and the fix is not size 1, risk 1. Recovery takes the lock first and holds it through the reattach, so it takes two faults: a restart, and recovery's first attempt failing transiently before it records the instance (the manager does not answer `Reattach`, or the app dirs cannot be made) while the manager answers again by the deploy's sweep. Recovery retries on its own backoff (2 s, doubling to a minute). It predates the deploy marker (#317/#318), whose settle adds a sweep earlier in the deploy, before the version check and the fetch, when a marker is on disk. |
| A marker for the version `state.json` names, or for the instance recovery has just relaunched, is taken as a deploy that reached the cutover, and only cleared. A `state.json` can name a version whose release is gone (removed by hand, a partial restore); recovery then refuses it for good, and the remedy, deploying that version again, writes a marker for it. A moteld stop after that deploy extracts and before its `pre_start` succeeds leaves the release kept: recovery waits for a `pre_start` still running, then relaunches the release whether or not it succeeded. | `settleInterrupted`, `ensureRunning`'s relaunch | 3 | 2 | 3 | 18 | size 2, risk 2 (recovery sweeps and settles before it relaunches, a marker newer than the state's `updated_at` being no cutover) | Under rule 3 the product is under 20 and the fix is not size 1, risk 1. It takes two faults: a release missing under the recorded version, and a stop in that window (the redeploy is the remedy, not a fault). The status then shows the version running beside its old successful record. Every other marker case ends with the release removed, proven served, or left on disk with the reason in the journal. |
| A `pre_start` whose start motel could not observe and whose stop it could not confirm (`RunOnce`: the start's D-Bus call failed in transit, then `stopUnobserved` could not reach the manager or see the unit gone) fails its deploy as "may still be running", its release kept, while the manager runs it on. Every sweep but an app's removal leaves a running `pre_start` to finish, so until it ends — at the latest at its unit's `TimeoutStartSec=` (`deadline`, five minutes by default) and stop grace — the app's deploys (after their fetch), rollbacks and relaunches are refused, naming it. The old instance serves throughout and the watchdog leaves an unhealthy one serving; one that crashes meanwhile stays down, the watchdog retrying, until the `pre_start` has ended. | `Sweep` (`spare`), after `RunOnce` | 2 | 2 | 1 | 4 | size 3, risk 2 (remember the unit an unconfirmed `RunOnce` left, and stop it at the next sweep as before #317) | Under rule 3 the product is under 20 and the fix is not size 1, risk 1. It ends red and named: the failed deploy's record names the unit as possibly running, and each refusal names it again. That fix is the stop midway that half-applies a migration, which sparing exists to prevent (#317); the wait is bounded by the unit's own deadline. |
| A non-empty directory at `<app>/deploying.json` fails every deploy that extracts (a URL or push deploy of a new version) until it is removed by hand. The settle reads it as no marker, cannot remove it (`directory not empty`) and goes on; the deploy's own marker write then fails at its rename (`file exists`) before anything is fetched: a 500 naming the path, the version recorded failed, the old instance serving on. Rollbacks, relaunches and recovery go on; each settle logs the directory again, and each deploy, rollback and relaunch runs the settle's sweep first. | `settleInterrupted` → `clearDeployMarker`; `saveDeployMarker` | 4 | 1 | 1 | 4 | size 2, risk 1 (move a marker that is not a regular file aside under a name of its own); size 1, risk 1 (`os.RemoveAll` in `clearDeployMarker`), one-way: it deletes what the directory holds, through a mount under it too | Under rule 3 the product is under 20; the size-1 fix was declined (owner, 2026-10-19): it deletes what motel did not write, whatever the directory holds. `state.json`'s reader deletes nothing, and the temp-file sweep removes only names of its own, and never a directory (the next row). Nothing in motel makes a directory there and no app's view holds the app dir (`sandbox.go`), so it takes root or the motel uid by hand, or a damaged filesystem; a hostile motel uid gains nothing it lacks (T5). The journal names the path at each settle (`is not a regular file`, `directory not empty`). |
| Anything but a directory at the top of an app dir under the name of one of motel's temp files (`.state-*.tmp`, `.deploying-*.tmp`) is removed by the next save of `state.json` or of the deploy marker, and nothing says so: a leftover is known by its name alone. `shared/`, `releases/` and `run/` are not listed. Record pruning does the same to any `*.tmp` in `deploys/`, and logs the file. | `removeOwnLeftovers`; `pruneDeployRecords` | 3 | 1 | 5 | 15 | size 2, risk 1 (only the digits `os.CreateTemp` puts in the name: a detail Go does not document, and `.state-123.tmp` still goes) | Under rule 3's bar, and the fix is not size 1, risk 1. No app can make such a name: inside its sandbox the app dir is a tmpfs of mount points, and it writes only its release, `shared/` and `run/<nonce>/`. So the file came from root or the motel uid, by hand, into a directory that is motel's own and holds no data of the app's: occurrence 1, as the previous row scores a directory put at one of motel's names the same way. A hostile motel uid (T5) can remove the file anyway. The upgrade from a motel without a sandbox, where an app could have made one (Copilot on #371), is one no box will make (#331). |
| A deploy that finds a deploy marker on disk settles it after the relaunch check and before its own version check and fetch (`settleBeforeDeploy`): a sweep keeping the instance in memory, which stops strays, resets leftovers and prunes sockets, and, for a deploy no motel finished, its release removed and its version recorded failed. A request then refused — its version already on disk (422), its URL refused by the allowlist, its download failing — has still made those changes, and a 422 carries the refusal alone. | `deployLocked` → `settleBeforeDeploy` | 2 | 4 | 1 | 8 | size 2, risk 1 (the version check before the settle, except for the marker's own version); size 3 for the fetch's refusals (the old marker held past the new one's write) | Rule 2 holds: the changes are the settle the design gives the next recovery or deploy, made earlier, so the box ends as it would have; the removal and each unit stopped or reset are named in the journal, and the version's record says why. Under rule 3 the product is under 20 and neither fix is size 1, risk 1. The settle precedes the version check because a retry of the interrupted version is what it makes deployable (#318). One restart is enough: one during a `pre_start` leaves the marker for a deploy that lands between the migration's end and recovery's next attempt (its backoff reaches a minute). With no instance in memory the sweep is the one the row on a deploy before recovery describes. |
| `max_token_ttl {env.NAME}` in a `deploy_trust local` block is refused at config load (`invalid max_token_ttl "{env.NAME}"`), though the README says `{env.*}` placeholders are resolved at config load: the duration is parsed when the Caddyfile is, before placeholders are. | `deploytrust.Parse` | 2 | 5 | 1 | 10 | size 2, risk 2 (a string field, resolved in `ResolvePlaceholders` and parsed in `Build`) | Rule 2 holds (refused and named, before anything runs); under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#296, 2026-10-17). Every liveswap duration directive (`health_interval`, `deadline`, …) parses the same way, so this one matches them; the Caddyfile's own `{$NAME}`, substituted when the file is read, works for all of them. |
| An app dir, or a dir it makes, that is a link to a sibling's (`<root>/blog -> shop`, `blog/proxy -> ../shop/proxy`) is still followed outside a deploy. blog's status lists shop's releases as its own available versions, and so does the status a refused URL deploy's or rollback's response carries (a push refused the same way is answered with the refusal alone). blog's recovery reads shop's `state.json`; it and the watchdog's relaunch make and remove a run dir in shop's `run/` and are refused at launch for a linked app dir, `releases/`, `shared/` or `run/`, recovery retrying, backing off to once a minute. A linked `proxy/` launches: blog's pins land in shop's `proxy/`, where shop's sweep removes them, so blog, not shop, goes unreachable. | `status`, `ensureRunning`, `launchVersion` | 3 | 5 | 3 | 45 | size 2, risk 1 (`writeRefusal` in status and before a relaunch, #300) | Scores to fix (rule 3); held by decision (#300, 2026-10-18: the deploy side is fixed, the rest held) until a box runs a link under the root, or renaming or aliasing an app becomes a feature. No box does. Nothing here writes into the sibling's releases or data: a deploy, push or rollback through such a dir is refused before it writes (`writeRefusal`), so a rollback to a listed version is refused and named; a relaunch through a linked app dir, `releases/`, `shared/` or `run/` is refused at launch (`resolveBindSources`), red and named; and the socket prune never follows a link (`linkAt`), so no sibling loses its socket and pin that way. |
| A push refused before its upload is staged (a dir that is not the directory it names, like a 413 or a staging failure) leaves `last_deploy` as it was, where a URL deploy or rollback refused the same way replaces it. | `deployPush` | 2 | 5 | 1 | 10 | size 2, risk 2 (a push refusal through the pipeline's bookkeeping) | Under 20, and not a size-1, risk-1 fix (rule 3). The push's own response is the refusal, a 500 naming the path, the reason and the remedy, and the journal says it with who asked (`deploy failed`, `via`, `remote`). Every refusal of a push before staging already leaves `last_deploy` alone, so a status read after a push tells the same story for each. |
| A deploy's failure body can carry another deploy's `last_deploy`: for a URL deploy or a rollback, `Deploy` unlocks the app before `deployOutcome` reads the status for the response (a push holds the lock until its response is written), so a deploy that takes the lock and ends in that gap, microseconds, replaces it first. The templates' `deploy.sh` then names the body's own cause and no phase, since that `last_deploy` is not of the version it sent; a client reading `last_deploy` without the version check would name the other deploy's phase. | `runDeploy` → `deployOutcome`; `deploy.sh` (`failed`) | 2 | 2 | 3 | 12 | size 2, risk 2 (the status read under the lock, passed out with the error) | Under 20, and not a size-1, risk-1 fix (rule 3). It takes two deploys of one app at once, the second ending in the moment between the first's unlock and its response, and the second's own run names its outcome. The version check in `deploy.sh` exists for this: the phase is missing when the deploy that slipped in was of another version. One of the same version would have to take the lock and fail in a phase within those microseconds (#533, 2026-11-20). |
| A JSON answer that is not the box's and whose `error` is not its first key (a proxy's or load balancer's error page in JSON) has the templates' `deploy.sh` annotate the failure as "see the response above", where it read the last `"error"` anywhere before #533's fix. | `deploy.sh` (`failed`, `lead`) | 2 | 3 | 1 | 6 | size 2, risk 2 (fall back to `field`'s last `"error"`: one more branch) | Under 20, and not a size-1, risk-1 fix (rule 3). Red and pointed at the cause: the script prints each line of the answer as it arrives, so the body is in the log above the annotation. Falling back would let a body whose cause is not first name another key's `error`, the misreading #533 removed (owner's default, 2026-11-20). |
| A streamed deploy cut short (the connection dropped, curl's `--max-time`) is annotated "see the response above" with no phase, where before #533's fix the script took the phase from the last line it got, a phase event. | `deploy.sh` (`failed`) | 2 | 4 | 1 | 8 | size 2, risk 1 (one more arm in `failed`'s `case`, for a last line that is a phase event) | Under 20, and not a size-1, risk-1 fix (rule 3); rule 2 holds: the run is red, curl's error is in the log, and the phase lines streamed so far are printed above the annotation, the last of them the phase it was cut in (#533's self-review, 2026-11-20). |
| A cause holding a character Go's JSON writes as an escape `unjson` does not undo (`\u2028`, `\u2029`, `\b`, `\f`, `\u00XX` for another control character) shows that escape as text in the templates' `deploy.sh` annotation and job summary. `\"`, `\\`, `\u003c`, `\u003e`, `\u0026`, `\n`, `\r` and `\t` are undone. A byte that is not UTF-8 Go writes as U+FFFD itself, not as an escape. | `deploy.sh` (`unjson`) | 2 | 5 | 1 | 10 | size 2, risk 2 (decode `\uXXXX` in general, in awk as `examples/box/bin/apply`'s `unescape` does) | Under 20, and not a size-1, risk-1 fix (rule 3). The escape names the character, the cause is otherwise whole, and the response printed above the annotation is the box's own (#533's self-review, 2026-11-20). |
| An issuer's discovery that failed at start (moteld up before DNS or the route), or its key fetch after a discovery that succeeded, at start or a reload, is tried again by a token at most once a minute from when it began (nothing retries it in the background): deploys are refused until then even once the network is back, and the token that begins the retry is refused too, with the old error; a retry once that discovery and the key fetch after it have ended goes through. | `issuerState.ready`, deploytrust | 2 | 3 | 1 | 6 | size 2, risk 2 (a faster retry after a failure, a second timing) | Rule 2 holds (red and named: the journal's `could not consult` line carries the error); under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#306, 2026-10-20). The minute is the bound on how often traffic makes the box ask an issuer anything; a reload retries at once. |
| A deploy that arrives just after moteld starts (an upgrade, a restart), or just after a reload that adds an issuer the process holds nothing for, is refused while that issuer's first discovery and key fetch run (`under way`, `being fetched for`), and the templates' one retry 3s later is refused too when those two round trips take longer; a re-run goes through. A reload refuses no token for an issuer already held: the keys held stay in use. | `issuerState.ready`, deploytrust | 2 | 4 (start); 5 (an added issuer, operator input) | 1 | 8; 10 | size 2, risk 2 (wait on the first discovery, bounded) | Rule 2 holds (red and named in `refused`); under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#306, 2026-10-20). Waiting on the first discovery is the timing the change removes; the window is once per process start, and the retry covers a fetch under 3s. |
| A refused token's time can still name a configured app by the local work its sources do: each source a name resolves to parses the token and checks its signature against a key it holds under the token's kid (or each key it holds, for a token naming none), whatever issuer and audience the token claims, where a name with no source does neither. Bounded by `MaxTokenLen`: an OIDC source refuses a 2 KiB token in 0.11 ms and an 8 KiB one under 0.33 ms (arm64, measured), per source. No source waits on an issuer. | `authorize`, deploytrust | 3 | 5 | 5 | 75 | size 3, risk 3 (a refusal floor held to the slowest name, with caps on sources and keys tried; built and reviewed in #337, then removed) | Scores to fix; accepted by the owner's decision (#306, 2026-10-20). Six review rounds of a floor each found another way around it (token size, source count, key count, cancellation, load, logging) and each fix narrowed which tokens verify; the asset is whether an app name exists, which its domain or repository often says anyway, and a sub-millisecond difference per source needs many samples through network jitter. The 8 KiB token cap stays: without it a 1 MiB token made the difference 16 ms. |
| An issuer that replaced a key under the same kid is picked up by `systemctl reload moteld`, as the refusal says, only when that reload's discovery succeeds: a reload whose discovery fails keeps the held key and fetches nothing, silently (the held state answers; the discovery error is not surfaced), and tokens under the new key stay refused, still naming the reload. | `issuerState.discover`, deploytrust | 3 | 2 | 3 | 18 | size 2, risk 1 (refetch the held set's keys when a reload's discovery fails) | Under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#337, 2026-10-20). It takes two faults: an issuer swapping a key under its kid, which issuers do not do, and the reload's discovery failing; a second reload once the issuer answers fetches. |
| A reload whose discovery names a moved jwks_uri while a token-begun key fetch on the old set is in flight leaves that fetch's answer in the old set, which nothing reads; a reload while such a fetch is in flight on the same set forces nothing and takes that fetch's answer. A new kid verifies once the new set's own fetch succeeds; if that fails, the token is refused with the fetch's error, named (the row on failed fetches above). | `issuerState.discover`, deploytrust | 2 | 2 | 1 | 4 | size 2, risk 2 (carry the in-flight fetch over, or force a second) | Under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#337, 2026-10-20): two faults — an issuer moving its jwks_uri, and a fetch in flight at that reload — and it ends red and named. |
| A key rotation within a minute of the issuer's last key fetch (a reload, a deploy under another new kid, a token from another issuer — the signature is checked first — or a forged token naming a new kid, began it) is refused for every token until a minute after that fetch, the templates' 3s retry included: that run goes red, and a re-run from then goes through. A forged token once a minute can make a rotation refused for up to a minute after the issuer publishes its key (each such fetch picks up what the issuer then publishes). | `keySet.refresh`, deploytrust | 2 | 5 | 1 | 10 | size 2, risk 2 (let a retry skip the interval) | Rule 2 holds: red and named, the refusal saying the keys were fetched under a minute ago, from when a token fetches them again, and that `systemctl reload moteld` fetches them now (#306, 2026-10-20). Under rule 3 the product is under 20 and the fix is not size 1, risk 1. Skipping the interval for any token would hand the fetch rate to whoever sends tokens. |
| On a box without docs/hardening.md step 5, an app unit's `socket()` under `AF_INET`/`AF_INET6` with protocol 132, 115 or 256 loads `sctp`, `l2tp_ip`/`l2tp_ip6` or `smc` (Debian 13's `modules.alias` carries exactly those; none gates creation on a capability) and gets a live socket into kernel code the sandbox meant to keep out. On every box, a `socket(AF_NETLINK, SOCK_RAW, n)` loads the kernel module for netlink protocol `n` (`nfnetlink`, `xfrm_user`, `crypto_user`, `ib_core`, `scsi_transport_iscsi`), a generic-netlink `GETFAMILY` by name loads any module with a family alias, and a `socketpair()` loads any aliased family's module and runs its create path before the call fails: a compromised app reaches those modules' init and request parsers, and the few requests they answer unprivileged (`crypto_user`'s `GETALG` report, `sock_diag`'s socket dumps): a live netlink socket from the first two routes, nothing from the `socketpair()`. | `sandboxProperties` (`RestrictAddressFamilies=`); the kernel's `inet_create`, `__sock_create`, `netlink_create`, `genl_rcv_msg` | 3 | 3 | 5 | 45 | the seven `install <module> /bin/false` lines of docs/hardening.md step 5, the operator's (size 1 as text; the same file shipped by the `.deb` was built, reviewed and declined 2026-10-22: a modprobe.d file is the whole box's policy, as the `libatomic1` Recommends was in #279); none in systemd for the no-socket loads; blocking `nfnetlink` breaks nftables; dropping `AF_NETLINK` breaks `getifaddrs()` in Node and Go | Scores to fix (rule 2); accepted by the owner's decision (#315, 2026-10-22) as the operator's step, open by default. `TestHardeningStepBlocksTheModuleBackedProtocols` holds the page's one line to the test's own list, the one copy of the seven outside DESIGN-sandbox.md's prose ("Module-backed protocols"). |
| A handle whose caps were marked unknown (a `SetCaps` that failed with the unit unreadable after it) stays unknown through a later `SetCaps` that succeeds but writes no `TasksMax=` — the manager's `DefaultTasksMax` unreadable since the dial, and a tasks cap of the unit's to lift. Status then shows no `caps` though the memory and CPU caps written are in force, and every sync re-sends them, until a relaunch or a restart of moteld reads the unit afresh. | `SetCaps`, `capsUnknown` | 3 | 2 | 3 | 18 | size 3 (an uncertainty per cap, or a read of the unit after every write) | Under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#345, 2026-10-23): two faults — a dial whose `DefaultTasksMax` read failed, then a transport failure across the write and its read-back — and the next deploy or restart settles it. |
| A `SetCaps` whose write the manager applied before the transport failed is logged by `syncCaps` as not applied ("they apply at its next launch"), while the read-back that followed found the caps applied and status shows them in effect. | `syncCaps`, `SetCaps` | 2 | 3 | 1 | 6 | size 2, risk 1 (`SetCaps` returns no error when the read-back holds what it sent) | Rule 2 holds: it ends correct, the caps in force and status saying so; under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#345, 2026-10-23). |
| `configure` runs `syncCaps` on the reload's own path, so a reload while the user manager has stopped answering waits on each capped app's write and read-back (two `pollTimeout`s, 20 s) before Caddy moves to the next app; the caps apply at the next launch regardless, and the journal names the wait per app. | `configure`, `syncCaps` | 2 | 3 | 1 | 6 | size 2, risk 2 (run the sync from the watchdog's goroutine, which `configure` already wakes) | Rule 2 holds: red and named, and the reload ends correct. Under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#345, 2026-10-23). A manager that has stopped answering is the incident already: deploys and the watchdog wait on it the same way. |
| A unit whose `cgroup.controllers` motel can never read (its cgroup path absent from motel's view of the tree: a cgroup namespace between the two, or a path the manager reports that does not exist) on a host whose user manager does not delegate a controller reports its caps under `caps`, as the manager holds them, with no `caps_unenforced` and no journal line; the watcher re-reads at each poll and never succeeds. | `setCapsState`, `readControllers` | 3 | 1 | 5 | 15 | size 3 (a third state in status, "enforcement unknown", on the wire) | Under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#345, 2026-10-23). Two host conditions outside the support matrix at once; on Debian 13 the path is readable and every controller is delegated (measured). |
| The manager's `DefaultTasksMax` is read once, with the dial. A read that fails while the connection stays up leaves it unreadable for the connection's life: every reattach and read-back then takes the manager's resolved default for an operator's cap (`unitCaps`), status shows `tasks_max` at that number for an app with none configured, and each sync re-sends the other caps with the "could not be read" Warn, until a redial. | `get`, `DefaultTasksMax`, `unitCaps` | 2 | 3 | 3 | 18 | size 2, risk 2 (a bounded re-read of the property when the cached value is 0; go-systemd's property get takes no context, so the bound is the dial's) | Under rule 3 the product is under 20 and the fix is not size 1, risk 1 (#345, 2026-10-23). The number shown is the unit's real bound; the kernel is unaffected; a restart of moteld or a dropped connection reads it again. |
| An app whose SIGTERM path breaks on a child it did not spawn — a handler that treats any SIGCHLD as a worker's death, or a drain that aborts on a pid it does not know — loses its grace: the sibling (`withSibling`) is the app's child and dies at the stop's SIGTERM, so the app sees one SIGCHLD then. (A drain that reaps until `ECHILD` does not hang: the sibling dies in the same instant as the SIGTERM reaches the app, and is reaped like a worker.) | `withSibling`, systemd_dbus.go | 5 | 2 | 3 | 30 | none that keeps the grace on 257: under `PrivatePIDs=` any extra process in the unit is the app's child or is reparented to it, so no sibling avoids the SIGCHLD; the alternative is the one-process race of #380 on every stop | The app is PID 1 of its namespace already and has to reap what is reparented to it; the common masters (gunicorn, php-fpm, puma, libuv, Go, the JVM) wait on known pids or ignore an unknown one, so the failure needs an app that aborts on one (#380 review, 2026-10-31). The remedy is systemd 258 (`698ac172aa`), where the sibling can go. Stated in the README beside the sibling. |
| A `daemon-reload` or `daemon-reexec` of the user manager — which Debian's systemd postinst sends every user manager (`SIGRTMIN+25`) on each systemd upgrade — re-reads every running unit's transient file, and two settings do not survive the round trip: `RestrictNamespaces=yes` is written as an empty set and reads back as no restriction, and `TemporaryFileSystem=/dev/shm:…,size=50%` is written `50%%` and read back verbatim. Nothing running changes: an app unit execs once, before the reload. A start whose fork lands after a reload of the same instant runs with the re-read settings, and fails `226/NAMESPACE` on the invalid tmpfs option — red, named by the watchdog or the health gate — before anything runs with the namespace restriction lifted; its next start is a fresh unit. | the manager's transient-unit serialisation (`dbus-execute.c`, v257) | 2 | 2 | 1 | 4 | none in motel: both are the manager's. Dropping `size=50%` (tmpfs's own default) would make the round trip clean, and leave a start racing a reload running unrestricted instead of failing red | Under rule 3 the product is under 20 (#380, 2026-10-31): a reload and a start within the same instant. Measured in the dev-systemd lane (257.13): the properties before and after a reload, the transient file's lines, and under continuous reloads 6 of 40 starts not reaching ready with the namespace probe never succeeding. The option stays for this reason too (DESIGN-sandbox.md, "Sibling IPC closed"). |
| An `env_file` value that is a URL followed by prose holding a `:` and then an `@` before any `/` or `?` (`smtp://mail.example.com:587 contact: ops@example.com`) reads a password that is none (`587 contact: ops`), and every response masks that string under the key's name. | `urlPasswords` (redact.go) | 2 | 5 | 3 | 30 | size 1, risk 1 — but a bound at a space un-reads a password that holds one, which libpq takes as it stands, and that is a secret the log would carry (3 × 5 × 5) | The two cannot both hold; the mask over nothing is named for its key, and the value's shape is the operator's to see there. |
| An admin API on a socket-activated listener (`admin fd/3`, `fdgram/3`) is refused by `moteld validate` and `reload`, and said at `run`, as a TCP one is, though the descriptor systemd passed may be a unix socket: the gate reads the config alone and cannot see what the descriptor is. | `checkAdmin` (cmd/moteld/backupcheck.go) | 2 | 5 | 1 | 10 | size 2, risk 2 (taking `fd/` on trust is fail-open for a TCP descriptor; asking the manager what it passed is a new state) | Red and named, with the remedy in the message (`admin unix//run/motel/admin.sock`, or `admin off`); the package ships no socket unit, and the starter's socket needs none. |
| A `moteld run` by hand on a live box as the motel user (`sudo -u motel moteld run --config <a file>`), or as root with a config that has no liveswap block (or names a liveswap root that is not there, cannot be looked at, or is root's own), with a config that names the live admin socket (a copy of `/etc/motel/Caddyfile` carries `admin unix//run/motel/admin.sock`), always ends in exit 1, since the http app cannot listen on :80 and :443 (as root `EADDRINUSE`, `SO_REUSEPORT` sharing a port only within one uid; as the motel user `EACCES`, without `CAP_NET_BIND_SERVICE`); the harm is what comes before that. Root by hand with a config whose liveswap root exists and is not root's is refused first, before anything is touched (`refuseRunByHand`, cmd/moteld/runcheck.go: exit 1, saying to use moteld.service, `moteld validate` and `journalctl -u moteld`); that took the case found, root's run with a copy of the box's file, whose liveswap recovery in root's own user manager retired the socket each live app is routed through. Any other user goes on, and can harm nothing here: it can neither unlink the admin socket (`/run/motel` is 0750 motel:motel) nor reach the motel user's manager. For what is left, Caddy unlinks the service's admin socket before it provisions any app (`provisionContext`, then `replaceLocalAdminServer` and `reuseUnixSocket`): reloads, `moteld monitor`'s commands and a box push's reload fail (the push ends `unknown`) until a restart. Caddy then starts the apps in map order, so liveswap or monitor may start before http fails. As the motel user, liveswap reaches the service's own manager: it applies the try file's caps to the live units, stops the units of an app the try file leaves out (`sweepUnknownApps`), and takes a deploy in flight as abandoned (`settleInterrupted`), removing its release. Read from the code, not run; the liveswap behaviour is the same on v0.6.1, and monitor's state writes are this branch's, which #478 stops for a process that does not own the state directory | Caddy's `replaceLocalAdminServer` and `reuseUnixSocket` (v2.11.7); liveswap's Start (`recover`, `sweepUnknownApps`, `settleInterrupted`) | 4 | 5 | 3 | 60, for what is left | size 2, risk 2, **Wide** (a dial of the config's admin socket at the gate's `run`, cmd/moteld/backupcheck.go, stopping if a moteld answers; every start of moteld would run through it) | Over the bar, and rule 2 applies (an operator's command, and the box ends neither correct nor named): the rule says fix. Accepted against the rule by the owner's decision of 2026-11-14: no doc tells anyone to run `moteld run` by hand on a box (the checks are `moteld validate` and `journalctl -u moteld`, and docs/upgrading.md says not to), and a guard at every start of moteld is complexity he does not want; the smallest version, the refusal of a process that does not own the liveswap root, is his later request of the same day. `systemctl restart moteld` mends it. Review of the `moteld run` gate, 2026-11-14 |
| A box whose operator runs moteld.service as root on purpose (the unit edited to `User=root`) over the liveswap root the package leaves motel's is refused at every start: the gate cannot tell that start from root's by hand, so it exits 1, which `RestartPreventExitStatus=1` keeps final, and every site is down until the console; the refusal names the root, its owner and the process's user. Nothing in this repository sets a box up that way: the unit says `User=motel`, and postinstall lingers the motel user's manager alone. Without a user manager of root's, such a start was already refused once the config ran an app, liveswap's Start failing its probe of the manager (`probeManager`, read, not run); with one (root lingered, or a root login open), what it did is not traced | `refuseRunByHand` (cmd/moteld/runcheck.go) | 4 | 5 | 1 | 20 | size 1 to 2, risk 2: refuse only when `INVOCATION_ID` is unset, which systemd sets for every process of a unit (systemd.exec(5), since v232; seen set in a `systemd-run --user` unit here, and unset in a login shell), a branch kept for a setup nothing supports, which would also let a root `systemd-run moteld run` through | The rule says fix; accepted pending the owner's confirmation, 2026-11-14: the package's unit runs motel as the motel user, and the owner wants no complexity for a setup no doc makes. Red and named: `chown -R` of the root to the service's user, or `User=motel` back in the unit, mends it; docs/upgrading.md's "Before you upgrade" says how to see the unit's user and put it back. Second review of the `moteld run` refusal, 2026-11-14 |
| A read bound — the journal tail's 16 KiB, the probe body's 4 KiB — that falls inside an `env_file` value holding whitespace leaves the part of it before (journal) or after (probe) the nearest space as a fragment the filter cannot match, when the replacement of other values shrinks the text enough for the kept cap to reach it. `dropUnfinished` removes the unfinished token up to the nearest whitespace, which is the whole of a value without one. | `dropUnfinished` (journal.go), `probeOnce` (health.go) | 3 | 1 | 5 | 15 | size 2, risk 2: cutting at a line instead of a token drops a diagnosis's first or last line for a case that needs a value with a space, printed at the bound, behind several kilobytes of other known values | Three things must hold at once: a value with whitespace in it (a URL password or a sentence, not a token), printed so that the read bound falls inside it, and enough other known values before (probe) or after (journal) it for their markers to pull the fragment under the kept cap. The fragment is at most one space-delimited piece of the value. `deploy_log_lines 0` keeps the app's output on the box. |
| `e2e/bench/observe.sh` names the stack's network `<the directory's name>_default`: with `COMPOSE_PROJECT_NAME` set, or a directory name Compose normalises (upper case, a dot), `docker run` refuses the network and the bench stops before measuring | `e2e/bench/observe.sh` | 2 | 5 | 1 | 10 | size 1, risk 2 | under 20, and the fix is not size 1 and risk 1: reading the network off the running `e2e-motel` container (`docker inspect`) is one line, but no test runs the bench, and running it here would bring up the stack beside the running suites. The failure is loud and names the network. /code-review pass 2 on slice three |
| A response a removed config's observer still holds (a hijacked stream, a long poll open across the reloads) is counted when it ends: into an app no config observes, or into the counts the next first observer has just zeroed, or, ending while `zero` runs, beside it, so one push may carry classes and buckets that disagree by that one response | `observe.go` (`record`, `requestCounts.zero`) | 2 | 2 | 3 | 12 | size 2, risk 2 | under 20: two reloads (the line out, then back) while one response stays open across both, and the cost is that response counted once in the wrong period; holding a generation per handler for every record is a load on the request path the observer is kept free of. /code-review pass 2 on #434 |
| A deploy record written before #604, by a filter that replaced an `env_file` value inside the record's times (a value that is a piece of a time: `API_VERSION=2026-11-19` and a deploy that day), keeps the marker there (`"started_at":"[redacted:API_VERSION]T22:13:20Z"`): the date is not in the file, so `GET /<app>?deploy=<v>` for it is refused by the client ("its started_at could not be read", exit 3), and `motel status` prints its times in the deploy list as unreadable. Measured on `main` before the fix (`TestDeployRecordTimesPassNoFilter`). Since the filter moved to the doors a record is served as stored, its times included | records on disk (`deploys.go`) | 3 | 5 | 1 | 15 | size 2, risk 2 (a record's time that does not read sent as some other time, its write time, which it never held; or the client decoding a record's times raw, as the deploy list already does) | Under 20, and not a size-1, risk-1 fix (rule 3). Nothing can put the date back. The record is rewritten by its version's next deploy, and pruned as every record is (one kept for each version on disk, and the newest `keep` others); only a box whose `env_file` held such a value on the day of that deploy has one. #604 |
| A number or a time that holds an `env_file` value's digits can be set beside a marker of the same value, in the **same** answer or another: the status or a deploy's answer whose failed deploy's tail printed the value (`"detail":{"log_tail":["node: heap limit [redacted:NODE_MEMORY_LIMIT] exceeded"]}` beside `"memory_max":268435456`), or a failed deploy's record and the status once that deploy is no longer its `last_deploy`; a reader, or a CI log that holds the answers, can take the key's value to be that number. Until 2026-11-21 the filter over every body sent a body with both through whole, so it was withheld with the key named; since the filter moved to the doors no filter meets a figure at all. Found by the numbers' PR's third review round | the doors (`redact.go`): a figure is moteld's own and meets no filter | 2 | 5 | 5 | 50 | withhold every answer whose figure holds a known value, which is the failure the numbers' PR fixed (4 × 5 × 1, an app's status withheld on every read) | Over the bar (rule 2: occurrence 5); accepted by the owner's decision, 2026-11-21: figures are motel's own data and are never hidden. What is learnt is that a key holds a figure the reader can already see (a cap that is the Caddyfile's, a size, a measurement); a value that is in no figure stays unknown, and a secret that coincides with a figure's digits by chance is the one case it costs. Nothing ties the marker to the figure; the guard's own withholding named the key and so hinted that the key's digits were in a figure; and a status withheld over a figure is the failure #612 fixed. Under the marker row's reasoning below (#552, 2026-11-17) |
| An answer's raw JSON bytes can spell an `env_file` value its decoded text does not hold, where an escape or punctuation Go's encoder writes joins the app's text beside it: `\u0000` for a NUL the app printed before `0000` spells `00000000` (`[redacted:SECRET]0\u00000000`), `\u003c` before `0ffee1234abcd` spells `c0ffee1234abcd`, and so can any escape Go writes (`\u00XX` for a control character, `\n`, `\r`, `\t`, `\b`, `\f`, `\u2028`, `\u2029`, `\u003c`, `\u003e`, `\u0026`, `\"`, `\\`), several in a row, and the answer's own key names and quotes (a value `log_tail":["` is in every answer with a tail). The `motel` client's human output does the same with its own escapes, `\x00` for a NUL (`termtext.From`, `Tabbed`). The filter reads the app's text where it enters (#667) and never sees what an encoder adds. A value holding U+FFFD is read whole even decoded where the app printed a byte that is not UTF-8 in its place, since the encoder writes each such byte as U+FFFD (and a logs read each run of them, `logLine`). A reader that decodes the answer and prints its text as it is (`jq -r`, a JSON library) sees no form but that one. Every reader that shows the text escaped sees them: the app templates' `deploy.sh`, which pipes the response through `curl` and `tee` into the Actions log, `motel --json` (the body byte for byte), `jq` without `-r`, and the `motel` client's screens and human output. Found by the weekly fuzz run of 3e93435 (`FuzzDoorText`, which now reads the answer decoded) | the doors (`redact.go`), Go's JSON encoder, which writes every answer, and the client's `termtext` | 2 | 5 | 5 | 50 | a filter pass over every finished body, which #667 undid; or replacing at the door every character Go escapes (size 3), which leaves the key names and the client's escapes | Over the bar (rule 2: occurrence 5); accepted by the owner's decision of 2026-12-01. No more is revealed than the app printed: an escaped text is a fixed function of the decoded one, so it tells a reader nothing the decoded text does not. Where the decoded text holds part of the value, that part is the fragment the app printed; where the escapes and key names supply all of it (a value `\u0000\u0000` written with backslashes, where the app printed two NULs; `log_tail":["`), the app printed none of it. A fragment of a value is outside what the filter promises (DESIGN-threat-model.md). Under the figure row's reasoning above |
| A marker names its key, so where the filter replaces a value inside the app's text that also holds text the reader already has, the reader learns that key's value by difference: `listening on blog-[redacted:APP_ENV].example.com` for the app they know as `blog-production`, a path under the app's directory named after the app (`DB_NAME=<app>`) in an error, a word of motel's own sentence in an error (`not healthy within [redacted:K] 5m0s`). Since the filter moved to the doors, moteld's own fields (the app's name, a unit, a socket, a version) are never replaced, so they no longer give the key away. What is learnt is that a key holds a string the reader could already see; a value that appears in no text they know stays unknown. (For a version a deployer named after a value, a viewer can also confirm a guess of that whole version while its record is kept: `?deploy=<guess>` answers 200 for it (500 if its record does not read) and 404 for any other.) | `replaceKnown`, `chooseMarker` (redact.go) | 2 | 5 | 5 | 50 | size 3, risk 3 (markers that do not name their key, with `redacted_env` no longer placing each) | Scores to fix. Older than people's reads: a marker has named its key since the filter was written, so that a CI log tells the operator which variable an app printed. Accepted by the owner, 2026-11-17 (the review of #538), the design question held as #552: for a deploy source it tells nothing the env's owner does not know; a viewer of the app is the new reader. |
| An env file's malformed line whose text before the first `=` is a secret or part of one, at most 21 bytes of letters, digits, `_`, `.`, `-` and spaces and not a valid name, is quoted in the parse error. That text can be: a generated secret under 128 bits that ends in `=` padding and starts with a digit (`openssl rand -base64` of 8, 10, 11, 13 or 14 bytes, or fewer); the part before the first `=` of a longer generated password whose characters include `=` (`pwgen -sy`, KeePass's special characters); a key and a padded value with a space where the `=` belongs (`API_KEY 3q2x8w==` is quoted as `"API_KEY 3q2x8w"`); or a short secret the operator chose and wrote with no key. It surfaces at each launch in the journal; in a deploy's answer, `last_deploy` and its record, as an error's text, which no filter searches (the owner's decision of 2026-11-23, below); and for the box's own secrets file in notify's journal lines and in the refusal `moteld validate` and a reload return, which the box handler sends to the pusher. Nothing masks it: a file that does not parse gives the filter no values. | `invalidEnvKeyMsg` (app.go) | 5 | 5 | 5 | 125 | size 1, risk 1 (never quote the text) | Rule 1 would fix it; the repository's owner chose to keep the quote for a mistyped name (`MY-KEY`, `my.key`, `9LIVES`), the common case, so the error says what to mend, and confirmed it on 2026-11-14. The bound keeps out every generated secret of 128 bits or more, which takes at least 22 characters in that alphabet however it is encoded, and the alphabet keeps out every URL, so no channel URL is quoted whole. |
| The integration suite's end of a scenario (`endApps`, #534) gives the load of its app-less config 60 s. A load whose `Destruct` waits longer for a deploy still in flight times out: the test fails with the timeout named, and Caddy goes on stopping the units while `t.TempDir`'s removal runs, so `directory not empty` may follow it. | `endApps`, `integration_test.go` | 2 | 2 | 1 | 4 | size 1, risk 2 (a longer client timeout) | Rule 2 holds (it ends red, the timeout named); under rule 3 the product is under 20 and the fix is not size 1, risk 1. It needs a test that already failed mid-deploy and a deploy that outlasts 60 s, where the scenarios' configs set `deadline 5s` and their artifact servers are closed before `endApps` runs. |
| The integration suite's `endApps` returns when the root holds no app dir, which only an app's first deploy or launch makes. A scenario that fails while its own deploy is in flight but before that deploy made the app's dir leaves its config loaded, and the deploy can then make `<root>/<app>` while `t.TempDir`'s removal runs: `directory not empty` follows the test's own failure. | `endApps`, `integration_test.go` | 2 | 2 | 1 | 4 | size 2, risk 2 (load the app-less config whenever Caddy answers, an empty root included) | Rule 2 holds (it ends red, the test's own failure named first); under rule 3 the product is under 20 and the fix is not size 1, risk 1. It needs a scenario that already failed and a deploy of its caught between its request and its first directory. |
| A `deploy_refused` for an artifact URL the allowlist refuses says only `artifact url refused`, and for one that does not parse `invalid artifact url`: the reason (no entry covers the host, a port or query parameter an entry does not declare, the parse error) is in the 422 and the journal, not in the operator's channels. Each reason quotes the URL or a piece of it, the deployer's text, which a summary must not carry. | `pinArtifactURL` (`said`) | 2 | 5 | 1 | 10 | size 2, risk 2 (a said for each of `matchAllowlist`'s refusals, so that the deployer-free ones, "not covered by artifact_allowlist (<the entries>)", pass through) | Under 20, and not a size-1, risk-1 fix (rule 3). The summary names the version and that its URL was refused; the deployer reads the reason in its 422 (self-review of the deploy_refused fix, review of 2026-11-20). |
| A rollback (**Run workflow** in the app templates' `deploy.yml`) in a repository with no `MOTEL_URL` variable fails on `deploy.sh`'s own refusal (`MOTEL_URL: set MOTEL_URL to the app webhook, e.g. https://deploy.example.com/example`), with no annotation saying it is a repository variable or where to set it; a push still stops at the build job's `Check MOTEL_URL is set` step, whose annotation says both. A rollback runs the deploy job alone, and the check is the build job's since the workflow became three jobs (review of 2026-11-20). | `examples/node/.github/workflows/deploy.yml`, `examples/deno/.github/workflows/deploy.yml` (the deploy job) | 2 | 5 | 1 | 10 | size 2, risk 2 (the check's step again in the deploy job) | Under 20, and not a size-1, risk-1 fix (rule 3). Red and named: the run fails on its first line naming the variable and its value's shape, and publishes nothing; the first run of a repository made from the template is a push, which gets the annotation. |
| A `MOTEL_URL` whose host is empty (`https:///example`) or an IPv6 literal (`https://[::1]/example`) has the templates' `deploy.sh` ask GitHub for an empty audience, or for the literal with its brackets, where a box's identity is a hostname (the client refuses both as a box's name). GitHub mints its default audience for the empty one. | `examples/node/scripts/deploy.sh`, `examples/deno/scripts/deploy.sh` (the mint) | 2 | 5 | 1 | 10 | size 2, risk 2 (a refusal before the mint: one more branch) | Under 20, and not a size-1, risk-1 fix (rule 3). Red and named: the request fails (curl reads `https:///example` as the host `example`, and says it cannot resolve it), or the box's refusal is followed by the audience the run asked for, to hold against the block's. No doc gives either form (review of 2026-11-20, per-box audience). |
| A **Re-run failed jobs** of the app templates' release job more than a day after its build finds no tarball: the build keeps it as a workflow artifact for one day (`retention-days: 1`), and `download-artifact` fails naming the artifact it cannot find. A re-run of every job builds again and goes through, under the same version (review of 2026-11-20). | `examples/node/.github/workflows/deploy.yml`, `examples/deno/.github/workflows/deploy.yml` (`upload-artifact`) | 2 | 2 | 1 | 4 | size 1, risk 2 (a longer retention, which counts against a private repository's artifact storage) | Under 20, and not a size-1, risk-1 fix (rule 3). It takes a failed release and a re-run of that job alone a day later; red and named, and the whole run's re-run is the remedy. The deploy job fetches the published release, not the artifact, so its re-run alone is unaffected. |
| An operator's rule of every app is named in the operator's words, and its name reaches every app's viewer: on `GET /_motel/apps/<app>/rules` (#581's rules read) and, on `main` since #602, as an alert's name on `GET /_motel/apps/<app>/alerts`. A name that holds another app's (`rule shop_errors threshold 5xx_share > 0.05 for 10m`, no `app`) tells blog's viewer that shop exists, where every other part of an app's answer names no other app. Found in Copilot's round 2 overview of the rules read (#606) | `GET /_motel/apps/<app>/rules`, `GET /_motel/apps/<app>/alerts`; a `rule` line with no `app` | 3 | 5 | 5 | 75 | size 2, risk 2 (a load-time refusal, named by `moteld validate`, of a rule of every app whose name holds another app's name as an `_`-separated word) | Over the bar; accepted by the owner's decision of 2026-11-21. The name is the operator's own word, and a rule named after one app that watches every app is a mistake in the operator's configuration (`app shop` was meant): a guard against it is a branch every load runs through, and it would refuse a sound rule whose name holds a word that is also an app's (`api_latency` beside an app `api`). What a viewer learns is that an app of that name exists, and nothing of it. docs/monitor.md says a rule of every app is shown under its name to each app's viewer |
| An app's logs reader is sent what the filter does not know is secret: the app's customers' data, secrets it made or fetched while it ran that have none of the ten shapes (the row on secrets in no `env_file`), and its own `env_file` values in forms layer 1 does not list (a spelling the list does not hold: the accepted row on 47 of 494 encoder outputs), split across two lines (by the app, or by journald, which stores a line over 48 KiB as several), under 8 characters, or another app's; and a value no instance running now was launched with and the app's `env_file` no longer holds, in a line written while it did (a logs read reaches lines of any age, and the filter knows the file's values now, those moteld has read since it started, and those of the instance it reattached to, read back from systemd, #657): changing a value and launching the app again does not hide the old one in lines already written, so revoke the old credential (logs read plan, measured while the filter still had its entropy layer: 9 of 19 shapes of run-time secret, every kind of customers' data) | `GET /_motel/apps/<app>/logs` (`door.logLine`) | 2 | 5 | 5 | 50 | none in the filter can see what it was never told | The owner's decision of 2026-11-20 (D2): a named residual (DESIGN-threat-model.md, "Residual risks"). Who reads is the safeguard: a `logs` grant the operator gives, its `from` list, and the journal line each read writes with the cursor range sent, from which the operator re-reads on the box exactly what was sent |
| The logs read passes over an entry whose unit fields name another unit, and journald takes those fields from the stream's process, by its pid, when it reads the line: a line the app's main process wrote just before it exited, read after the pid was reused by a process of another unit, is passed over (or given that unit's release, when the other unit is the app's own) | `belongsTo` (logs.go) | 3 | 2 | 3 | 18 | size 1, risk 2 (no net: the identifiers alone) | It takes journald behind and the kernel's pids wrapped round (4,194,304 on Debian 13) inside that moment; the line is in the journal still, `journalctl -t motel-<app>` shows it, and moteld says `lines under an app's identifier from a unit that is not the app's were not sent` with the unit. The net is the owner's, a second one under the identifiers, which no app's line has failed in the integration lane (measured: every line carries the user manager and the app's unit, or neither) |
| An `env_file` value for `HOME`, or for a key motel inherits (`PATH`, `LANG`, `TZ`, `LC_*`), is a known value to the app's filter like every value the file holds, where the sandbox `HOME` and the inherited values are not: one of 8 characters or more (`secretMinLen`) is replaced as a substring wherever it stands in the app's text (a failed deploy's detail, a logs line), so `PATH=/usr/bin` turns `/usr/bin/node` into `[redacted:PATH]/node`, and a `HOME` equal to one of the app's dirs masks that dir. Reachable since #666 for a key moteld itself has (before, a launch with it was refused); a key moteld lacks (`TZ=Europe/Paris` on a box with no `TZ`) launched and was masked before. | `buildEnvFull` (`secrets`), the app's filter | 2 | 5 | 1 | 10 | size 2, risk 2 (a branch that leaves those keys out of `secrets`) | The marker names the key, so the cause is plain. A value in the env file is a known value whatever its key: the file's rule, which a key-by-key exception would make harder to state. |
| After a moteld restart, an inline `env` pair the operator changed, renamed or removed in the config since the app's launch is not one the current spec gives the running instance, so the reattach remembers the unit's old pair as a known value (`rememberRunningEnv`): the app's text (a failed deploy's tail, the probe's body, the logs read's lines) shows `[redacted:KEY]` where that old value stands for the rest of that moteld's life (the filter only adds values: past the app's next launch, until moteld restarts again); an old value that is one of the app's dirs (`env DATA {shared_dir}` renamed to `env STORAGE {shared_dir}`) is masked there too | `rememberRunningEnv` (#657) | 2 | 4 | 3 | 24 | size 3 (the env_file's key names recorded in `state.json` at launch, so the pairs are told apart exactly) | Over the bar: accepted by the owner, 2026-11-22 ("i dont care about that edge case"). The manager keeps no word of which pairs came from the env_file, and every other way to tell them apart misses a value the running instance holds (keying by the inline keys misses a key moved from the env_file to inline; keying by the file's keys now misses a removed one). What it costs is a marker where a non-secret was, never a value sent. /code-review passes 1 and 2 on #657 |
| After a moteld restart, an inherited pair (`PATH`, `LANG`, `TZ`, `LC_*`) whose value in moteld's own environment changed between the app's launch and the restart is no longer one motel puts there, so the reattach remembers the unit's old pair as a known value (`rememberRunningEnv`): the app's text that prints that old value (a line naming the app's `PATH`) shows `[redacted:PATH]` for the rest of that moteld's life (past the app's next launch, until moteld restarts again) | `rememberRunningEnv` (#657) | 2 | 2 | 3 | 12 | size 2 (exclude those keys by key, not by pair), risk 1 | Under rule 3: it takes moteld's own environment to change without a reboot (a reboot launches every app afresh) and then a moteld restart, and what it costs is a marker where a path or locale was, never a value sent. Excluding by key would also drop an `env_file` pair of such a key set while moteld had none. /code-review pass 1 on #657 |
| Text that is not the app's passes as written where the filter over every finished body used to search it for the app's values and shapes: (1) a deployer's version equal to an `env_file` value, in the status, the records, the unit's name and argv; (2) `deployed_by`, the operator's key path and a token's claims; (3) argv, from the operator's Caddyfile, a credential passed as a flag included; (4) an alert's summary motel did not write (an operator's rule, an admin's `moteld monitor send`), a silence's comment, and the alert and silence rows as Alertmanager holds them; (5) other programs' and the operator's text the heuristics ran over: the backups' lines (an app can name a table or an index, sqlite3's words about a damaged copy name it, and a viewer of the box reads that name in `GET /_motel/backups` and in a `backup_*` alert's summary), the rules, and the box webhook's answers (a refusal quoting the operator's own Caddyfile, a token-shaped address in it); (6) moteld's own names, words, times and figures; (7, since 2026-11-23) the summary motel tells about an app's lifecycle, moteld's sentence over a version, a phase, a count or a refusal's reason, never the app's output: a refusal's reason can quote the deployer's version or a path in the release, as the same reason does in `watchdog.last_failure`. Measured in the response-filter spike (`research_notes/response-filter-spike/NOTES.md`, section 5, question 1) | every answer (`RespondJSON`, `handler.go`), the box webhook's (`box/handler.go`), a lifecycle event's summary (`tell`, lifecycle.go) | 3 | 5 | 5 | 75 | a door of its own for each kind that is wanted inside the promise (the alerts reader, the backups reader: about ten lines each), or a filter over every unclassed field (option 6 of the spike: 16 of motel's own values damaged on its census, about 300 more lines) | Over the bar (rule 2: occurrence 5); accepted by the owner's decision of 2026-11-22 (filtering the app's text where it enters, alone; the six kinds were put to the owner by name; the seventh joined on 2026-11-23, when the app's filter came out of `tell`; notify's own filter, which knows the channels' URLs, still runs over every summary): the promise is an app printing one of its `env_file` values while it runs, and none of the seven is that. The first two are the deployer's, who can read the app's environment by deploying; the third to fifth are the operator's or another program's text, which the operator's own grant reads; the sixth and the seventh are moteld's own words, which the filter used to damage (the seventh: a release named like an `env_file` value told as `deployed [redacted:KEY]`). DESIGN-threat-model.md, "What is no longer searched" |
| An error's text is sent as moteld wrote it, in every answer, record, `last_deploy`, `watchdog.last_failure` and alert, whatever the env_file's state: no filter searches it. Four cases put an `env_file` value there: a file the app named after one of its values, quoted in a cleanup's or a pre-flight's error (`cleanup of failed release v2: unlinkat …/<value>: permission denied`, a pre-flight's refusal of a link to it); a health probe's answer that is no HTTP, which Go's client quotes into the error (`net/http: malformed HTTP response "<value> …"`); a probe answered with a redirect whose `Location` does not parse, a transport error that quotes the header (`Get "…": failed to parse Location header "<the header>": …`); and a malformed `env_file` line quoted in its parse error (the row above). Nor is an error's text cut, as on main: Go's client quotes a no-HTTP answer whole, so an app that answers its probe with megabytes puts them in `last_failure` and every status read. Measured by the response-filter spike's attack: with the error net 0 of 946 sink readings held a value, without it 354 (the control, values not in the env_file, 424). Found again by the self-review after the net was taken out | every error's text (`deployLocked`, `handleFailure`, `recover`, `settleInterrupted`, `deployPush`, `failureDetail`'s `log_tail_error`) | — | — | — | — | the error net (built and taken out on 2026-11-23: about 500 lines of code, the env_file read again at each error, a 4 KiB cut, and the tests that held them) | Not scored: accepted by the owner's decision of 2026-11-23. The filter is for an app that prints a value by accident; the first three cases take an app that works at leaking its own value (which can send it anywhere already) or answers its probe with junk or a malformed redirect, and the fourth is the operator's own mistake, which main's answer already quoted. DESIGN-threat-model.md, "An error's text is not searched" |
| A private key the app prints a line at a time into a failed deploy's journal tail is filtered a line at a time: the PEM rule never sees the block, so its lines are sent in `last_deploy.detail.log_tail` and the record. Main filtered the tail as one text and replaced the block; the logs read has always filtered a line at a time, as now. Found by the independent review (round 1), and again by the self-review after the join was taken out | `door.lines` (`redact.go`) | — | — | — | — | the join from a BEGIN line to an END line (built in round 1, taken out 2026-11-23: its own faults, the independent review's round 2) | Not scored: accepted by the owner's decision of 2026-11-23 ("when would a private key ever be logged"). A tail line by line keeps two lines from being joined by a rule across white space and keeps the tail's count of lines |
| A secret that is in no `env_file` (a session token, a presigned URL's signature, a password in a DSN, an API key the app fetched) is hidden from a failed deploy's detail and a logs read only when it has one of the ten shapes the filter keeps, standing at a word's start (a PEM private key, a JWT, a bearer, basic or token credential of 20 characters or more, a URL's userinfo, an AWS key id, the two GitHub token forms, a Slack token, a Stripe key, a Basic credential that decodes): a URL's query, a `password=`, `secret:` or `api_key` assignment and a generated-looking token are sent as the app printed them. Measured in the response-filter spike's logs read (`research_notes/response-filter-spike/NOTES.md`, section 6.4): of 238 such secrets 85 are readable with the ten, 7 with every rule; of 4,032 ordinary log lines 797 were altered with no `env_file` value involved (a request id, a trace id, a hash, a query; up to 68 % of an app's lines) with every rule, 25 with the ten | `shapeRules` (redact.go) | — | — | — | — | the query rule, the assignment rule and the entropy layer, taken out | Not scored: the owner's decision of 2026-11-22, keep the ten shape rules, remove the three. The filter is for an app that prints one of its `env_file` values by accident; what the app made or fetched itself was never inside the promise, and the three rules cost a quarter of ordinary lines to hide part of it. Keep secrets in `env_file` |
| A path or a name of the app's that follows the word `token`, `bearer` or `basic` in its text, 20 characters or more (`loaded token /var/lib/liveswap/blog/shared/api.token`, `token 3f9a…` with a git sha as the version), is replaced by `[redacted:token]` in a failed deploy's detail and a logs read, where the safe list held the app's dirs, its versions and its pins out of the shape rules until 2026-11-23; a path outside the app's dirs after `token` was replaced before as now | the bearer rule (`shapeRules`, redact.go) | 2 | 5 | 1 | 10 | size 1, risk 2: a bearer rule that does not take a run starting with `/` (base64 starts with `/` one time in 64, and such a credential would then be sent) | Under 20, and not a size-1, risk-1 fix (rule 3). It takes an app that logs the word `token` and a space before a path or a version of its own, which is uncommon; the marker names the rule, so a reader sees that something was replaced and where. /code-review pass 1 on the shape-rules change |
| A secret in no `env_file` that has one of the kept shapes is not replaced when it stands straight after a letter, a digit or `_`: every kept rule but the PEM one opens with `\b`. Two ordinary carriers: a JSON log line with an escaped newline or tab right before the token (`{"msg":"push failed, credentials:\nghp_…"}`, where the character before `ghp_` is the `n` of `\n`), and a coloured console logger whose colour code ends right before the value (`ESC[0mghp_…`, the character before being `m`). The rules are main's; on main the entropy layer happened to mask most such tokens when they were random, and nothing does now. An `env_file` value is layer 1's and is hidden there as anywhere | `shapeRules`, `basicCredentialRe` (redact.go) | 3 | 5 | 5 | 75 | size 2, risk 2: new matching logic in nine rules, and it changes what the logs measurement measured | Over the bar (rule 2: occurrence 5); **accepted pending the owner's word**, as the coordinator recommends: the promise covers `env_file` values, and the shape rules beyond them are best effort. It takes an app with JSON or coloured logs that prints a provider token or a JWT which is not an `env_file` value straight after an escape: low. The way to fix it is a later change that makes the rules match there, with the logs measurement run again. Found by the independent review of the shape-rules change |
| A value added to `env_file` after the app printed it stays readable in a deploy's record written before, and in `last_deploy` until the next deploy: the record's app text was filtered with the values known when the deploy ended, and no read filters a record again. The value was in the deploy's own answer too, and so in its CI log, since nothing knew it then. Measured in the response-filter spike (2 of 2; main hid it at the record's read once a launch or a restart had taught the filter the value) | `deployRecord` (`handler.go`), `deployLocked` (`app.go`) | 3 | 5 | 5 | 75 | size 2, risk 2 (filter every record's app text at read: the second pass #553 removed) | Over the bar (rule 2: occurrence 5, an operator's edit of `env_file`); accepted by the owner, 2026-11-22 (the response-filter spike's question 7, put to the owner with both options): the app's text is filtered once, where it enters; a second pass at read is what #552 and #553 removed. What the record holds was already in that deploy's own answer and its CI log; revoke a credential an app printed before it was a secret. |
| While an app's `env_file` cannot be read, a logs read sends each line's time, release and the cursor with the filter's sentence as the line's text, so a follower moves past those lines and is never sent their text by a follow; a tail asked once the file reads (no `after`) sends them, while the journal holds them. Found in the self-review of the filter's move to the doors, round 2 | `appLogs` (`motel_logs.go`), `door.logLine` (`redact.go`) | 2 | 4 | 1 | 8 | size 1, risk 2 (send no cursor while the file is unread: a follower then gets the same lines again on every poll, the TUI and `motel logs --follow` printing them each time) | Under 20, and not a size-1, risk-1 fix (rule 3). Loud and named: each line says the env_file could not be read. An older moteld withheld the whole answer and the client failed |
| An `env_file` value holding a quote, a backslash, a non-ASCII or a control character, or `<`, `>` or `&`, is readable in an app's text when an encoder other than Go's writes that character otherwise than Go does (`\'`, `\u0022`, `\u00e4`, an emoji's surrogate pair, `\x01`, `\u007F`, `\u003C`), and any value, a realistic one too, nested in strings more than once: layer 1 lists the value as written, Go's JSON form, those two with `/` as `\/`, `+` as `\u002B` and `=` as `\u003d`, each escaped once more and PHP's outer `\/`, and no other spelling. Every door sends it (a failed deploy's tail, a logs read). Measured on #651's corpus, 13 made-up values as 38 encoders of seven runtimes wrote them (`TestRedactorRuntimeEscapes`, `testdata/escapes/runtime-escapes.tsv`): 47 of 494 outputs readable, by class 22 a non-ASCII character as `\uXXXX`, 15 a control character or DEL escaped, 7 a quote or a backslash, 3 `<`, `>` or `&` in upper-case hex or beside `\/`; none of the 190 outputs of the five values a provider or a generator issues (a base64 key, a URL with a query, hex, a word with digits, a value holding `=`), which were 18 readable before the list grew; the corpus nests once. A provider's JSON credential kept whole in `env_file` (a service account's key file) holds quotes, so it is readable under .NET's writer; its private key still meets the PEM rule. The new spellings are not applied to a value's base64, hex or URL-escaped forms, so a value the app base64-encodes itself and logs through PHP's or .NET's default writer (`\/`, `\u002B`) is readable, as on main; in none of the 494 outputs (self-review round 1; the owner's to confirm, the alternative being 3 to 12 more forms a value). So is a value holding both a quote or a backslash and `&`, `<`, `>` or U+2028 (a JSON blob with a URL's query in it) under an encoder that escapes the quote but writes `&` as it is (Node, Python, Ruby, Jackson, slog, zap): Go's form escapes both, the value as written neither; a URL password inside it is still hidden on its own (self-review round 2; the owner's to confirm, the alternative being one more seed form, Go's JSON with HTML escaping off). A value written in `env_file` with an escape sequence as its own characters (`abcd\tefgh`, a backslash and a `t`), which the app prints decoded (a tab), is printed in no listed spelling, and Go's encoder escapes the tab again, so the answer's raw bytes show the value as `env_file` has it, while its decoded text shows the tab (the row on an answer's raw bytes, above). Unlikely: it takes a value a person chose with punctuation or accents, or a JSON credential, printed through such an encoder, or a line nested twice | `secretForms` (redact.go) | 5 | 5 | 5 | 125 | size 3, risk 2 (#651's general matching: a pattern per value that reads every escape, or a pass that undoes them) | The owner's decision of 2026-11-25: a short list of literal spellings fitted to the realistic values, not a general pattern; the 47 are its accepted cost. The corpus test pins the count, so a change to the list that moves it either way is seen |
| `TestRedactorRuntimeEscapes`' measure (`undoEscapes`, copied from #651) reads a high surrogate's `\uXXXX` and the `\uXXXX` after it as one pair even when the second is no low surrogate, writing U+FFFD and dropping the second: an output so spelled could count as hidden when it is readable, and the pinned count would not see it. No output of the corpus holds a lone surrogate. Self-review round 1 | `redact_escapes_test.go` | 3 | 2 | 3 | 18 | size 1, risk 2 (join the two only when the second is a low surrogate) | Under 20 and not size 1, risk 1. It needs a corpus line no encoder of it writes; the corpus is fixed testdata, and a new line is read against the measure when it is added |
| A copy of the templates' `deploy.sh` from before #556, run against a box from #556 on, knows the box's refusal by its old 401 and sentence (`invalid or missing deploy token`), which the box no longer sends (it answers Go's own not-found): every refusal reads as a 404 `404 page not found`, it does not send a refused token once more 3 s later, so a deploy that comes as the issuer changes its signing key fails where a resend would have gone through, and it prints no checklist of what the box must trust. | `examples/node/scripts/deploy.sh`, `examples/deno/scripts/deploy.sh` (`boxrefused`), in an app's repository | 2 | 3 | 1 | 6 | size 1, risk 1 in motel (done: the new copies know both answers); none in a copy motel does not hold | A red run, its 404 shown, and a re-run goes through. The copies live in the operators' repositories, beyond any change here; the release notes tell them to take the new `deploy.sh`. The owner chose Go's not-found for every refusal (#556) |

**Owed** (over the bar, not yet fixed):

| Finding | S | O | D | Where the fix lands |
|---|---|---|---|---|
| A `HOME` inside the view that does not exist gets no warning (`homeOutsideView`, sandbox.go): an `env_file`'s `HOME=<shared>/home` whose directory was never made launches silently, and npm or pip then fails with the ENOENT naming no cause that the warning exists for. Existing behaviour, reachable since #666 (a `HOME` in `env_file` or inline `env` was refused before). Found in the coordinator's review of #670 | 2 | 5 | 3 | the owner's call: a launch check that the `HOME` exists (a new guard), or an accept as the operator's own slip |
| One app's output can cost every other app's journal lines: journald limits a writer by its unit of the system manager, and every app is `user@<uid>.service` there, so an app that floods (100,000 lines measured) leaves another's written a second later out (0 of 20), the deploy tail of a failed deploy among them, and a logs answer cannot know what was dropped; journald names no app (`Suppressed … messages from user@<uid>.service`) | 3 | 5 | 5 | #628; docs/people.md says it meanwhile |
| A secret pasted alone on an `env_file` line, base64 with its `=` padding (`dGhpc2lzYXNlY3JldA==`), parses as a variable named after it whose value is `=` or empty, so the app's filter's known-value layer never learns it (`buildEnvFull`, `NewRedactor`: values under `secretMinLen` are skipped, names are not values). An app that prints its environment (a journal tail, a probe's body) sends it out in a deploy's response: no shape rule matches it. Wide: every app's deploy responses. Found reviewing box/no-secret-taken-for-a-name (2026-11-14) | 5 | 5 | 5 | its own liveswap PR, with the owner's go (size 2, risk 1–2): the name of a pair whose value is empty or only `=` signs becomes a known value when it is `secretMinLen` or more, under a fixed label such as `[redacted:env_file line]`, never `[redacted:<KEY>]`, which would print it, and kept out of the `redacted_env` list |
| A bind mount can give two apps one directory, or put one app's data inside another's: an fstab source another app also uses, or a whole app dir mounted at another's. A mount resolves to itself, so the launch check (`resolveBindSources`) passes it: blog launches on shop's data, writable, and nothing says so. | 5 | 5 | 5 | #308, to design: equal `(st_dev, st_ino)` alone misses a source nested in another's; when to check, what to refuse and what to say are open there. Until then, the README's bind-mount advice says the source must be the app's own |
| The app templates' release job (and liveswap/README.md's recipe) creates its tag with no `target_commitish`, so GitHub puts a new tag on the default branch's head when the release is made, not on the commit the run built: a push that lands while an earlier run is between its checkout and its release leaves that run's tag, named for its commit, on the later commit. The tarball and the box's version are the built commit's; only the tag's code is not (review of 2026-11-20, pre-existing; the jobs' split widens the window by the build job's length) | 3 | 5 | 5 | `examples/node/.github/workflows/deploy.yml`, `examples/deno/.github/workflows/deploy.yml`, the recipe: `target_commitish: ${{ github.sha }}` (size 1, risk 2). Not made here: softprops/action-gh-release documents a 403 for `github.token` creating a tag on an older commit, so the change may turn the race from a mis-placed tag into a red release; it needs a run in a real repository first |
| A re-run of every job of an app template's run that deployed replaces the release's `app.tar.gz` with the rebuilt tarball (softprops/action-gh-release's `overwrite_files` defaults to true), which the box refuses with a 422: the release page then holds bytes that never ran under that version, while the box runs the first build (review of 2026-11-20, pre-existing: the single-job workflow re-uploaded the same way) | 3 | 5 | 5 | the templates' release job. Not made here: `overwrite_files: false` keeps the deployed asset but leaves the wrong one in place after a deploy that failed (a release built on the wrong runner, then set right and re-run), whose remedy the templates' `deploy.sh` names; the fix needs a choice between the two, the owner's |

## Resource caps

Per app, `memory_max`, `tasks_max` and `cpu_quota` (liveswap.go
`AppConfig`) become the unit's `MemoryMax=` (with `MemorySwapMax=0`),
`TasksMax=` and `CPUQuotaPerSecUSec=` on every unit of the app — the
instance and the pre_start — rendered by `capProperties`
(systemd_dbus.go) beside the sandbox set. A unit with none set gets
none of the properties, so the manager's defaults stand unchanged. A
running instance gets a reload's values through `SetUnitProperties`
(runtime) rather than at its next launch: `syncCaps` (app.go) runs
with every install of a spec (`configure`, `rollbackConfig`), after a
reattach (ensureRunning) and at every publication of an instance
(`publishInstance`: a deploy launches from the spec it snapshotted,
and a reload during its fetch or soak would otherwise reach only the
instance being replaced), compares the spec's caps
with the handle's — what the manager last applied, or read back at
reattach (`propCaps`) — and sends every cap when they differ: an
unset memory or CPU cap as infinity, their default, and an unset
tasks cap as the manager's `DefaultTasksMax` (read once per
connection), because an unset `TasksMax=` means that default, not
infinity — infinity would lift the manager's own 15% bound from the
unit, unless infinity is what the manager was configured with, in
which case it is the default and the lift goes there. A unit the
handle knows carries no tasks cap gets no `TasksMax=` written at all:
there is nothing to lift. A lift writes the default's number into the
unit, and on 257 that leaves a de-capped unit where an untouched one
already is (measured below: a change of `DefaultTasksMax=` followed
by `daemon-reload` or `daemon-reexec` moves the manager's report of
an untouched unit's `TasksMax` and not its `pids.max`), until its next
launch. With the handle's caps unknown the lift is written whatever
the unit may carry. The same number is the reason a reattach cannot take the
manager's word for a tasks cap as it stands: the manager reports an
unset `TasksMax=` resolved to its default (a number, never
"infinity"), so a reattach reads a `TasksMax` equal to
`DefaultTasksMax` as unset (`unitCaps`). With the default unreadable
a lift leaves the unit's tasks cap alone and the handle keeps
reporting it. Status reports the handle's (`caps`). `memory_max` has
a floor of 1 MB and `cpu_quota` a ceiling of 100000% (`minMemoryMax`,
`maxCPUQuota`, caddyfile.go): below the one the unit cannot exec,
above the other is no box, so the line is a mistyped one, refused by
name rather than accepted as no cap at all.

Measured 2026-10-22 on multipass VMs (2 vCPU, 2 GB, no swap): Debian
13 (systemd 257), Ubuntu 24.04 (255), Ubuntu 26.04 (259), with the
caps set on a sandboxed transient unit of a lingering user's manager.
What the design rests on:

- `user@.service` delegates `cpu memory pids` on all three, and on
  Fedora 43 (258): the three caps are the whole set a user manager
  can hold; the kernel reads back each value given, and a write from
  inside the unit is EROFS (`ProtectControlGroups=`).
- `set-property --runtime` on the running unit changed `memory.max`,
  `pids.max` and `cpu.max` with the same pid, and cleared them to
  `max` again — the live path.
- A `MemoryMax=` hit ends as `Result=oom-kill`, `ActiveState=failed`
  (`OOMPolicy=stop` is the default on all three), which the runner
  already reads as a crash; `memory.oom.group` is 0, so the kernel
  kills the one process, and the stop policy takes the unit.
- `TasksMax=40` against a fork loop: a `sh -c` command died with
  status 2 at the first refused fork; Python kept running with 39
  children and 61 refusals. Idle threads: Node 7 (11 under ten file
  reads), Deno 8.
- Without caps: a fork bomb is bounded at `DefaultTasksMax=15%` of
  threads-max (2273 at 2 GB) under a user slice at 33%; at the bound
  the system manager answered in 0 s, a new user unit started in 0–2 s,
  `stop` took 2–5 s. A leak was killed by the global OOM killer after
  35–49 s, the leaker first (`oom_score_adj` 200 against motel's 0:
  systemd's defaults for a user manager's units and a system service,
  not motel's setting),
  sibling and managers untouched; the box's responsiveness during
  those seconds was not measured, and a box with swap would thrash
  longer.
- The real victim is a sibling: under the bomb a second app's requests
  hit a 10 s timeout on Debian 13 and Ubuntu 24.04 (1.3 s on 26.04)
  while a server in `system.slice` kept a 5–9 ms median (the root
  splits CPU 50/50 between `system.slice` and `user.slice`).
  `CPUQuota=50%` or `CPUWeight=10` on the offender brought the sibling
  back under 200 ms.
- `systemctl set-property user-<uid>.slice …` applies live and persists
  on all three; a drop-in plus `daemon-reload` does not re-apply on
  257 (the manager shows the new value, the kernel keeps the old) and
  does on 255 and 259. Docs say set-property.
- Ubuntu 24.04 and 26.04 refuse the sandboxed unit outright under their
  default `apparmor_restrict_unprivileged_userns=1` (exit 218); with
  it 0 every number above matched Debian.
- Measured 2026-10-23 on Debian 13 (257): an uncapped unit's cgroup
  carries the memory and pids controllers and not cpu (CPU accounting
  on cgroup v2 needs no controller), so a reload that gives a unit its
  first `cpu_quota` is what makes the manager enable cpu on the unit's
  path. The runner's own path — `SetUnitProperties`, then a read of
  the unit's `cgroup.controllers` — found the controller present at the
  reply in 40 of 40 rounds, and gone again at the reply to the lift:
  the manager realises the cgroup before it answers, so the enforcement
  list read right after a write is current, and nothing recomputes it
  between writes.
- Measured 2026-10-23 on Debian 13 (257): a change of
  `DefaultTasksMax=` (user.conf.d, then `daemon-reload` or
  `daemon-reexec`) reaches no running unit's kernel limit. An untouched
  unit reports the new `TasksMax=3000` from the manager while its
  `pids.max` stays 2273; a unit whose `TasksMax=` was set to the old
  default reports and holds 2273; a capped unit keeps its cap. So a
  lift to the default's number leaves a de-capped unit where an
  untouched one already is, until the next launch — and the manager's
  report of an untouched unit's `TasksMax` is not what the kernel
  enforces after such a change (the same quirk as the slice drop-in
  above). Measured on 257 only: on 255 and 259, where a
  `daemon-reload` does re-apply a slice drop-in, an untouched unit
  may follow the new default while a lifted one holds its number; both
  are outside the support matrix and were not measured.

A cap the host cannot enforce is named, not refused: the manager
accepts `MemoryMax=` on a unit whose cgroup the memory controller does
not reach (a container's user manager), so at adopt, at reattach and
after every live write the runner reads the unit's
`cgroup.controllers` (`readControllers`, `missingCaps`), warns when a
cap first appears in the list, and status lists those caps as
`caps_unenforced` rather than under `caps`. A reading that fails
leaves the last one standing, and the list is recomputed from it for
the caps as they now are; a handle with no reading yet claims nothing
either way, and the watcher reads again at each poll until one
succeeds (on a supported host the first succeeds). Refusing the launch, as the sandbox probe does for its
namespaces, was considered and not taken: a cap is availability, not
isolation, the hosts in question are outside the support matrix, and
a refusal would turn a host change into an outage for every capped
app. The infinity sentinel (2^64−1) is refused as a `memory_max` at
validation: the handle would report it as a cap and a reattach as
none.

Accepted: `memory_max` applies to the pre_start too — a migration
needing more than the server is raised like any other cap, and the
deploy's response names the OOM kill. A cap the manager refuses to
set live (a stale connection) applies at the next launch and the
journal says so; the next reload, a publication or a reattach tries
again, nothing in between does. The failure is ambiguous (the manager
may have applied the properties before the transport failed), so the
runner reads the unit back and takes the manager's word for the
handle's caps; with the unit unreadable too the caps are marked
unknown, which no sync takes as "already applied" and status does not
report as in effect, until a SetCaps succeeds.

## Non-goals

- Post-promote *auto*-revert. Rollback is an explicit operation —
  `POST /<app>?rollback=<version>` relaunches an on-disk release. The
  watchdog restarts the same version; it never auto-reverts.
- Multi-node or any cluster awareness.
- Resource limits beyond the three a user manager can set (`memory_max`,
  `tasks_max`, `cpu_quota` — see "Resource caps"): IO and cpuset caps
  need controllers `user@.service` does not delegate (measured on
  systemd 255, 257, 259); a CPU *weight* directive is one property
  away and waits for a case.
- Prometheus metrics (deploys_total, duration).
- Deploy queueing; 409 + CI retry is the queue.
- Windows.

## Open questions (with leans)

1. **Deploy events** — emit Caddy events (deploy_succeeded/_failed) so
   users can wire notifications. Lean: yes, cheap and composable.
2. **Admin endpoints** (`caddy liveswap status/rollback`) alongside the
   webhook. Lean: later; the webhook + status JSON covers CI and cron.
3. **Metrics.** Per-app request counts are the response observer's
   ("The response observer"), pushed with the units' cgroup numbers by
   the metrics store (notify/DESIGN-metrics.md); deploy counters, the
   non-goal above, are not.
4. **Config-change restarts** — an explicit "apply now" admin action
   instead of waiting for the next launch. A rollback to the running
   version, or a deploy of it with the same artifact, is that action
   through the webhook (Behavior specification); the lean is to add
   no admin endpoint beside it.

## History

Dated one-liners; the full text of each is in git.

- 2026-08-17 (v0.1.0) — v1 shipped with an exec runner: apps as child
  processes in their own process group, restarting with the binary.
  The continuous watchdog was a stated non-goal.
- 2026-08-18 (#28) — Watchdog shipped as a follow-up, on by default.
- 2026-08-28 (#29) — Shared deploy secret replaced by `deploy_trust`
  (OIDC + local key).
- 2026-08-29 (#34, `17f1a04`) — Exec runner replaced, not fixed, by the
  systemd transient-unit runner on the motel user's manager; units
  survive a moteld restart (`Reattach`). The test lane it needed is
  a privileged systemd container.
- 2026-09-02 (#40) — Every unit sandboxed; see DESIGN-sandbox.md.
- 2026-09-09 (#52) — A relaunch renders from the current spec: written
  down as the rule rather than the record growing a launch
  disposition, and status now reports the unit's own `ExecStart` so
  the drift is visible. `pid` left `state.json` with it.
- 2026-10-10 (#188) — Deploy auth became the leaf package
  `deploytrust/`: the `deploy_trust` grammar, sources, verifiers, the
  limiter and the webhook preamble, which now returns who the token is
  (`Identity`, the claims included) or a `Refusal` the caller writes
  through its own filter. The box webhook authenticates through it on
  the same limiter. `NewRedactor` and `RespondJSON` give it the
  response filter. One visible change: an app name carrying a control
  byte or invalid UTF-8 is Go-quoted in the two auth journal lines, as
  a refusal already was. Nothing else changed.
- 2026-10-16 (#234) — A deploy or rollback to the running version
  relaunches it from its release on disk (same artifact only, by
  digest; a push's upload is hashed and recorded as its pin from here
  on) instead of being refused; the two instances share the release
  dir for the overlap, recorded as an accepted residual.
- 2026-11-06 — A security sweep: `moteld validate` and `reload` refuse,
  and `run` says, a config that runs apps with the admin API on TCP
  (cmd/moteld's gate; scored 5×5×5), unless the liveswap block says it
  is meant (`allow_tcp_admin`, for the e2e rig whose runner drives the
  admin API over the network); a URL password net/url does not read
  (an unescaped `#`, a bare `%`, a space) is a known value all the same
  (3×5×5), and one holding `/` or `?` is no longer read short; recovery
  sweeps the staged artifacts a stop left in `tmp/` (3×4×5). The
  entropy bar's gap under 23 characters stays owed. Copilot's two
  rounds on #407: the gate loads each `--envfile` first, as Caddy does,
  the file read whole so a key's last assignment wins (5×5×5); an
  abstract socket (`unix/@name`) is refused as TCP is; a unix socket
  no app's view may hold — not under the liveswap root, whose
  directories are bound into the apps' sandboxes, nor under the base
  view every sandbox holds read-only (`AdminSocketInView`, 5×5×5), and
  named whole, since a relative path (`unix/admin.sock`) is Caddy's
  working directory's to place, which the gate cannot see (Copilot's
  fourth round, 5×5×5); a config that is not a regular file (stdin, a
  pipe), which the gate had left to Caddy unread, is refused at
  `validate` and `reload` and said at `run`, since the gate cannot see
  whether it runs apps with the admin API on TCP (Copilot's fifth
  round, 5×5×5);
  recovery's sweep of `tmp/` asks `linkAt` first, as GC does; a
  percent-encoded URL password on a later authority is registered
  decoded too.
- 2026-11-07 — The response filter's first layer runs as a failed
  deploy's detail is built, before the journal tail and the probe body
  are cut to their caps (`failureDetail`; the probe reads 4 KiB and
  keeps 512 bytes after the replacement): a cap that fell inside an
  `env_file` value left a fragment the filter could not match and no
  heuristic could see (scored 3×5×5; size 2, risk 1). The values held
  to are the launch's own (`launch.secrets`), so no file is read and a
  file that went unreadable since costs the record nothing, as
  `recordRedactor` asks; the keys found travel in the result's
  `redacted_env`, which the filter hoists into the body's own
  (`withField`). The token a read's own bound cut in two — the
  journal's 16 KiB, the probe's 4 KiB — goes too (`dropUnfinished`),
  since a replacement that shrinks the text can carry that fragment
  under the kept cap (self-review, 3×2×5); a value with a space in it
  is the residual row. The entropy bar follows
  the token's length (`log2(len) − 0.3`, up to 4.5), measured against
  the repository's own tokens; the owed row is paid as an accepted
  residual with the numbers, and the steeper bar first proposed is
  declined there. An assignment is judged by its parts, so a setting
  stays readable and `KEY=<secret>` keeps its key.
- 2026-11-11 — The response observer, `observe`: per-release
  counts of an app's responses (class, time to headers, cache verdict),
  measured on the request path before and after (part of #418, slice
  three of notify and metrics).
- 2026-11-14 — The webhook and the box webhook decide who may take
  which action through one table, `access.Decide`, behind a route
  table each, in place of a switch on the method ("Who may take which
  action"). Every answer is unchanged.
- 2026-11-16 (#473) — A valid deploy token in the first moments of a
  start, before liveswap's Start installs its app, is checked against
  the config's own sources and waits for the install (at most 5 s, then
  503 with `Retry-After`) instead of getting the refusal. Measured
  before: refused in 10 of 20 restarts.
- 2026-11-23 — The app's filter moved to where the app's text enters
  (the owner's choice of 2026-11-22): a failed deploy's tail, probe
  body and `Location`, and a line at the logs read, each filtered once,
  as text, into a field typed `wire.AppText`; no filter runs over a
  finished answer, so moteld's own data is never replaced and no answer
  is withheld whole; every string field of the wire types is classed.
  An error's text is sent as moteld wrote it (the owner, 2026-11-23).
  Measured in the response-filter spike's client test against main:
  the outputs that are the truth 12,394 to 19,818 of 19,890; the 72
  others keep a marker in an alert's summary.
- 2026-11-23 — The app's filter keeps known values and ten shape
  rules (the owner's decision of 2026-11-22): the URL query rule, the
  assignment rule and the entropy layer go, and with them the safe
  list that held names out of the entropy layer. Measured on the
  spike's 4,032 ordinary log lines: altered with no `env_file` value
  involved 797 to 25.
