# DESIGN — metrics

This document describes the present: what is built, why, and what it
promises. History lives in git (`git log -- notify/DESIGN-metrics.md`);
the "History" section at the end holds only dated one-liners.

**Status: experimental, slice two** of notify and metrics, stacked on
slice one (notify/DESIGN-notify.md, PR #422), **with slice three's
response observer** ("The response observer") and the operator's `rule`
lines over its numbers, the post-deploy comparison among them
("Operator rules"). Opt-in twice over: nothing
runs without the monitor block's `metrics` line, and the package only
Suggests `victoria-metrics`. Slice one's Owed rows that barred a production box
landed with #424; not for production boxes until this document's own
"Owed" rows marked so land.
Normative for what is built: a change that cannot hold a line here
changes the line in the same PR, with the reason.

Why a sibling of DESIGN-notify.md and not more sections in it: the
store is its own line of the monitor block, its own setup
(`--metrics`), its own package and units, and its own entries in the
threat model; it reuses notify's engine and render, which
DESIGN-notify.md describes and this one cites. The code is in the same
module (`notify/`, files `metrics*.go`) and the same Caddy app
(`monitor`), because the store's rules are rendered from the monitor
block's receivers and its chain events go through notify's engine; a module of its own would
export half of notify. The import direction is kept: liveswap knows
nothing of it, and reports through two interfaces it owns.

**motel measures; Debian's VictoriaMetrics stores; vmalert evaluates;
Alertmanager delivers.** motel pushes its metrics registry to a store
that listens on TCP only inside a private network namespace, reached
from the host through one unix socket; vmalert, in the same namespace,
evaluates a rule file motel renders and posts to motel's Alertmanager
at a listener Alertmanager holds in the namespace; `GET /<app>` gains a `metrics` object
from fixed queries over the socket.

## The requirements

From #418 and #137 (requirement 7 of the fresh-slate draft), without
their solutions:

1. **Numbers per app and for the box**, kept for days, queryable after
   the fact, with no new listener and no new credential.
2. **Rules over the numbers**, reaching the same audiences as motel's
   own events (the operator; an app's deployers for its app).
3. **A deployer reads their app's numbers** on the route and with the
   credential they already use (`GET /<app>`, the deploy JWT), and
   nothing of the box or of other apps.
4. **motel never acts on a metric**: no refused cutover, no rollback.
5. **Exposed to an operator's own scraper** (the admin `/metrics`).
6. **The chain watches itself**: a store or evaluator that stops is
   told, not discovered.

## The shape

| Piece | What | Where |
|---|---|---|
| The namespace | `motel-metrics`, holding a loopback only | `motel-metrics-netns.service`, a oneshot (`ip netns add`, `lo up`) |
| The store | Debian 13's `victoria-metrics` 1.112.0: storage, MetricsQL, its own scrapes (no vmui: Debian builds it without, "Viewing") | Debian's unit with motel's drop-in (`notify/units/metrics/10-motel.conf`): `NetworkNamespacePath=`, `-httpListenAddr=127.0.0.1:8428` inside it, `-retentionPeriod=14d`, `MemoryMax=384M`, `-memory.allowedBytes=96MiB`, an `ExecStopPost=` that names a kill at the limit ("An app's series") |
| Its listener | `/run/motel-metrics/vm.sock`, 0660 root:motel (`motel-vm.socket`) → `systemd-socket-proxyd` in the namespace (`DynamicUser=yes`, no capability) → `127.0.0.1:8428` | no TCP port in the host namespace |
| vmalert | from the same package (Debian 13 has no `vmalert` package): evaluates `rules.yml` every minute, keeps its alert state in the store | `motel-vmalert.service`, `User=_victoria-metrics`, in the namespace, `MemoryMax=128M` |
| Its outlet | `127.0.0.1:9093` bound **inside** the namespace (`motel-am-metrics.socket`) and handed to Alertmanager itself, beside `/run/motel-notify/am.sock`; Alertmanager's drop-in `20-motel-metrics.conf` has `Wants=`, `After=` and `PartOf=` it | vmalert speaks TCP only, to its datasource and its notifier (unix_socket_test.md); Debian's Alertmanager 0.28.1 serves every listener systemd passes it (exporter-toolkit's `ServeMultiple`) |
| Its config | `rules.yml` (rendered by motel at every config load) and `scrape.yml` (written by setup), 0640 | `/var/lib/motel-metrics`, 2750 motel:_victoria-metrics (setup makes it) |
| motel's part | the monitor block's `metrics` line, the push, the per-app collector, the rules render, the watch of the chain, `metrics` in `GET /<app>`, `moteld monitor setup --metrics` | `notify/metrics*.go`; liveswap's `AppSamples` and `MetricsSource` (liveswap/appmetrics.go) |
| The response observer | `observe <app>`, a handler the operator writes first in an app's site or route: its responses by class, time to headers and cache verdict, per release | liveswap/observe.go ("The response observer") |

Every unit file is the one measured on hotserve-1 since 2026-11-10
12:13 UTC (three cold boots, no host listener, both directions
verified), with the paths and flags of this section,
except the two proxies' users and the drop-in's chmod of the store's
data, set after the box's audit of 2026-11-11 found both proxies running
as root and the data world-readable: measured in the e2e box (systemd
257), then on hotserve-1 with the deploy of 01b2fd5 on 2026-11-12,
whose reboot at about 17:53 UTC brought both proxies up as no root.
The namespace unit's test for a leftover before its delete (#430,
2026-11-12) has met a leftover in the e2e box alone: a cold boot has an
empty `/run`, so hotserve-1's cold boot took the nothing-to-delete branch.
2026-11-11 at 15:04 UTC with motel (9228935) rendering `rules.yml` and
pushing, brought every
unit up within a second of the namespace (the am proxy's service at its
first connection, nine seconds later), with no failed unit, no
ordering cycle and no listener in the host namespace; vmalert loaded
motel's rules, and the store scraped itself, vmalert and Alertmanager.
A fifth, on 2026-11-13 at 16:51 UTC, came after the deploy of a8038b4
(#435) and `moteld monitor setup --metrics`, which retired the proxy and
restarted Alertmanager once in 6 s: 2.8 s of kernel and 10.9 s of
userspace, and every unit of the stack active within about a second of
`sysinit.target` (seconds after the kernel's start: both unix sockets
12.42, the namespace 12.64, Alertmanager's socket in it 12.67, the store
12.72, vmalert 12.73, Alertmanager 13.30, the store's proxy 13.53, moteld
13.58). Nothing was started by hand, no unit restarted
(`NRestarts=0`) and none failed. Alertmanager started once, by socket
activation (its start began at 13.27, after moteld's began at 13.00
and before moteld was active at 13.58; which socket's connection
started it is not recorded); the namespace's `try-restart` at
12.64 found it stopped and did nothing. The heartbeat pinged 6 min 50 s
after its last ping before the reboot, the boot's downtime included,
and every 5 minutes after; the
response observer counted 10 requests after the boot as 10.

**The store's socket outlives a store that cannot start.**
`motel-vm.socket` has `FlushPending=yes` and `TriggerLimitIntervalSec=0`,
and its proxy `StartLimitIntervalSec=0`.
Without the first, a connection that comes while the proxy's start
cannot succeed (the namespace or the store failing at its own start)
stays queued on the listener: the proxy's start fails on its
`Requires=` (`dependency`), the queued connection triggers it again at
once, and 20 tries in about 40 ms end the socket at its trigger limit
(`trigger-limit-hit`), `vm.sock` removed. Nothing started it again, so
the store stayed down after the fault was gone until root started the
socket (#450). Flushed, the connection is closed unanswered (systemd
accepts and closes what is queued) and the socket listens on, and
motel's next push after the fault starts the chain. With no retrigger
of its own left, each trigger is a client's connection, and the default
limit, 20 in 2 s, still failed the socket for good under a burst of
them during the fault: 25 connections back to back did, and so did 25
waves of seven at once (a `GET /<app>` asked the store seven things at
once then; ten since #577). So the socket has no limit; what bounds its triggers is its
clients. A higher limit only moves the burst that fails it (200 in 2 s:
300 back to back failed it). The proxy's own start limit did the same
by another way: a store that starts and then exits (it is
`Type=simple`: killed at its `MemoryMax=`, say) is restarted, and the
proxy with it at the next connection, and with connections a second
apart the proxy's fifth start in 10 s was its default limit, whose
`start-limit-hit` failed the socket (`service-start-limit-hit`),
`vm.sock` removed. Its starts are its socket's connections, so it has
no limit either: 30 connections a second apart, 38 starts, the socket
listening and the store back 1 s after the fault went. Measured in the e2e box (systemd 257) on
2026-11-14, the namespace failing at its start: before, 205 journal
lines for one connection and no recovery; with `FlushPending=yes`
alone, the socket listening through 13 connections (8 of them in 8 s),
12 lines a connection, the store answering 2 s after the fault went,
and the same with the store failing in place of the namespace; with
both lines, 300 connections in 1.4 s (11 lines each, 0.19 s of PID 1's
CPU in all) and 50 waves of seven leaving the socket listening, the
store answering 3 to 11 s after the fault went (the namespace's own
start limit, five in 10 s, holds it that long after a burst). A
`daemon-reload` applies all three without a restart of the socket, and the
re-run's `enable --now` starts one that had failed, so setup's re-run
fixes a box set up before them. Also measured, and not taken: an
`OnFailure=` unit that resets and starts the socket again recovers,
with about 207 lines a failure, a 30 s outage and a unit more; an
`Upholds=` holder leaves the socket failing each time; `PollLimit*`
changes nothing (the retriggers are no poll events);
`TriggerLimitIntervalSec=0` alone has PID 1 spin on the retrigger; motel
cannot start the socket (it runs as `User=motel`); and a drop-in cannot
remove the proxy's `Requires=`. What the flush costs is an accepted
row. e2e metrics 4d connects to `vm.sock` 25 times back to back while
the namespace fails, and 4e ten times a second apart while the store
exits after each start, and both assert the socket listening.

**The store's proxy runs as no root.** It passes bytes it does not
parse, and motel shapes some of them (its own reads through `vm.sock`),
so a proxy as root would make a bug in it T5's way to root. It needs
nothing: its listener comes by socket activation and it connects to the
namespace's loopback, so `motel-vm.service` is `DynamicUser=yes` with an
empty `CapabilityBoundingSet=`. Alertmanager's outlet had a proxy of its
own until 2026-11-12, which held the motel group in a deny-by-default
view; Alertmanager now holds that listener itself (below, and
"History").

**The store's restarts.** Debian's unit restarts a store that fails
(`Restart=on-failure`, `RestartSec=1`) and never gives up
(`StartLimitInterval=0`). One that failed at its start (a full disk, a
flag an upgrade dropped) was restarted about 60 times a second, for as
long as the fault lasted: the drop-in's `Wants=motel-vmalert.service`
had the store's start bring vmalert, whose start, failing on its
`Requires=` of the store, asked for the store again at once, past
`RestartSec=` ("Scheduled restart job immediately on client request").
Measured in the e2e box (systemd 257) on 2026-11-14, moteld stopped, 30
s: 1,797 restarts and 12,613 journal lines with `ExecStartPre=/bin/false`
on the store, 725 and 6,575 with `ExecStart=/bin/false` (its process
exiting at once), about a fifth of a core in PID 1 (#470). So the
drop-in starts vmalert from `ExecStartPost=-+/usr/bin/systemctl
--no-block start motel-vmalert.service` in the `Wants=`'s place, and
`RestartSteps=6` with `RestartMaxDelaySec=60` back the restarts off from
1 s to a minute, never failing for good. The store is `Type=simple`, so
`ExecStartPost=` runs once its process has started, not once it serves;
as root, since the store runs as `_victoria-metrics`, whose `systemctl`
is refused. Measured, 30 s: 4 restarts and 37 lines with the start
failing, 4 and 279 with the process exiting at once; with a connection
to `vm.sock` every 2 s, which starts the store at once (a client's start
ends the wait), 15 and 109, and 5 and 352. A store stopped and started
by hand still brings vmalert, and so does a push after a stop. Also
measured, and not taken: a start limit (5 in 60 s) held the store down
33 s past the fault; moving the `Wants=` to the store's proxy alone
left a store started by hand without vmalert, and beside the
`ExecStartPost=` it changed none of the numbers above; `Upholds=` in
the `ExecStartPost=`'s place brought the storm back (1,805 restarts in
30 s). What the backoff costs is two accepted rows. e2e metrics 4f
counts the restarts of a store that fails at its start.

**Alertmanager listens in the namespace itself.**
`motel-am-metrics.socket` binds `127.0.0.1:9093` inside the namespace
(`NetworkNamespacePath=`), names `Service=prometheus-alertmanager.service`,
and is handed to Alertmanager when it starts, beside `am.sock`.
Alertmanager 0.28.1 serves every listener it is passed, in whatever
order the fds come, and reads no name, so the unit sets no
`FileDescriptorName=` (measured in the e2e box, 2026-11-12). It takes
its sockets only when it starts, and systemd refuses to start a socket
whose service already runs, so:

- Alertmanager's drop-in `20-motel-metrics.conf`, which `--metrics`
  writes beside notify's `10-motel.conf`, has `After=` the socket, so
  that it listens before Alertmanager starts, whatever starts it (either
  socket's first connection, a restart, a boot, Debian's postinst);
  `Wants=`, not `Requires=` or `BindsTo=`, so that a namespace that
  fails leaves Alertmanager on `am.sock` and notify working (with
  `BindsTo=`, a namespace that failed failed `motel-am.socket` at its
  trigger limit: measured); and `PartOf=`, so that a stop or restart of
  the socket, which the namespace's stop or restart brings (its
  `Requires=`), stops or restarts Alertmanager, which would otherwise
  keep a listener in a namespace that is gone while the socket could not
  start again. A stop of the namespace stops Alertmanager; `am.sock`
  still listens, so motel's next post, or its read of Alertmanager's
  counters a minute on, starts it again, and its start brings the socket
  and the namespace back.
- Setup restarts Alertmanager once when the socket is not active (a
  first run, an upgrade from the proxy, an Alertmanager left with no
  listener here), with one `systemctl restart`, whose transaction starts
  the namespace and the socket before Alertmanager. A re-run with the
  socket listening leaves Alertmanager as it runs.
- An Alertmanager that started while the namespace could not (the
  socket's start then fails, and `Wants=` lets Alertmanager start on
  `am.sock` alone) holds no listener in the namespace, and no later start
  of the socket can hand it one: vmalert's posts and the store's scrape
  of Alertmanager would fail from then on, and nothing reads
  `up{job="alertmanager"}`. So the namespace unit restarts a running
  Alertmanager whenever the namespace comes up
  (`ExecStartPost=-/usr/bin/systemctl --no-block try-restart prometheus-alertmanager.service`),
  which motel's next push brings about through the store. One not
  running, or starting in the same transaction, is left as it is.
  `TimeoutStartSec=30` bounds the namespace's start: a oneshot waits
  with no limit by default, and Alertmanager's start waits for it.
- A stop of the namespace stops the socket (its `Requires=`), and so
  Alertmanager (`PartOf=`); a restart restarts both, since systemd
  restarts a unit that requires one restarted. A start of the namespace
  alone starts neither: `Requires=` starts nothing back. So vmalert,
  whose posts are the socket's traffic, `Wants=` it: the store's start,
  which starts vmalert (the drop-in's `ExecStartPost=`), brings the
  socket, and vmalert's post or the
  store's scrape starts Alertmanager through it. Without that line only
  Alertmanager's own start (motel's read of `am.sock`, a minute apart)
  brought the socket back, so with moteld down vmalert's posts were
  refused until moteld came back.

These two units and the namespace unit's two lines are measured in the
e2e box (systemd 257), with Debian's postinst restart, a
`daemon-reload` and `daemon-reexec`, a SIGKILL of Alertmanager, a
namespace restart, a stop and return, a stop and start by hand with
moteld down, and an upgrade from the proxy
(the spike and a second opinion, 2026-11-12, and e2e metrics 1, 4d and 11).
On hotserve-1 they are measured through the upgrade from the proxy and a
cold boot, on 2026-11-13 at a8038b4 (above): after each, Alertmanager
was one process on both sockets, `up` was 1 for Alertmanager, vmalert
and the store, and `moteld monitor test` delivered.


**Who reaches the socket, and why.** As for notify's: every app runs as
the motel uid, so the socket's group is not what keeps apps out; their
sandbox view is. `/run/motel-metrics` and `/var/lib/motel-metrics` are
in `sandboxMotelPaths` (liveswap/sandbox.go), and the view probe reports
`metrics_run`, `metrics_socket` and `metrics_state`, which the e2e suite
asserts closed. The group keeps out every other system user. The store's
TCP listener is in a namespace no app is in: from the host namespace
`127.0.0.1:8428` is refused (measured).

## The metrics line

```
monitor {
    channel …                 # notify's lines (DESIGN-notify.md, "The monitor block")
    metrics [<socket path>]   # default /run/motel-metrics/vm.sock
}
```

A line of the monitor block, not a block of its own: Caddy's own
global option `metrics` turns on its HTTP metrics, which the push
carries when it is set, and one global option yields one Caddy app, so
the store is a part of the monitor app (`App.Metrics`; "Decisions").
The path is absolute, the line given once and with no block, or
refused. The rules' directory is not a line: vmalert's unit reads them
from `/var/lib/motel-metrics`, so a directory of the line's own would
be written and never read (/code-review pass 2); notify's is fixed the
same way (DESIGN-notify.md, "The monitor block"). The line takes nothing
else: the push interval, the fixed rules and the queries are motel's;
the operator's `rule` lines beside it pick among motel's kinds
("Operator rules").

A monitor block that is a `metrics` line alone runs no notify, loads
with a warning at every load (`monitor metrics: the monitor block has
no channel, only its metrics line`), and vmalert is given no rule:
Alertmanager keeps the last config notify rendered when the channels
are removed (notify's part of the app's Stop releases only its
engine), so a rule that fired would still reach the old operator's and
deployers' channels (Copilot on #423). The store keeps the numbers, and
`GET /<app>` reads them. A reload to a config with no `metrics` line
(the channels alone, or no monitor block) writes the groups empty too,
with the journal line `monitor metrics: the metrics line is gone`: the
store and vmalert are setup's units and still run, so the stopped
config's rules would go on evaluating. moteld's own shutdown leaves the
rules, so the store's alerts reach the operator while moteld is down;
Caddy empties its running context before it stops the last config's
apps, which is how the two are told apart (`pusher.release`; Copilot
round 3 on #423). A boot of a config with no `metrics` line (the line
removed, then a restart or a reboot rather than a reload) builds no
`MetricsStore`, so cmd/moteld's gate does the same at `moteld run` alone,
before Caddy loads the config it has just adapted, reading
`apps.monitor.metrics` in the adapted JSON: the groups empty in setup's
state directory, and the same line on stderr; nothing on a box the
store is not set up on, and nothing at `validate` or `reload`
(`notify.RetireRules`; Copilot round 4 on #423). The gate, and Start
for a config with the line, act on the state directory only as its
owner (`notify.NotOwner`; DESIGN-notify.md, "Reloads"): Start then
writes no rules and starts no push or comparison, so root by hand
leaves the rules and the store as they are, whatever the file's
metrics line, and is told so.
Inside the one app,
Provision runs notify's part first (the rules are rendered from its
receivers), Start points notify's engine at the config before the
pusher, so the chain's events reach an engine serving it, and Stop
releases the pusher before the engine.

## What motel pushes

Every 30 s motel gathers its config's metrics registry (Caddy's
per-config registry, the one the admin `/metrics` serves), encodes it
with `prometheus/common/expfmt`, already in the binary, and POSTs the
text to `/api/v1/import/prometheus?extra_label=job=moteld` over the
socket (measured: 204, the label applied; 2026-11-10, 1.112.0). No new
Go module; no metrics state in motel. The registry holds:

| Series | From |
|---|---|
| `go_*`, `process_*`, `caddy_admin_*`, `caddy_config_last_reload_*` | Caddy's own collectors, on every config |
| `caddy_http_*` | Caddy, when the Caddyfile has Caddy's `metrics` option; per server and handler, never per app |
| `motel_notify_delivery_failed_total` | notify's engine |
| `motel_metrics_push_failed_total` | the push, below |
| `motel_app_observed{app}` | 1 for an app a route of the running config observes (`observe <app>`), from the config's first push, whatever its release; the request thresholds' guard (`PUSHED`, "Operator rules") |
| `motel_app_up{app}`, `motel_app_release_info{app,release}` | liveswap's `AppSamples`: 1 while an instance runs; the current release, running or not (`motel_app_up` says which) |
| `motel_app_requests_total{app,release,class}`, `motel_app_response_seconds{app,release}` (a histogram), `motel_app_cache_responses_total{app,release,result}` | the response observer, below: the current release's counts and the one before's, for an app whose route has `observe`: the current release's from its first push, at zero before its first response, and the one before's once it has a response (below) |
| `motel_disk_avail_bytes{path}` | statfs of the directories notify's disk source measures, one series per filesystem, which an operator's `disk_fill` rule reads ("Operator rules") |
| `motel_app_memory_bytes{app}`, `motel_app_memory_max_bytes{app}`, `motel_app_cpu_seconds_total{app,unit}` | the running unit's cgroup (its working set: `memory.current` less `memory.stat`'s `inactive_file`, the page cache the kernel gives back before the cap is felt, so an app that reads files under a cap does not read as at its limit; `MemoryMax=` when the kernel enforces it, `cpu.stat` `usage_usec`), read at each gather; absent while nothing runs or the file cannot be read. The CPU counter is one series per unit: each new unit counts from zero, and a count that rose across a cutover would read as the new unit's |

The per-app series are a collector registered on the same registry, so
an operator's own scraper of the admin `/metrics` sees them too. Label
values are what motel chose: app names, release names, and the
observer's fixed classes and cache results. No request path, client
address or header reaches the store.

**The push failing.** A failed push is retried at the next interval and
counted (`motel_metrics_push_failed_total`); the first failure after a
success is a warning line, `monitor metrics: push failed`, and the first
success after failures an info line. Pushes failing for five minutes
fire `metrics_store_down` (box, state, warning; source `metrics`) through
notify's engine; the next success clears it, after the engine's hold.

**The push at stop.** When the last config with a metrics line stops
(moteld's shutdown, or a reload that takes the line away), the pusher
stops its loop and pushes once more (`finalPush`), so that the counts
since the last tick reach the store. Without it a restart lost up to a
push of every app's counts, and `request_rate`, then over a fixed
300 s, read a tenth low for g s of each 30 s while the restart sat in
its five-minute window (g: the stop's distance from the last tick,
plus the start): on the hotserve-1 deploy of ecb829a a
`request_rate < 1.75` over a steady 1.877 fired and recovered after
one clean restart. The push's import has its own 2 s
(`finalPushTimeout`), started after its gather and inside the unit's
5 s `TimeoutStopSec`, so a store that does not answer cannot hold the
stop; a statfs that hangs as well adds its own 2 s (`diskStatWait`)
once, a row in "Triage". Its failure is a warning line,
`monitor metrics: the push at stop failed`, and is not counted. With
it, and `request_rate` over the time its samples cover (`SPAN`,
"Operator rules"), a clean restart reads within 0.25 % of a steady
rate (−0.25 % to +0.24 % over 24 values of the stop's distance from
the last tick, measured on 1.112.0 for #463's pull request), and no
`<` or `>` set 2 % from it fires. What the push cannot carry (a crash,
the requests the HTTP server finishes after the monitor app's Stop)
is a row in "Triage".

## The response observer

Caddy's request metrics carry a server and a handler, never an app, and
no handler motel had saw a liveswap app's responses (the Decisions row
this section replaces). `observe <app>` is that handler; its
mechanics, its order and its measured cost are DESIGN-liveswap.md's
("The response observer"). What it gives this store:

- **Classes.** `1xx` (a 101 alone: an upgrade's final response), `2xx`
  to `5xx`, and `aborted`, a request no headers went to: its client
  gone first, or its handler aborted (Caddy's `abort`, a panic), counted
  in the total, never in the 5xx share. An error with nothing written
  (no instance running: a 503 that `handle_errors` answers after) takes
  its handler error's status; no error and nothing written is the 200
  net/http sends.
- **Latency.** The time to the response's headers, in Prometheus's
  default buckets (5 ms to 10 s) and three below them, 0.5, 1 and
  2.5 ms (an app behind a socket on the same box answers in under 5 ms,
  which the defaults read as 2.5 ms at p50 and 4.8 ms at p95 whatever
  its times): of the app's own responses, those that
  went to its upstream or that the cache fetched from it (a miss or a
  bypass, a miss Souin coalesced onto another request's upstream call
  among them), so a cache hit, penaltybox's refusal, any other handler's
  answer, a 101 and an aborted request are left out. The headers are
  those the client is sent: behind Souin they go when it sends the
  response, which it buffers whole first to store it, so a miss's time
  runs to the end of the app's body, the time the client waited for its
  first byte; with no cache in front it is the app's own time to
  headers, unless `encode` wraps the observer (as it does in a site,
  where `observe` is ordered ahead of it; in a `route`, the one written
  first wraps the other). `encode` holds the headers until the first
  body write, or the response's end when it has no body (a 204, a 304,
  a HEAD), and sends an SSE or incremental response's at once; on
  Caddy v2.11.9 it does so for every client, where v2.11.7 did only for
  one that accepts an encoding. p50 and p95 are `histogram_quantile`
  over them: an estimate inside a bucket.
- **The cache.** The `Cache-Status` the cache in front wrote (RFC 9211,
  as Souin writes it): hit, stale (a hit with `fwd=stale`), miss
  (`fwd=uri-miss`, or a revalidation) or bypass. Souin's entry is the
  header's first, which the observer reads: it replaces an app's own
  entry, or on a bypass comes before the one reverse_proxy adds. With no
  cache in front, an app's own `Cache-Status` is read as its cache's
  verdict, and its hits are left out of the latency like the cache's.
  Souin's `key=` is unquoted and holds the request's query, so the
  parameters are read up to it, and after it only the stale hit's ending
  (`; fwd=stale`, and a `; fwd-status=<n>` after it): a `;` or `,` in a
  URL is never a verdict. A miss whose upstream failed is a miss too: Souin names it
  (`detail=SERVE-HTTP-ERROR`) and returns the error, nothing written. A
  response no cache spoke for is in no result. moteld's `quiet_headers`,
  first in every server's routes, takes a `Cache-Status` under Souin's
  default name out of the response only as its headers are written, or
  at its return when nothing wrote them, after the observer has read it
  either way (cmd/moteld/quietheaders.go): the client is not told the
  verdict the observer counts.
- **Releases.** Each response counts under the release whose instance
  it went to (the socket the app's upstream selected), or, when it went
  to none (a cache hit, a refusal, no instance running, a miss Souin
  coalesced onto another request's call), the release current when it
  began; kept for the current release and the one
  before (which the post-deploy comparison reads), for as long as
  the process runs.
  A moteld restart starts them from zero, which the store's `increase()`
  reads as a counter reset, and so does an `observe` line put back
  after no loaded config had one for the app (below).

An app with no `observe` in its route pushes no request series,
and its `metrics` has no `requests`. That holds for an app whose line
is taken out too: its counts live on in the pool, but none is pushed
while the running config does not observe it, since pushed unchanged
they would read as an app no request reaches. That is from the
reload's first push, though the old config's handler counts its
requests in flight until they end (a stream, for as long as it lasts).
Its series go stale in the store,
and the request thresholds leave it out from the first push without
its `motel_app_observed` (`PUSHED`, "Operator rules"), so an every-app
`request_rate <` alert firing for it resolves. The
first observer after none zeroes them in place, so the line put back
counts from zero, as after a restart: resumed, their first push after
the gap would be read as every response since moteld started, in one
window. An observed app's current release
is pushed from the first push that knows it, at zero before its first
response (the config's observe handlers say which apps it observes,
from its Provision; after a restart, liveswap knows the release once
it has reattached it, so the first pushes may come without it, while
`motel_app_observed` is in every push from the first): with no
series, a `request_rate <` rule could never hold for an app no one has
reached since moteld started, the stopped traffic it exists to tell. The
release before is pushed once it has a response.

## Rules

vmalert reads `rules.yml`, which motel renders at every config load.
vmalert's HTTP listener is in the namespace, so motel has no reload to
call: `-configCheckInterval=5s` re-reads the file, a few KB, and
vmalert applies it only when it changed. (A path unit sending SIGHUP
was measured and dropped: a SIGHUP before vmalert installs its handler
ends it with a clean exit, which `Restart=on-failure` leaves dead, and
a rename while the path's oneshot runs is never seen.) The store's
`-search.latencyOffset` is 5 s, not VictoriaMetrics' 30 s default,
and vmalert's `-rule.evalDelay` matches it: the default waits out
scrapes arriving from many sources, and motel is the store's one
pusher, so the 30 s was a wait in every alert and every read. A
post-deploy check asks for the 5 s itself (`latency_offset`), so on a
store set up before, whose unit keeps the 30 s until setup runs again,
its windows are still right; `GET /<app>` and the chain's check read
30 s behind there meanwhile. Measured: the metrics suite 958 s to
about 460 s. A push at a deploy's cutover was measured too (about
15 s more) and dropped: it can follow the last push by milliseconds,
where the counter guard (`pushApart`) takes a whole `pushEvery`
between pushes. setup writes the three
groups (`motel-store`, `motel-channel-failed`, `motel-operator`) empty
first, so vmalert starts before motel's first render. Every rule
is motel's text; nothing in the Caddyfile is an expression or a
template, and the operator's `rule` lines choose among motel's kinds
("Operator rules").

| Rule | Expression | For | Labels | Reaches |
|---|---|---|---|---|
| `metrics_store_disk_fill` | `min(predict_linear(vm_free_disk_space_bytes[6h], 86400)) < 0 and min(predict_linear(vm_free_disk_space_bytes[1h], 86400)) < 0 and max(present_over_time(vm_free_disk_space_bytes[6h] offset 5h))` | 30 m | box, state, warning | the operator |
| `app_memory_high` | `max by (app) (last_over_time(motel_app_memory_bytes[75s]) / last_over_time(motel_app_memory_max_bytes[75s])) > 0.9` (`MEM`, "Operator rules") | 10 m | `app`, `subject="app:<app>"`, state, warning | the operator and the app's bound channels |
| `ChannelFailed` (one per told channel) | `(sum(increase(F[300s])) > 0) or (sum(F) > 0 and on () (time() - max(alertmanager_config_last_reload_success_timestamp_seconds)) < 300)`, F being `alertmanager_notifications_failed_total{integration=…, receiver_name=~…, reason!="contextCanceled"}`: for five minutes after a config load, which resets the counter, any count is a failure since it | — | exactly motel's `ChannelFailed` labels | the told channel alone |

Each fixed rule carries `kind="state"`, `severity`, `subject`, `source="vmalert"`
and `key="vmalert/<subject>/<name>"`, so slice one's route tree routes it
as one of motel's state alerts: route 6, per app when it names one, the
state receivers' `send_resolved`, one recovery when vmalert resolves it.
vmalert runs with `-disableAlertgroupLabel`, so an alert's labels are
the rule's and the expression's only.

**The disk rule reads two windows.** Free space is the whole filesystem's, and one write of D bytes tilts the six-hour line below zero for hours on any disk with under about 7 × D free (computed at 30 s samples: 70 minutes at 6 × D, 286 at 2 × D). The hour's line is flat again once the write is an hour old, so with both and the 30 minutes' `for:` a single write fires only when it took half of what was free. That holds once the store has its history, which the rule waits for as `disk_fill` does ("Operator rules", disk_fill's shape): a sample older than 5 h. Over less, both lines are shorter than their shape, and on a store set up half an hour before (or wiped) a write of 1 GB at 20 GB free fired about half an hour later (vmalert-tool). So for its first five hours the rule says nothing, and `disk_low` (80 and 90 %) is what watches the store's filesystem then ("Accepted residuals").

**ChannelFailed, a second source.** The store scrapes Alertmanager's
`/metrics` at its listener in the namespace, every 30 s. For each
receiver of the notify render, each integration among its channels, and
each operator channel that is not one of that receiver's channels of
that integration (notify's `suspects`) and whose `severity` floor takes
a warning (notify's `failureAudience`), the render writes a rule whose
labels are exactly those motel's own `ChannelFailed` posts for that
failure: `alertname`, `notify_channel`, `severity="warning"`,
`subject="box"`, `integration`, `suspects`. Each receiver holds one
channel (DESIGN-notify.md, "The route tree"), so a channel's receivers
share all three, and are one rule (`receiver_name=~"ch-ops|event-info-ops|…"`). Two posts with the same labels
are one alert in Alertmanager, so the two sources deduplicate; the
heartbeat receiver (no channel, so no suspect) is left to motel's own,
and so is a failure no channel can be told of, which holds the
heartbeat (DESIGN-notify.md, "Dead-man and uptime"): no rule tells no one.
With no channel (a `metrics` line alone) every group is empty
(vmalert refuses a rule file with no group at all); so are they after a
reload takes the `metrics` line away ("The metrics line").

**The read-only copy has no rule.** motel's `ChannelFailed` read-only
copy (`notify_channel="-"`, DESIGN-notify.md, "Failed delivery") is
motel's alone. A twin rule with its labels was measured on 2026-11-21
(Debian's Alertmanager 0.28.1 and vmalert 1.112.0 with the units'
flags, one operator channel failing three times in two minutes, the
TUI's 15 s read): it rang the TUI's bell 18 times where motel's copy
alone rang once. vmalert's first firing post carries the minute of its
evaluation as `startsAt`, which was earlier than motel's and moved the
held start (a new alert to the TUI). About 6.6 minutes after the last
failure vmalert resolves the alert, with `endsAt` that evaluation's
time, and sends the resolve again at every evaluation for 15 minutes.
Each resolve, the younger post, ended the merged alert, and motel's
re-post while the heartbeat was held brought it back a minute later:
the row left the read for about 23 s of every minute, and each return
rang. What the twin would buy is narrow: the copy while moteld itself
is not running (vmalert reads the counter then, motel cannot), and the
copy of a failure all of whose attempts fall in that time, which
moteld's start, reloading Alertmanager, takes out of the counter
(DESIGN-notify.md, "Owed"). A twin that does not resolve while motel
holds would need motel to push a series saying so; it is not built.

**Not the Watchdog.** The fresh-slate draft and DESIGN-notify.md's
"Later slices" had vmalert's `Watchdog` beside motel's, deduplicated.
It cannot be, either way it is written. With motel's labels and an
always-true expression, it keeps the heartbeat pinging while motel is
down, and the dead-man is blind to what it exists to catch. Gated on
motel's pushes, it resolves when the push chain breaks, and vmalert
re-sends that resolve every minute for 15 minutes; a resolve with the
same labels resolves motel's own Watchdog too (measured in slice one:
the younger resolved alert wins the merge), so the ping skips while
motel is fine. So the heartbeat stays motel's alone, and motel watches
the chain instead (below).

### What the store scrapes

The store scrapes itself, vmalert and Alertmanager every 30 s
(`scrape.yml`, which setup writes), and each job keeps only the series
motel reads from the store (`metric_relabel_configs`):

| Job | Keeps | Read by |
|---|---|---|
| `victoria-metrics` | `vm_free_disk_space_bytes` | `metrics_store_disk_fill` |
| `vmalert` | nothing (`drop` of `.+`) | — |
| `alertmanager` | `alertmanager_notifications_failed_total`, `alertmanager_config_last_reload_success_timestamp_seconds` | the second `ChannelFailed` |

The scraper adds `up` and its six `scrape_*` series after the
relabelling, so every job keeps those: `up{job="vmalert"}` is what
`metrics_rules_down` reads. The store's read-only flag is read from its
`/metrics` and never from a series ("The chain"), and the e2e suite reads
vmalert's counters from its own `/metrics` too. Alertmanager's counter is
kept on a box with one operator channel as well, which renders no
`ChannelFailed` rule: setup writes `scrape.yml` and the render does not,
so it cannot follow the channels.

Unrelabelled, the three jobs were over 2,000 series on hotserve-1;
this list keeps 82 of them. Measured on 2026-11-13 with two stores side
by side on a dev VM, each scraping itself, one vmalert and one
Alertmanager with hotserve-1's twelve receivers, every second for
2,880 s (a day's samples at the box's 30 s): the store's samples went
from 1.006 MB a day to 0.022, its index from 0.26 MB to 0.007, its RSS
from 84 to 72 MiB, and `ChannelFailed` and the disk rule still fired on
the kept data. Trimmed eagerly, since the two directions
differ: a series kept later is a line in `scrape.yml` and costs nothing
that reads the store, and one dropped later loses its history.
`TestScrapeKeepsWhatMotelReads` holds the list to motel's own queries
(every rule kind rendered, the chain's check of vmalert, `GET /<app>`'s
view and a post-deploy comparison, scanned for the series and job each
reads): a series kept that nothing reads fails it, and so does one read
that is dropped. `TestScrapeConfigPassesTheStoresCheck` has Debian's
`victoria-metrics` check the file with unknown fields refused
(`-promscrape.config.dryRun`, strict by default).

`moteld monitor setup --metrics` writes the file at every run and
restarts the store, which re-reads it. A box set up before this list
keeps every series until setup runs again, and each load says so (the
`files … differ` warning names `scrape.yml`, and one that cannot read it says so); after it, the dropped
series age out over the 14 days' retention, and nothing that reads the
store reads them.

### Operator rules

The operator's own rules are lines of the monitor block beside its
`metrics` line, each one of motel's kinds with parameters checked at
parse time. No line holds an expression, a selector, a label or a
template:

```
monitor {
    metrics
    rule <name> threshold <metric> > | < <value> for <duration> [app <name>] [min_requests N] [severity warning|critical]
    rule <name> disk_fill within <duration> [severity warning|critical]
    rule <name> post_deploy [app <name>] {
        window        30m     # default 30m: whole minutes, 1m to 24h
        min_requests  100     # default 100
        max_5xx_share 0.02    # max_5xx_share, max_p95, or both
        max_p95       800ms
        failures      3       # default 3: 1 to 60, at most the window's minutes
    }
}
```

A rule line in a block with no `metrics` line is refused (`a rule line
needs the monitor block's metrics line`), wherever the line is; in JSON
the rules are the `metrics` object's (`apps.monitor.metrics.rules`), so
none can be written without it. A block with rule lines and no channel
is refused (`rule <name> reaches no one: the monitor block has no
channel`): it runs no notify ("The metrics line"), so nothing would
render its rules or hear a deploy.

What is checked (notify/operatorrules.go: the Caddyfile's lines at
parse, a JSON config's at Provision, both by `moteld validate`):

- **The name** is `[a-z][a-z0-9_]{0,47}`, unique among the rules, and
  none of motel's own alert names: DESIGN-notify.md's reserved list
  (case ignored), `watchdog_*`, `backup_*` and `metrics_store_*`. It is the alert's
  name and part of its key, the one thing of the author's that reaches
  a label.
- **The metric** is one of seven, each motel's expression (below), and
  its value is in the metric's own form: a share a plain decimal from 0
  to 1; a latency `800ms` or `1.5s`, from 1 ms to 10 s (the top of the
  histogram's buckets); `request_rate` a plain decimal (a second) up to
  1 000 000; `cpu_cores` up to 1024. A comparison that can never hold
  (`< 0`, a share `> 1`, a latency `> 10s`) is refused.
- **`for`** is whole seconds from 1 m to 24 h; **`within`** from 1 h to
  30 d; the severity `warning` (the default) or `critical`.
- **`min_requests`**, the sample floor, belongs to a share or a quantile
  of the responses (`5xx_share`, `p50`, `p95`, `cache_hit_share`;
  default 20): it is refused on `request_rate`, where a floor would hide
  the `request_rate <` it exists for, and on `memory_share` and
  `cpu_cores`.
- **`app`** is an app the liveswap block configures, checked at
  Provision, which reads liveswap's apps; without it the rule is every
  app's. A threshold's scopes are independent: an every-app threshold
  and an app's own on the same metric both apply to that app, each its
  own rule and alert, so an app's line adds to the every-app ones and
  never loosens or silences them (only post_deploy has replacement,
  below; "Accepted residuals"). A rule that names an app and could never fire for it is
  refused: `memory_share` of an app with no `memory_max` (the cap's
  series is pushed only while status lists the cap under `caps`; a cap
  configured that status lists under `caps_unenforced`, or not at all
  after a caps change that failed, passes the check, and the rule does
  not fire while it is so, once the store no longer reads the last
  sample of a cap pushed before: minutes), at Provision; a request
  threshold or a post_deploy of an app no route observes (no `observe
  <app>` handler, so no request series), by cmd/moteld's gate at
  `moteld validate` and `moteld reload` (`moteld run` serves it, saying
  why), since only the whole config holds the routes and notify's
  Provision may run before the HTTP app's (/code-review pass 4 on
  operator rules).
- **post_deploy**: an unknown parameter is refused, and so is a rule
  with neither bound; there is one for every app and one per app, the
  app's replacing the other for that app, and a second for the same
  scope is refused.

| Kind | Expression | For | Labels | Reaches |
|---|---|---|---|---|
| `threshold 5xx_share` | `(sum by (app) (inc(motel_app_requests_total{class="5xx"})) / SENT) > v and SENT >= floor and on (app) PUSHED`, SENT the same over `class!="aborted"` | `for` | `app`, `subject="app:<app>"`, `kind="state"`, `severity`, `source="rules"`, `key="rules/app:<app>/<name>"` | the operator and the app's bound channels |
| `threshold p50`, `p95` | `histogram_quantile(q, sum by (app, le) (hinc(motel_app_response_seconds))) > v and sum by (app) (inc(motel_app_response_seconds_count)) >= floor and on (app) PUSHED`, v in seconds | `for` | as above | as above |
| `threshold request_rate` | `sum by (app) (inc(motel_app_requests_total)) / SPAN > v and on () BEFORE and on (app) OBSERVED and on (app) PUSHED` | `for` | as above | as above |
| `threshold cache_hit_share` | `(HITS or SPOKE * 0) / SPOKE > v and SPOKE >= floor and on (app) PUSHED`, both `sum by (app) (inc(motel_app_cache_responses_total))`, HITS over `result=~"hit\|stale"` | `for` | as above | as above |
| `threshold memory_share` | `MEM > v`, `MEM` below | `for` | as above | as above |
| `threshold cpu_cores` | `sum by (app) (UNIT_CPU) > v`, `UNIT_CPU` below over `[5m]` | `for` | as above | as above |
| `disk_fill` | `min by (path) (predict_linear(motel_disk_avail_bytes[L], H)) < 0 and min by (path) (predict_linear(motel_disk_avail_bytes[S], H)) < 0 and max by (path) (present_over_time(motel_disk_avail_bytes[L] offset L-S))`, H `within` in seconds, L `within`/4 in whole minutes (15 m at 1 h, 6 h at a day), S L/6 and at least 5 m | L/12, at least 5 m: 30 m at a day | `path`, `subject="box"`, `kind="state"`, `severity`, `source="rules"`, `key="rules/box/<name>/<path>"`, each filesystem's alert its own key, as `disk_low`'s | the operator |
| `post_deploy` | motel's queries, below | — | the event `post_deploy_regressed`: `app`, `subject="app:<app>"`, `kind="event"`, `severity="warning"`, `source="rules"`, `key="rules/app:<app>/post_deploy_regressed"`, `release`, `deployed_by`; the rule's name as `detail_rule` | the operator and the app's bound channels |

With `app`, every selector carries `app="<name>"`, quoted (a name of
liveswap's own grammar); without, the expression is per app
(`by (app)`), and the `app` label it carries is what route 6 sends to
the app's channels, as for `app_memory_high`. The request metrics are
over a fixed five minutes (`request_rate` divided by the time its
samples cover, `SPAN`, below), and the 5xx share is of the responses sent, as
`GET /<app>`'s is. `inc(X)` is a counter's increase over the window
(notify/operatorrules.go, `counterIncrease`):

```
((increase_pure(X[5m]) unless (present_over_time(X[1d] offset 5m)
      unless (last_over_time(X[1d] offset 5m) > first_over_time(X[5m]))))
  and (tfirst_over_time(X[5m])
      > scalar(min(tfirst_over_time(process_start_time_seconds{job="moteld"}[7m]))) + 15))
or increase(X[5m])
```

The store's `increase_pure` counts from zero whenever no sample comes
within about the window before it, and its `increase` drops a first
value that is large beside the next step (both measured on 1.112.0).
Neither alone is right: a series new to the store, or back below its
last value (a fresh counter under a release name the store saw within
the day: a rollback past the two releases the observer keeps), first
seen over half a push after the push's first sample in the window and
the two minutes (four pushes) before it, is one of motel's new ones (a
release's first push after its cutover, a class's first response, a
cache result's first), counted from zero, whose first value `increase`
would drop (22 responses read as 0, e2e metrics 3a). The push's first
sample is before the window when the pushes ran up to it, and inside
it on a store younger than the window (the first hour, or day, of
`GET /<app>`'s numbers after setup) or after a gap in the pushes over
the window's start; a gap inside the window leaves it before the gap,
so a series born in that gap is first seen after it and counted from
zero, rightly, since its birth is inside the window. Half
a push, 15 s at the 30 s push (`pushApart`, `pushEvery / 2`): one push
is one import, which the store stamps chunk by chunk with each chunk's
own time, so one push's samples can be milliseconds apart, and the next
push comes 30 s later. A series back at or above its last value after a
gap in the pushes of over five minutes (the store down, or read-only),
or one that came with the push's first sample (born, or moteld
restarted, in a gap over the window's start; the metrics line first loaded on a box whose
observer had counted for hours), holds every count since moteld began,
or since it did, which `increase_pure` read as the window's own for
five minutes (a 20-minute gap at 10 a push: 1 730 where 10 was due,
/code-review pass 4 on operator rules; a series born 2 minutes into a
20-minute gap: 360 to 450 where 100 was due, pass 5, when the push term
asked for a push anywhere in the day before). With no push in the store
at all, `scalar` is NaN, nothing compares above it, and every series
goes through `increase`. Where a sample comes just before the window
the two agree. What is left: a fresh counter back above the last value
its name had is read as a gap, and so is a fresh counter that comes
with the push's first sample after the store's start or a gap of over
two minutes, through `increase`, which drops a first push that is large
beside the next ("Accepted residuals"). The push term was a push in the
two minutes before the window until 2026-11-12; on a store younger than
the window that read e2e metrics 3a's 21 cache misses as 0 in
`GET /<app>`, whose windows are an hour and a day.
`hinc(H)`, the response histogram's (`histogramIncrease`), is `inc`
over `H_bucket` with its tests asked of `H_count` and matched
`unless ignoring(le)`: a histogram's buckets go one way together.
Told per bucket, a fresh counter under a name the store saw had some
buckets above their last values and some below, and a p95 of 0.1 s
read 0.97 s (/code-review pass 5 on operator rules).

`PUSHED` (`pushedNow`) is the apps motel's last push says the running
config observes:

```
max by (app) (tlast_over_time(motel_app_observed[75s]))
  > scalar(max(tlast_over_time(process_start_time_seconds{job="moteld"}[75s]))) - 15
```

A series no push carries any more keeps its last value, and `increase`
over the window loses one push's worth at each push after it, so
without `PUSHED` an app whose `observe` line is taken out read as its
traffic falling, and an every-app `request_rate <` fired for it (owed
by #434, measured then on the live store at 2 requests a second: 1.8,
1.6 … 0.2 over the five minutes, nothing after; a `for: 1m` fired from
a bound of 0.5 R). A share or a quantile was read over the part of the
window left, though its summary says five minutes. An app is out
from the first push without its `motel_app_observed`, the push that
begins the fall: measured on 1.112.0 over imported pushes 30 s apart,
the app's 2.0 reads 1.8 from 30 s after its last push and the guard
holds it out from the same instant, a live app in it at every second.
Not the request counts themselves, which every observed app's current
release has, at zero before its first response: a restart's first
pushes can come before liveswap has reattached the release they count
under, and an app no one reaches would drop out, resolving its
`request_rate <` (/code-review of the guard). Its last sample is held
to the push's last less `pushApart`, since one push's samples are
milliseconds apart (and `motel_app_` sorts before `process_` in the
push). With no push in 75 s (two pushes and a half: one lost leaves
every app in), `scalar` is NaN and every app is out: moteld down, which
motel's heartbeat tells, or every push failing, which
`metrics_store_read_only` tells for a read-only store and
`metrics_store_down` once they have failed for five minutes. Inside
the 75 s the readings fall for 45 s at most (from the first push
missed), which holds for one of vmalert's minutely evaluations, and a
`for` is a minute or more ("Accepted residuals" for what the gap does to an alert
already firing).

`SPAN` (`windowSpan`) is the seconds the window's samples cover, which
`request_rate` divides by:

```
scalar(max(tlast_over_time(process_start_time_seconds{job="moteld"}[5m]))
  - max(tlast_over_time(process_start_time_seconds{job="moteld"}[5m] offset 5m)))
```

The store's `increase` reads each counter from its last sample before
the window (within the query's step: 5 m, vmalert's
`-datasource.queryStep` unset, and the store's default) to its last in
it, and every push carries the push series beside the counters, so the
push's two samples bound the same span. With pushes 30 s apart it is
300 s, and the rate reads as it did over 300. Across a moteld restart it
is not: the old process's pushes and the new one's are on grids g'
apart (the stop's distance from the old process's last tick), so for
the five minutes the restart sits in the window the counts are of
300 + g' s for part of each 30 s and of 270 + g' s for the rest, and
over 300 a steady rate read g'/300 high, then (30 − g')/300 low, with
a push at stop (#461's); without one, a tenth low for g/30 of each 30 s, as on
the hotserve-1 deploy of ecb829a. Measured on 1.112.0 over imported
pushes at every second of the 330 s after a restart with the push at
stop, for 24 values of g' from 1 to 29.5 s: over 300, from 9.6 % low to
9.8 % high, and a `<` or a `>` set 5 % from a steady 1.877 a second
fired after 9 % and 14 % of restarts (at 6.8 %, the deploy's rule, 4 %
and 5 %); over `SPAN`, within 0.25 % (the counts' rounding and the
0.23 s the box was down), and neither fires at 2 %. Without a restart
the two read the same. A gap in the pushes over the window's start of
under five minutes (the store down, or refusing them) is covered too:
over 300, a 150 s gap's counts read half again high after it. With no
push before the window (a store younger than it, or a gap of over five
minutes over its start) `scalar` is NaN and the rule has no value, its guard `BEFORE`
(`pushBefore`, the second term of `SPAN`) saying so, until
the pushes have run a window: the store's `increase` then drops each
series' first value, so over 300 the rate read from nothing up for five
minutes and a `request_rate <` fired after setup on a running box
(`TestOperatorRulesCountOnAFreshStore`; the restart's two grids, to the
second, and a 150 s gap, in `TestOperatorRulesRateAcrossARestart`).

`OBSERVED` (`observedBefore`) is `BEFORE` per app: the apps the push
`SPAN` counts from said were observed.

```
max by (app) (tlast_over_time(motel_app_observed[5m] offset 5m))
  > scalar(max(tlast_over_time(process_start_time_seconds{job="moteld"}[5m] offset 5m))) - 15
```

An app's counts start from zero when its `observe` line comes, or comes
back after it was taken out, and when the app is new; the counter guard
reads them from zero, and `PUSHED` takes the app in from its first push.
But motel was pushing all along, so `BEFORE` holds and `SPAN` is the
push's 300 s, of which the app was counted for part alone: a steady 2 a
second read 0, 0.4, 0.8, 1.2, 1.6 as its first window filled, and a
`request_rate < 1.5 for 1m` fired a few minutes after the `observe` line
and recovered, with no change in the traffic (a `>` judged it low, and
fired late or not at all). The app is in once the push `SPAN` counts
from carried it, five minutes after its first, and read whole from
then. Its last sample there is held to that push's, less `pushApart`, as
`PUSHED`'s, so an app whose `observe` line was out at that push stays
out, however its `motel_app_observed` came back since: tested by its mere
presence in the five minutes, an `observe` line out for between five and
ten minutes was in again from its first push back and read from nothing
up. A moteld restart, or the store down or refusing the pushes, leaves
the push series and the app's alike, so `OBSERVED` holds where `BEFORE`
does and costs a restart nothing; and a deploy starts a release's counts
from zero but leaves the app observed (`TestOperatorRulesRateOnceObserved`;
across a restart, and across a gap but while `PUSHED` has no push,
`TestOperatorRulesRateAcrossARestart`). The `min_requests`
floors stay counts: they ask whether there are responses enough to
judge a share or a quantile, and the window holds that many whatever
span it covers. A share or a quantile divides two counts over the same
span, and `cpu_cores`' `rate` divides by its one unit's own (below). `GET /<app>`'s
`per_second` is over an hour or a day, which a restart moves by under
1 %, and no rule reads it.

`memory_share`, `cpu_cores` and `app_memory_high` read the running
unit's series, pushed while it runs whatever the routes observe, and
only the running unit's: the current instance alone is sampled, and a
deploy, a rollback, a relaunch or a watchdog restart is a new unit
(its name carries a nonce). `MEM` (`memoryShare`) is each app's last
push of the two within 75 s:

```
max by (app) (last_over_time(motel_app_memory_bytes[75s])
  / last_over_time(motel_app_memory_max_bytes[75s]))
```

A bare selector reads a series' last sample as far back as the query's
step (5 m, vmalert's `-datasource.queryStep` unset), so an app stopped,
or throttled after an OOM loop, kept `memory_share` and
`app_memory_high` firing for five minutes on its last push. Within
75 s (`pushFresh`, two pushes and a half, as for `PUSHED`) one push
lost leaves the app in, and so does a moteld restart's first push,
which can come before liveswap has reattached the unit (its recovery
runs after its Start, behind the manager's probe) and carries no
memory and `motel_app_up` 0 for an app that runs: a guard on
`motel_app_up == 1` would resolve a firing alert whenever an
evaluation fell between that push and the next. `UNIT_CPU` (`unitCPU`) is the newest unit's rate:

```
rate(motel_app_cpu_seconds_total[W])
  and topk by (app) (1, tlast_over_time(motel_app_cpu_seconds_total[W])
      and rate(motel_app_cpu_seconds_total[W]))
  and on (app) tlast_over_time(motel_app_cpu_seconds_total[75s])
```

The counter is one series per unit, each from zero when its unit
starts. `rate` divides by each series' own span, from its last sample
before the window or, for a unit born in it, its first (the CPU it used
since it began), so summed over every unit the stopped one kept its
last rate beside the new one's until its last sample left the window:
a steady 0.5 cores read 1.0 for most of the five minutes after each
cutover, and `cpu_cores > 0.8` fired on every deploy (measured on
1.112.0, `TestOperatorRulesReadTheRunningUnit`). Over the newest unit
with a rate, which a unit has from its second push, the one before it
meanwhile, it reads 0.5 throughout, and an app none of whose units a
push has carried for 75 s drops out: a stopped one 75 s after its
last push. The 75 s is the app's and not the chosen unit's, since the
old unit is past it before the new one has a rate when the new one's
second push is lost (/code-review pass 2). Each rule reads the
unit's own numbers, not the app's across the cutover: the old unit's
CPU in the window is not added to the new one's. The summary says the bound and the value in
plain words: `shop: the 5xx share of its responses over 5 minutes has
been above 0.05 for 10m (rule errors_high); now 12.5%`. The threshold
and disk_fill rules are `rules.yml`'s third group, `motel-operator`;
post_deploy is motel's.

**disk_fill's shape** is the store's own rule's
(`metrics_store_disk_fill`: a day ahead over 6 h and 1 h, held 30 m)
scaled to the horizon: windows of a quarter and a 24th of it, held for a
48th, the short window and the hold no less than 5 m, in whole minutes
(1h: 15 m, 5 m, 5 m; 6h: 90
m, 15 m, 7 m; 7d: 42 h, 7 h, 3 h 30 m; 30d: 180 h, 30 h, 15 h), all
inside the store's 14 days. A regression is scale-free, so a one-off
step in free space (a deploy's extraction, a staged backup, an image
pulled) must be as large a share of it to fire at 30 days as at one,
about half of what is free; over 6 h and 1 h, a 30-day horizon fired on
a step of 2 % and a 7-day one on 8 % (simulated at the push's 30 s, and
the 7-day case in vmalert-tool; /code-review pass 4 on operator rules).
Up to a day the shape was the day's, and its 6 h line lagged a fill
that began within it while its 30 m hold was half of an hour's horizon:
at 1h no fill from flat of 1 to 4 hours was told before the disk was
full, and one of 8 hours 30 minutes before. Scaled (vmalert-tool, 30 s
samples, a disk flat and then filling steadily to full), 1h tells a
fill of an hour 44 minutes ahead and one of 2 to 8 hours 55 minutes
ahead; 6h tells fills of 6 and of 12 to 48 hours 4 h 47 m and 5 h 53 m
ahead (the day's shape: 2 h 14 m and 5 h 30 m); 12h, of 12 and of 24 to
96 hours, 9 h 33 m and 11 h 45 m ahead (7 h 37 m and 11 h 30 m). A step
fires at 6h and 12h at half of what is free and not at 40 %, as at a
day, and at 1h at none up to 80 %. The floor binds under a `within` of
2h. The hold's is for writes that take minutes (a release built, an
image pulled, a backup staged), which are no step there: held its 48th
(a minute) at 1h, a third of what is free written in five minutes
fired, and a fifth in ten. The short window's is for fills written in
bursts: over 2 m (four pushes) under a 5 m hold, a fill written every
three minutes or more was never told, its short line flat between the
writes and the hold restarted at each (/code-review round two on this
shape); a short window of a 24th has the same limit at every horizon,
bursts further apart than it, but under 2h it would be minutes. At 5 m
and 5 m, no write done within three minutes fires, up to 80 %, one of
five to seven minutes fires at half, as a step does at a day, and one
of ten at 30 %; a fill written every five minutes (a job on a
five-minute timer) is told 24 minutes ahead and stays told between its
writes; a gap of four minutes in the pushes leaves a firing alert
firing. It costs 4 minutes of the lead at 1h. 4 m holds let 40 % over
ten minutes fire over a 2 m window. Sample noise is not what fires: a
jitter of 20 % of the free space at each 30 s sample fired at no minute
at 1h held a minute. The third term wants a sample older than the long
window less the short (its last five sixths, or two thirds at 1h):
over less history the windows are shorter than their shape and a step
fires again, so a rule waits for its history (10 m at 1h, 5 h at a day,
150 h at 30d) after
the store's setup or a filesystem's first series. Any sample in a long
window before them (back to 330 h at 30d, inside the 14 days), not one
in the long window's first part alone: a gap in the pushes longer than
the short window (the store down for 2 h, at a day) left a hole there
when it slid into that part, five hours on, and a firing alert resolved
and fired again (/code-review pass 5). A bound on `within` was the other
way: it would refuse the week and month horizons a disk is watched over.
The `for` kept at 30 m would still let a step of a quarter of the free
space fire at 30d; a `for` longer than the short window would stop any
step, but also any fill written in bursts further apart than the short
window, as the 5 m hold over a 2 m window did.

**`motel_disk_avail_bytes{path}`** is the box series `disk_fill`
reads: statfs's available bytes (df's Avail: available blocks of
`f_frsize`, read by the same helper as the disk source) for the directories
notify's disk source measures (the apps' root, Caddy's data, notify's
state directory), one series per filesystem, read at each gather, all
at once, each within 2 s: a path whose statfs has not come back (a
network mount whose server went away) has no sample, and no gather
starts another for it until it does, so a filesystem that hangs holds
back neither the push nor the admin /metrics. It is
named by the first of them on it, and keeps that name while the path is
measured: a stat of it that fails once leaves the series to the next
path on the device under the same name, so a rule's history is not cut
in two. A path measured on another device (a disk mounted on it) names
that device's series, and the one it left is named by its next path: a
name is one series' at a time, since two are a gather error (the push
drops the second, the admin /metrics answers 500).

**The post-deploy comparison** (notify/postdeploy.go) is motel's: vmalert
knows neither when the cutover was nor which release came before.
liveswap tells both at the swap itself, in a lifecycle event of its
own, `cutover`, which is no notification: `Previous`, the release whose
instance served until the new one was published (none after a first
deploy, or when that instance was not running: a crash loop's release
is no baseline; a relaunch names its own release), `Cutover`, when
the traffic moved, and `Relaunch`, set when the release published is
the one the app last ran (the instance it replaced, alive or not, else
the version `state.json` names when no instance is in memory). It is
told at that moment, from inside the publication, before the state's persist and the caps' sync, which can
wait on the manager (Copilot round 2 on #429), and before the old instance's
drain and stop and before the deploy's result (`deploy_succeeded`,
`rollback`), which a long `drain` would otherwise have started the
comparison after its window (Copilot round 1 on #429); nothing after
the swap fails a deploy. A deploy, a rollback and a relaunch tell it;
the watchdog's restarts and a moteld restart's recovery publish an
instance without one, and start no comparison. `lifecycleSink` hands
it to the comparison alone, so `deploy_succeeded off` still compares.
A relaunch is one of two cases, told apart by liveswap's `Relaunch`
and `Previous`, not by comparing names (the operator's decision of
2026-11-12):

- **its instance still served** (`Relaunch`, `Previous` = the release:
  a deploy of the running version with the same artifact, or a
  rollback to it): it starts no comparison, and leaves one in flight
  for that release as it was. It is no new release, and both instances
  count into the release's one set of counters, so no window could
  tell the old instance's answers from the new one's (a baseline over
  both would take in the relaunched instance's first push, and could
  hide its regression).
- **its instance had stopped** (`Relaunch`, no `Previous`): a rollback
  to the release that had crashed (its instance dead, the watchdog
  throttled), or that nothing in memory runs (dropped after a refused
  relaunch, or a recovery that failed). Deploying it again is refused
  as a version that exists ("versions are immutable"); the rollback is
  the operator's or deployer's way to it. It is compared as a first
  deploy is, with the bound alone, and its event says it is a
  relaunch, not a regression (below). Its window starts 40 s after the
  cutover (`relaunchSkip`: a push, and the 10 s a push's import has):
  its counters are the ones the stopped instance counted into, and that
  instance's last answers before the cutover, a crash loop's 503s among
  them (a request that reached no upstream counts under the release
  current when it began), reach the store with the first push after
  it. The windows are cumulative, so read from the cutover they were
  the relaunch's in every check: 10 503s against 40 2xx at the first
  (`TestPostDeployARelaunchReadsPastTheStoppedInstance`, /code-review
  of the mark). From 40 s on, the window's first sample is a push
  gathered after the cutover, which holds them; the relaunched
  instance's answers before it are not compared ("Accepted residuals").

  Both cases are told from what holds at the swap: `Previous` is the
  replaced instance if it is alive then, and a relaunch taken while it
  served whose instance died before the swap is one after a stop. With
  no instance in memory nothing routes to the app, and the launch's
  sweep stops any unit the manager holds, so a relaunch `state.json`
  names had stopped too. A cutover with `Previous` = the release starts
  no comparison whether or not it carries the mark.

For an app with a rule (its own, else the every-app one),
for each whole minute e since the cutover up to `window`, both read at
cutover + e, 10 s after it: the store answers an instant query within
its `-search.latencyOffset` (5 s) of the present as of 5 s earlier,
which moved both windows back off the cutover (measured in e2e metrics
10: the old release's last half minute read as nothing), so the time
is given, past the offset:

- **the new release**: `sum by (class) (inc(motel_app_requests_total{app="A",release="NEW"}))`,
  and with `max_p95`, `histogram_quantile(0.95, sum by (le) (hinc(motel_app_response_seconds{app="A",release="NEW"})))`,
  `inc` and `hinc` the threshold rules' over `[<e>m]` (their guards' offsets moved by the window and any offset), for a relaunch after a stop over `[<e>m − 40s]`;
- **the old**, asked only once the new is over a bound: the same over
  `release="OLD"`, from e before the cutover to the first push of
  motel's the store took after it and gathered after it (`oldWindow`:
  `[<2e − o>s] offset <o>s`, o the whole seconds from that push to the
  check's time, so the window ends within a second past it). Its
  answers in the last half minute before the cutover reach the store
  with that push, and one push's samples are stamped milliseconds
  apart, the request series before motel's own. Gathered after it is
  stamped more than 10 s after it (the store stamps an import within its
  request's budget, as for `relaunchSkip`): one stamped sooner may have
  been gathered before the cutover, without the last answers
  (/code-review pass 2 of this change). The push is asked once a
  comparison, when the old release is first read, and kept:
  `min(tfirst_over_time(process_start_time_seconds{job="moteld"}[<e − 10s>]))`
  at the check's time. Its own ask (below) has found a push in the
  minute before, which from the second minute on is one; at the first,
  it can be one stamped within the 10 s, and with none found the check
  is asked again, as that ask is, until a minute past its time, then
  missed (the next push lost; `TestPostDeployAsksAgainForTheOldWindowsEnd`).
  With no outage that push is the first or the second after the
  cutover, and the window reads the samples the one before it read,
  which ended a push past the cutover (`[<e+30>s] offset <e−30>s`), but
  for one more push when the first came within the 10 s. With the store down over that push
  and back by the check, the store held the old release's counts as
  they stood at its last push before the outage, and the baseline was
  as short as the outage was long before the cutover, or none: a
  warning the whole baseline withheld was told against a few
  responses, or as `too few to compare`
  (`TestPostDeployReadsTheWholeBaselineAfterAnOutage`; over the store,
  `TestPostDeployTheBaselineOverTheStore`: 140 of 200 2xx). The first
  push after the outage holds the old release's final counts: liveswap
  keeps the release before beside the current one and pushes both
  until the next deploy, and a moteld restart ends the comparison. It
  also holds what the old instance answered meanwhile, as it drained,
  which the store cannot part from them. Not to the check's time
  (/code-review of this change): the window would then read every
  answer of a long `drain`, and the errors of the requests the old
  instance's stop cuts, as its baseline (over the store, 15 5xx where
  10 were due).

The checks due at a tick run at once, each within the store's 10 s
budget, so a slow store does not stretch the minute between them.
A check is **skipped**, neither a pass nor a failure, while the new
release has fewer than `min_requests` responses sent (aborted left
out). The p95 is of the responses timed, the histogram's count (a cache
hit is sent and never timed), and a release has one only with
`min_requests` of them: on a cached site, a few misses after a deploy,
one of them a cold start, would otherwise make the quantile, and the
windows are cumulative, so the same slow request would fail every
check after it (/code-review pass 4 on operator rules). An old release
with fewer timed is no p95 baseline. A check counts only when the store
holds a push of motel's from the minute before its time
(`max(present_over_time(process_start_time_seconds{job="moteld"}[1m]))`,
asked first, once a check at its time, and before the floor, so a skip
is drawn from fresh counts too; the old release's window ends at a
push of its own, above): the store stamps a push as it takes it
and back-fills none it missed, so a check read past its last push reads
the counts as they stood then. Without the ask, a store down from
minute 1.5 to 5 answered minutes 2 and 3 with one snapshot, and a warning counted three failing
checks over a minute and a half of responses; down over the window's
end, the late checks passed on it and the comparison ended as if the
release held (`TestPostDeployCountsNoSnapshotTwice`,
`TestPostDeployCountsNoCheckTheStoreTookNoPushFor`). A minute is the
span between two checks, so no two count one push, and it holds a push
lost (they are 30 s apart, stamped milliseconds after their gather).
A check with none, whose store has taken a push since (the same ask at
the tick's time less 10 s, once that is a minute past the check's time,
so a push it finds is after it and not one of the check's own minute
made searchable late), is **missed**: none will come for it. It is
skipped, a debug line (`the post-deploy check is skipped: the metrics
store took no push`), and the checks after it read its minute's
responses, the windows being cumulative; the window's last ends the
comparison unfinished, a warning line (`ended unfinished: the metrics
store took no push of motel's for its last check`), since the responses
after the store's last push for it are never read
(`TestPostDeployGoesOnPastAMinuteTheStoreMissed`). One the store does
not answer, or holds no push for nor since (down, read-only, or motel
not pushing), is **asked again** at the next tick (a debug line, `the
post-deploy check is asked again`), and the minutes it held up after it
in turn, one a tick, each read at its own time, so failures equal to
the window's minutes stay reachable unless a minute was missed; a
minute a stalled tick left behind is made late the same way. A store
that has not answered, or held no push, 10 minutes past the window's
end ends the comparison, with a warning line (`ended unfinished`) whose
error says which. It **fails** when the new release is over
`max_p95` with a p95 above 1.2 × the old's (a quantile is an estimate
inside a bucket), or over `max_5xx_share` and worse than the old: an old
release within the bound makes crossing it the regression; an old one
already over it needs a share above 1.2 × its own, and further above it
than chance puts two samples of one rate (a two-proportion z-score of
2), so an app that errs steadily is not told at every deploy. That is
this design's refinement of the planning's `new 5xx > old 5xx`
("Decisions"), which the operator confirmed on 2026-11-12. An old
release with fewer than `min_requests` responses sent in its window, or with none, is no baseline: the bound alone
counts. A pass resets the count; a check skipped neither breaks nor
extends it, so "in a row" counts the checks over the floor. After `failures` failing checks in a row, motel
reports one `post_deploy_regressed` through notify's engine (the filter,
the bucket, the journal line), and the comparison ends: `blog v2
regressed 3m after its deploy, over 240 responses: 5xx share 0.0833
against 0.004 before it; 3 failing checks in a row (rule regress)`, a share
to 1/10 000, a p95 to the millisecond. With no baseline, it says which:
`no release before it to compare`, or `the release before it sent 12
responses, too few to compare`; and for a p95 over its bound with no
old p95, `the release before it had 6 responses timed, too few to
compare its p95` (a cached site's old release can send enough and time
too few; Copilot round 3 on #429). A relaunch whose instance had
stopped says so in place of both: `blog v1 is over its bound 3m after
its relaunch (its earlier instance had stopped), over 240 responses:
5xx share 0.0833; 3 failing checks in a row (rule regress)`, with the
same name, labels, severity and audiences; a new release after a
stopped one keeps `regressed … after its deploy` and `no release
before it to compare`. The release before is not named:
the filter keeps the event's own release whole, and would mask another
git sha. It never acts: no refusal, no rollback (requirement 4). A new
deploy or rollback of the app ends the comparison in flight and starts
its own; the window's end ends it with no event; a reload follows the config
serving at each check (a rule taken away ends it, a changed one applies
from the next check), and the last config's Stop drops what is in
flight. A moteld restart mid-window loses it ("Accepted residuals").
Each comparison says at Info that it starts (the app, both releases,
the rule's bounds) and, once, how it ended: the window's end, at the
tick after its last check (or at a deploy before that tick), saying
`the release held` with the last judged check's numbers (`though its
last judged check failed`, by that check's verdict), or `having judged
no check` when no check weighed a bound, so silence is never read as a
pass (#511); a regression, beside its event; a new deploy, rollback or
relaunch; the rule taken away; or unfinished, a warning.
Each end carries the checks judged, skipped and missed. The last
config's Stop (moteld stopping, or a reload to a config with no metrics
line) drops what is in flight with no line. docs/monitor.md quotes the
lines.

## How close each alert is

`moteld monitor rules [--json]` (notify/ruleslist.go, notify/rulescmd.go)
lists every alert motel can raise on the loaded config, so that a
screen, the laptop client of #212 later, can show how close each one is
to firing. It reads `GET /notify/rules` on the admin socket, root and
the motel uid only, as `moteld monitor silence` does, and is refused to
another user with the same words. The names are silence's closed set
(notify/silenceable.go, `silenceableAlerts`), which its source-reading
test holds to what motel emits; the table there carries each detector
alert's first severity and whether a number stands behind it. One list,
so a listed name is a silenceable one and back (a test).

**The split.** Each store rule motel renders is a `ruleTerm`: `value`
(the MetricsQL whose series are the number compared, one per subject),
`op`, `threshold`, and `guards`, further terms joined with `and`.
`expr()` is the one join, and `rules.yml` holds its output: the file was
byte-identical before and after the split for a config with every kind
of line (16,891 B, with the request guard of #442), and a test joins each listed rule's parts back
together and compares them with the rendered `expr`, for every rule of
`motel-store` and `motel-operator`. The guards are:

- the sample floor of `5xx_share`, `p50`, `p95` and `cache_hit_share`
  (`count >= min_requests`), which a screen shows as "too few to judge"
  rather than as distance: vmalert cannot tell that from "under the
  threshold";
- a request threshold's `pushedNow` (`and on (app) (…)`, listed with
  its `match`), which has no op: the app is one motel's last push says
  is observed, so one whose `observe` line is gone is not read;
- `request_rate`'s `pushBefore` (`and on () …`, listed with its
  `match`), which has no op and no labels: the store holds a push from
  the five minutes before the window, without which `SPAN` is unknown
  and the value has no series;
- `request_rate`'s `observedBefore` (`and on (app) (…)`, listed with
  its `match`), which has no op: that push observed the app, without
  which the app's counts cover part of `SPAN` alone;
- disk_fill's short window (`< 0`) and its history term, which has no
  op: it holds when its value has a series at all;
- `metrics_store_disk_fill`'s hour window and its history term, as
  disk_fill's.

The seven threshold metrics and `app_memory_high` split with no guard
of their own beyond the floor and the request terms above. `ChannelFailed`'s vmalert rule is listed
as an event: its threshold is 0 on a counter, nothing to be close to.

**What a store rule lists.** `value_query`, `op`, `threshold`, `unit`
(share, seconds, requests/s, cores, bytes), `for_seconds` and `guards`
(`query`, `op`, `value`, `match`, `meaning`). The client runs the query on
`vm.sock` (0660 root:motel). The listing's `store` says how:
`query_offset_seconds` is vmalert's `-evaluationInterval` plus its
`-rule.evalDelay`, read from the unit setup installed, or the one it
writes on a box with none yet (65 s): each
evaluation is stamped (now − evalDelay) truncated to the interval, so
rules evaluate data up to about 65 s old (measured on Debian's 1.112.0,
the spike of 2026-11-13). A test holds every group's `interval` to the
flag. Pending and firing are vmalert's `ALERTS` and `ALERTS_FOR_STATE`
(whose value is `activeAt`): both are written, pending included, with a
gap around each evaluation, so the listed queries look back two
intervals; 90 s found neither series once a minute. Pending to firing
took `for` plus about a minute. The price of the lookback: a resolved
alert shows for up to two minutes, and at the change both its pending
and firing series show (docs/monitor.md says how to read them).

**Evaluated on the box** (rulesvalues.go). A laptop cannot reach
`vm.sock`, so moteld runs the listing's own queries itself, for
`moteld monitor rules` and for a person's read of the rules over HTTPS
(`GET /_motel/rules`, `GET /_motel/apps/<app>/rules`,
liveswap/access/DESIGN-access.md) alike: one evaluation at a time for
the whole process, kept 30 s (`rulesEvery`) for every reader, the
failure too, within 2 s (`rulesBudget`) that a reader going away does
not cut short, journalled once. An evaluation is each distinct value
query at now − `query_offset_seconds` (what vmalert compared: the
readings' `measured_at`), and `state_query` and `active_since_query`
once each at the store's present: N store rules cost at most N + 2
instant queries per 30 s, whatever the number of people, run four at
once (`rulesAtOnce`), since the store, capped at 96 MiB, also answers
vmalert, the pusher and `GET /<app>`'s metrics. Each series of a value
is one reading (`app`, or `path` as `instance`, or neither), the value
rounded to six significant digits (a longer run of digits says nothing
a person reads, `metricsview.go`'s `roundTo`); a
point that is NaN or an infinity (a share of no responses, a cap of 0)
is left out of its series, not a failure of the whole answer. Its
`state` is the `ALERTS` series of that alert name and subject, firing
over pending, else `inactive`; `active_since` is `ALERTS_FOR_STATE`'s
value. A subject vmalert holds pending or firing that the value query
gave no series of at that time is a reading with its state and no
value. Any query that fails fails the whole evaluation: the listing's
`store.values` is then `unanswered` and no store rule has readings, so
none reads `inactive` for a state not read. The cache is keyed by the
socket, the timing and every query, one entry a set, so a config whose
rules differ never reads another's numbers, and two read in turn (a
reload's old and new, for a moment) each evaluate once per 30 s.

`post_deploy_regressed` is one name for every `post_deploy` line: when
every line is pinned to an app, the listing names the app (`app`) or,
when they name several, the apps (`apps`, an addition to the JSON), so a
viewer of another app is not told it applies to theirs; an app's read
holds it, as its own (`app`), only when the app is among them.

**What a check lists.** For motel's own detectors, the number each
already holds, with `measured_at`: nothing is polled for the listing.
`disk_low`: each filesystem's used percent at the last minute's statfs,
its `levels` (80 warning, 90 critical, each clearing 5 points under),
and the `level` it fires at now, which the gap makes a state; one whose
statfs did not come back keeps its last reading, and its time, as its
alert keeps firing, unless another path measures its filesystem now.
The table shows durations to the second and percents rounded down, so
a number is read on its side of its threshold, and says how old a
reading is past twice its check's cadence (a statfs that hangs, an
unreadable record); the JSON has them as measured, with `measured_at`.
A reload that points at another backup record drops the first one's
ages.
`backup_stale`: each app's age of its last complete backup at the last
record read, against `status.StaleAfter` (3 h). `watchdog_throttled`:
each app's restarts in its window against its budget, read from the
watchdog's memory when asked (liveswap's `WatchdogBudgets`); it fires
when a further restart is needed while the budget is spent, so a
spent budget with a healthy instance is close, not firing.
`metrics_store_down`: how long every push has failed, as of the last
push, against 5 m. `metrics_rules_down`: the reads in a row without
vmalert up, against 3. Everything else is an event: deploys, rollbacks,
`relaunch_refused`, `cert_failed` (motel computes no certificate
expiry; it grades a failure only), the backup record's classes,
`metrics_store_read_only`, `metrics_store_killed`, `ChannelFailed`, `post_deploy_regressed`.
The heartbeat, `NotifyTest` and the deploy mute are not listed, as they
are not silenceable: they are not about the box.

**No metrics line.** The store's rules and chain are absent, and so is
`store`: the list is what the config can raise (silence's rule), and a
rule absent says the same as one marked unavailable, with one shape
fewer.

**The file vmalert reads.** The listing is the loaded config's render,
and vmalert evaluates `rules.yml`: a write that fails at a load
(`EIO`, a read-only `/var/lib`: `applyRules`) or a retire that fails at
a reload that takes the `metrics` line out (`retireRules`) leaves
another config's rules there while the load succeeds, with one Error
line in the journal. So the listing compares the file with what this
config's Start writes, byte for byte (`rulesFile`), and `rules_file`
says when they are not the same: `differs` (with the line, another
render; with none, not the render of no rule a retire leaves, so
vmalert may evaluate rules the listing does not show), `missing` (a
`metrics` line and no file, or no state directory:
`errMetricsNotSetUp`), or `unreadable` (`EACCES`, `EIO`: said as
such, never as a difference). With no `metrics` line, no file (or no
setup) is nothing to say. A reload between two configs with no
`metrics` line writes nothing there (neither has a `MetricsStore`), so
a failed retire is mended by a restart, whose gate retires the rules;
docs/monitor.md says so. The table ends with one line that states it;
neither shows what the file holds, which is root's and the motel
user's to read (0640 `motel:_victoria-metrics`), not the listing's to
print. The command exits 0: the listing was given, and `rules_file` is
what a script tests. It speaks for the file, not for vmalert: vmalert
re-reads the file within 5 s of a write (`-configCheckInterval=5s`),
so for those seconds after a load it may still run the old one
unmarked, and whether vmalert accepted the file is not read (the Owed
row on a render vmalert refuses). A listing in the milliseconds of a
load, between notify's engine taking the config and the write, is
marked. In a reload that fails at an app's Start after the monitor
app's ("Accepted residuals"), the engine serves the candidate through
the gap and the file is the candidate's, so the listing is the
candidate's, unmarked; once the fallback has written the serving
config's rules back (`pusher.release`, before the engine goes back),
both are the old config's again, and a fallback write that failed is
marked as any other.

**Why not annotations.** The parts could ride in each rule's
annotations (and a client read `rules.yml` or vmalert's API). They are
sent with the alert to Alertmanager, and the `json` and `ntfy` channels
are webhooks whose payload carries every annotation: a deployer's
channel would receive the box's query text. The file is vmalert's
input, root-readable, and would become an interface. The listing carries
no annotation either: an operator's words and the summaries stay with
the notifications. What it carries is motel's own query text, rule and
app names, filesystem paths, already readable in `rules.yml` (0640
`motel:_victoria-metrics`) by the same users. A test checks that no
channel URL, secret name or annotation text is in it.

**Deferred: recording rules (C).** One recording rule per value and
guard would give history (sparklines). Measured by `vmalert -replay`
over a day of 10 apps: about 90 concurrent series, 119 to 130 KB a day
(about 5 to 6 % of the box's 2.2 MB a day), and since each record runs
its alert's subqueries a second time, vmalert's query load about
doubles (65 ms an iteration for 83 records against 31 ms for the
operator group). Alerts reading the records instead would remove the
double work and lag each alert a minute. Not read by anything today.

**Deferred: pushed Go series (E).** The checks' numbers as series:
disk used ratio, backup last-OK time, watchdog restarts, certificate
NotAfter (new code): about 35 series for 10 apps and 12 certificates,
history of numbers the listing already reports live.

Not here: `-vmalert.proxyURL` on the store (vmalert's own API over
`vm.sock`, an open question of its own), certificate expiry, recording
rules, new series.

## The chain

| Event | Source | Kind | Severity | Fires | Resolves |
|---|---|---|---|---|---|
| `metrics_store_down` | metrics | state | warning | every push has failed for 5 minutes | a push succeeds |
| `metrics_store_read_only` | metrics | state | critical | the store's own `/metrics`, read over the socket once a minute, has `vm_storage_is_read_only` above 0: its disk is below its free-space floor and nothing new is kept | one read has it 0 |
| `metrics_rules_down` | metrics | state | warning | the store has not seen vmalert up (`max(max_over_time(up{job="vmalert"}[3m]))` empty or 0) at three reads in a row, a minute apart | one read sees it up |
| `metrics_store_killed` | metrics | event | warning | the kernel killed the store: the drop-in's `ExecStopPost=` (only when `$SERVICE_RESULT` is `oom-kill`) says so at err under the store's unit and adds a line to the state directory's `store-killed`, as motel (`runuser`): the time and the limit, or `box` when the store's cgroup counted no `oom` (the box's own out-of-memory killer, which a higher limit would not help). motel takes it at each push (30 s), by a rename under the lock the hook appends under (`store-killed.lock`, flock), and tells it only while a config runs notify with an operator channel kept that receives warnings, the lines waiting otherwise and while the hold cannot be read: one alert for every line there, at most one an hour (`killHold`, its last kept on disk in `store-killed.told`, so a restart keeps it): a store killed again and again is told once an hour with how many kills, every kill in its own journal at err. A kill while moteld is down, or with no channel, waits in the file; a stop, a restart by hand, an upgrade or a failed start writes nothing | — |

A read the store does not answer is no reading: `metrics_store_down`
says so.

**Read-only is motel's to tell, not a rule's.** A read-only store
refuses every write, its own scrapes among them (measured on Debian's
1.112.0: `/metrics` has the flag at 1, `max(vm_storage_is_read_only) > 0`
returns nothing), so the rule slice two first shipped could never fire,
and `up{job="vmalert"}` went unstored with it. motel reads the flag
from the store's `/metrics` and reports it through the engine, at every
read that finds it set (the engine drops what it is told while no
config runs notify, so one told only when it changed could be lost).
While a fresh read has it set, the two things that follow from it are not told as something
else: the count toward `metrics_rules_down` does not run, and
`metrics_store_down` is not raised for the refused imports. One read
the store does not answer leaves that standing (a store at its floor is
slow); three in a row end it, since the store may by then be down, and
`metrics_store_down` says that.
 When the last config with a `metrics` line stops, the
chain's keys are reported cleared, so nothing fires on with no source. The
heartbeat (DESIGN-notify.md, "Dead-man and uptime") vouches for the box,
motel and Alertmanager; these three for the store and vmalert; the store's
own scrape of Alertmanager feeds the second `ChannelFailed`.

## metrics in GET /<app>

The deployer's route and credential, unchanged (the fresh-slate draft,
2.8): `GET /<app>` with the bearer JWT `deploy_trust` accepts. With a
`metrics` line loaded, the status gains:

```json
"metrics": {
  "window": "1h",
  "at": "2026-11-10T12:00:00Z",
  "memory_bytes": {"now": 31457280, "max": 41943040},
  "memory_max_bytes": 268435456,
  "cpu_cores": {"avg_5m": 0.004, "avg": 0.003},
  "requests": {"total": 1234, "per_second": 0.343, "by_class": {"2xx": 1200, "4xx": 31, "5xx": 3},
               "5xx_share": 0.0024, "p50_ms": 12.3, "p95_ms": 80.1, "cache_hit_share": 0.61}
}
```

The window is `?range=`: `1h`, the default, or `24h`, a fixed set
(`MetricsRanges` in liveswap/wire, beside the object's type, `Metrics`); any other is a 422, on a box with no
store too. Ten fixed queries over the socket, scoped to `app="<name>"`
and run at once. Two `query_range` templates over the window, at a 60 s
step for the hour and 5 m for the day, the memory
(`motel_app_memory_bytes{app=…}`)
and `sum(UNIT_CPU)` over `app=…` ("Operator rules") at `[2m]` (`[5m]` for the
day, one step), the running unit's: summed over every unit, a point
after a cutover read the stopped unit's rate beside the new one's,
double, and a stopped app had points for the rate's window after its
last push, now for 75 s (the present is `avg_5m`'s, below); one instant `max_over_time(motel_app_memory_bytes{app=…}[<window>])` for `max`, since a
60 s step holds one of the two samples a minute the push writes and a
peak between steps would be lost (Copilot on #423). The present is
queries of its own, whatever the window:
`max(last_over_time(motel_app_memory_bytes{app=…}[75s]))` for `now`
and the same of `motel_app_memory_max_bytes` for `memory_max_bytes`,
the last push within 75 s as `app_memory_high` reads them
(`memoryShare`); and for `avg_5m` the hour's CPU range (`[2m]`, a 60 s
step) over the last four minutes, whose points after the fourth minute
back it averages: at most four 2 m rates, which cover the five minutes
up to the newest, each the unit that ran at its step, so that it spans
a cutover. It is said only when the newest of them is within two steps
of now. One instant rate of the newest unit, which `avg_5m` was for a
day of this branch, covers that unit's life alone: 60 s after a
deploy, a boot's burst read as the last five minutes (the review of
#577); and the instant that then gated the mean let an app down for
minutes and started again 20 s ago, its new unit with no rate yet,
read its old unit's points of minutes before as the last five (its
second round). The range's newest point is on its step's grid and holds a sample the
store carried onto it: read as the present, the day's `now` was the
memory of up to 5 minutes before (24 MiB where the hour said 13,
#577), its cap and `avg_5m` alike, and an app stopped, or a cap a
later release dropped, read as the present for up to three steps
after (until 2026-11-19 the view kept a newest point at most three
steps old). `at` is the range's newest point, of memory or CPU, not
the time of a push; `max` and `avg` are over the window. `now` and
`memory_max_bytes` are absent with no push in the 75 s (the app
stopped, no cap, or the pushes failing), and `now` is present with one
when the range has no point yet (a unit started since the day's newest
step); `avg_5m` is absent with no point in the last two steps:
`UNIT_CPU` gives a point only while the unit pushed within 75 s before
it, so a stopped app shows `avg_5m` for up to about 3 m 15 s after its
last push (75 s, and two 60 s steps; the accepted row below), and an
app started seconds ago has none until its unit has a rate. It is
absent too with no CPU point in the window's range, since it sits
beside `avg`; a number with no points is absent (`max` too, when the
window holds no raw sample). The CPU averages are rounded to a millionth of a core: an
unrounded float is a run of twenty digits, which an older moteld's
filter over the whole status masked as a generated value.

`requests` is four instant queries over the window, each counter
through the operator rules' guard with the window as its own
(`inc` and `hinc`, "Operator rules"; notify/metricsview.go,
`requestQueries`): `sum by (class)` of
`inc(motel_app_requests_total)`, `histogram_quantile` at 0.5 and 0.95
of `sum by (le)` of `hinc(motel_app_response_seconds)`, and
`sum by (result)` of `inc(motel_app_cache_responses_total)`. For the
hour:

```
sum by (class) (((increase_pure(motel_app_requests_total{app="A"}[1h])
      unless (present_over_time(motel_app_requests_total{app="A"}[1d] offset 1h)
        unless (last_over_time(motel_app_requests_total{app="A"}[1d] offset 1h)
                > first_over_time(motel_app_requests_total{app="A"}[1h]))))
    and (tfirst_over_time(motel_app_requests_total{app="A"}[1h])
      > scalar(min(tfirst_over_time(process_start_time_seconds{job="moteld"}[62m]))) + 15))
  or increase(motel_app_requests_total{app="A"}[1h]))
```

and the day's the same over `[1d]`, its push term over `[1442m]`.
Neither of the store's functions alone: a series appears with its
first push, already at that push's count, which `increase` drops when
it is large (measured on 1.112.0 in e2e metrics 3a: 21 cache misses
read as 0, so a hit share of 1; 22 responses under a series not pushed
at zero read as 0); and `increase_pure`, which these queries used until
2026-11-12, read a series' every count since moteld began as the
window's own after a gap in the pushes over the window's start (a
20-minute gap at 10 a push: 4 990 where `increase` reads 990 of the
1 200 made), and for the first hour or day after the metrics line is
first loaded on a box whose observer had counted (7 800 where 600 came
in the store's half hour). Measured against the store in
`TestMetricsViewCountsOverTheStore`. On a store younger than the window
a series that comes after the push's first sample is counted from zero
(the 22 read as 22, at the day too); one that came with it, under
`increase`, reads the counts since that first push. The guard reads
each series three more times (`tfirst_over_time` over the window, and
the day before it twice) and the push series once: on a store holding
a day of ten apps at the push's 30 s (421 series, 1.3 million samples),
a day's request query took about 1 ms against about 0.5 ms for
`increase_pure` alone (2026-11-12, uncached). `per_second` is the total over the window's length;
`5xx_share` is of the responses sent (the total less `aborted`);
`cache_hit_share` is hits and stale hits of the responses a cache spoke
for. Every release in the window is summed: the status beside it names
the current one. Every float is rounded (shares to 1/10 000, rates to a
millionth, so that a day's few requests are not 0, milliseconds to a
tenth), for the CPU averages' reason. A
share or quantile with no response under it is absent, and so is
`requests` when the store holds no request series for the app.
The store answers 5 s behind the present (30 s on a store set up
before the 5 s, until setup runs again)
(`-search.latencyOffset`). No free-form query, no label enumeration, no
box series, no other app: the name is the configured app the route
already resolved.

The answer is best-effort: one 2 s budget for the ten queries, run at
once, and cached per app and window for 30 s, so a token (a stolen one,
T2) cannot drive the store harder than ten queries per app and window
per 30 s, twenty with both windows. A store that does not
answer is `"metrics": {"error": "the metrics store did not answer"}`,
fixed text, and the status is otherwise the same; the route never waits
longer or fails for it. The cause is a warning in moteld's journal
(`monitor metrics: GET /<app> answered without metrics: the metrics
store did not answer the view's queries`, with the app, the range and
the error), cached with the failure, so at most one per app and window
per 30 s, and again at the first ask after a load (each load's view
starts with no cache): a store that takes pushes but fails the view's
queries (the budget, the 4 MB cap, a point it cannot read) leaves
`metrics_store_down` quiet, and the deployer's fixed text is all
anyone else sees. No filter runs over it: it is the store's figures
and moteld's words, as every field of a status but the app's text.

## An app's series

`GET /_motel/apps/<app>/series[?range=1h|24h|7d|14d]` (liveswap's route,
action `app.series`, for a viewer of the app or of the box:
liveswap/access/DESIGN-access.md) gives a person the app's numbers over
a window as points, which `motel metrics` prints and `motel` alone
draws. Experimental. The window is the reader's one choice, from a
closed set (`wire.SeriesRanges`); no panel, step or query is theirs.
notify installs the source with the `metrics` line, beside the summary's
(`seriesSource`, notify/seriesview.go); with none the route says
`"store":"off"`.

Four range queries over the socket, scoped to `app="<name>"` of the
route's handle, at the window's fixed step, run at once:

| Panel | Query (`STEP` the window's step) | Each point |
|---|---|---|
| `memory_bytes` | `max(max_over_time(motel_app_memory_bytes{app=…}[STEP]))` | the step's highest push: a peak between two points is not lost (a plain selector's point is the push at the step: 100 where the step held 500, `TestSeriesViewOverTheStore`) |
| `cpu_cores` | `sum(increase(motel_app_cpu_seconds_total{app=…}[STEP])) / STEP_SECONDS` | the CPU every unit used in the step, a second of it: its average cores. Not the summary's `UNIT_CPU`, which gives a point only when a unit pushed in the 75 s before it, so over an hour's step an app stopped at ten to, or a moteld restarted then, had no point for an hour it ran (the series read's fourth review); the store's `increase` drops a large first sample (a unit pushed first after it ran for hours), so the line's first load is no spike (`TestSeriesViewOverTheStore`) |
| `requests_per_second`, `5xx_share` | `sum by (class) (inc(motel_app_requests_total{app=…}))` over `[STEP]`, the summary's guard ("Operator rules") | every class over the step, per second; 5xx of those sent (`aborted` left out), no point where none was sent |
| `p95_ms` | `histogram_quantile(0.95, sum by (le) (hinc(motel_app_response_seconds)))` over `[STEP]` | the step's responses, in ms; no point where there were none |

| Window | Step | Points a panel, at most | Body, measured (below) |
|---|---|---|---|
| `1h` | 60 s | 61 | 6.2 KB |
| `24h` | 5 m | 289 | 30.2 KB |
| `7d` | 30 m | 337 | 35.6 KB |
| `14d` | 1 h | 337 | 35.5 KB |

The window ends at the last multiple of its step: the store aligns a
range query so itself (measured on 1.112.0: start and end rounded down
to the step unless the query asks `nocache=1`), which lets it reuse
what it computed for the last one, so the newest point is of the last
whole step, up to a step old (an hour over 14 days), and the body's
`end` says which; and the end is at least the store's latency offset
old (5 s), since a step that ended in the last seconds may not hold its
last push yet. (The store's own offset changes nothing in these range
queries: 1.112 applies it to a range query's last points only at a step
under `-search.maxStepForPointsAdjustment`, a minute, and motel's
smallest is a minute; read in its source by the series read's third
review, not measured.) A step with no sample is no point: a gap, never a
zero (measured with vmalert-tool: no point inside a ten-minute gap in
the pushes at the hour's step; the first step after the gap counts its
own push alone, the store keeping no sample from before the gap as its
base, so a gap is no spike; over an hour the gap's counts are in). The
store leaves a step with no response out of a quantile's answer.
Values
are rounded as the summary's are (bytes whole, cores and rates to a
millionth, shares to 1/10 000, milliseconds to a tenth). A panel with
no point in the window is absent: the request panels for an app no
observe handler names.

One set of queries per app and window every 30 s at most for the
process (`theSeries`, keyed by the store's socket, not a config's
client of it), whatever the number of people and configs, one
at a time (the others wait on it), within a 3 s budget that a caller
going away does not cut; a failure is kept as long as an answer, told
as `"store":"unanswered"` and journalled once (`monitor metrics: a
person's read of an app's series was answered "store":"unanswered"`,
with the app, the window and the error). Entries past 30 s are dropped
as the next is made, so what is held is at most the answers asked for
in the last 30 s: up to 1,685 points (27 KB) an app and window, about
1 MB for ten apps' four windows. The route marshals the body per
request: its words pass the app's filter, its numbers none (DESIGN-access.md),
so the filter sees a few hundred bytes. Measured per request with a
14-day body of every panel's 337 points (45.8 KB, every value long):
0.39 ms for the whole route, a token checked, 0.29 ms of it the body;
through the filter whole, at the 2.2 to 2.5 MB/s step-2-reads design
measured, it would be about 20 ms. So the cache holds the source's
answer, not filtered bytes.

**Measured 2026-11-20** on this repository's dev VM (arm64, Lima),
against Debian's `victoria-metrics` 1.112.0 under the box's flags and
caps (`-retentionPeriod=14d`, `-memory.allowedBytes=96MiB`,
`-search.latencyOffset=5s`, `MemoryMax=256M`, and `CPUQuota=200%` with
`GOMAXPROCS=2` for a two-core box), reached through
`systemd-socket-proxyd` on a unix socket as `vm.sock` is, by notify's
own `askSeries` and store client. The store held 14 days of synthetic
pushes at 30 s for ten apps (seven behind observe, each with two
releases' requests, histogram and cache series, deploys every one to
three days, two stopped for hours, one moteld restart) and 1,000 filler
series, pushed on live every 30 s: 2,741 series, 57.7 million samples,
9.9 MB on disk. It was backfilled under a 2 GB cap (the import of 14
days at once was killed at 256 MB twice; a box fills its store 30 s at
a time) and restarted under the 256 MB one before the queries. Each
fetch is the four queries of one app and window, the store up 40
minutes:

| Window | One fetch (median, max of 10 apps, one after another) | Again (store's cache warm) | An app with no observe |
|---|---|---|---|
| `1h` | 2 ms, 5 ms | 1 ms, 3 ms | 1 ms |
| `24h` | 22 ms, 27 ms | 21 ms, 22 ms | 1 ms |
| `7d` | 64 ms, 73 ms | 52 ms, 61 ms | 2 ms |
| `14d` | 96 ms, 108 ms | 80 ms, 88 ms | 2 ms |

Every app and window at once (40 fetches, 160 queries): 0.96 s, no
error. The dearest query is the 14-day p95, the guard's three reads of
a histogram's day before each of 337 steps: 46 ms through the store's
cache, 68 ms with `nocache=1`. So time is not the limit: the 3 s budget
is 28 times one 14-day fetch and 3 times the 40 at once.

**Memory is, and it is breadth, not the long windows** (measured
2026-11-20 on the same VM and dataset, the store under the box's flags
with motel's own rules rendered for a config of six every-app rules,
evaluated by vmalert every minute, and the box's `scrape.yml`; each run
watched at least an hour after its last read; research notes beside
this repository's, `series-long-window-memory/NOTES.md`). What fills
the store is its caches, and what fills them is how many distinct
series and (filter, time range) pairs a read touches, whatever the
window: every app's 1h at once took it to 160 MiB, 24h to 181, both to
200; 7d and 14d without p95 to 181, with it to 234. Three caches,
metricIDs, metricName and rollupResult, fill to 64 MiB each and
tagFiltersToMetricIDs can reach 128, whatever `-memory.allowedBytes`
says: from 32 to 256 MiB it moves only tsid (64 to 128) and the small
block caches, and 1.112.0 has no flag for those three
(`-storage.cacheSizeStorageTSID` and `-storage.cacheSizeIndexDBTagFilters`
at 16 MiB still report maxima of 64 and 128). The growth comes late:
the cgroup holds near its first minute's level for 1 to 25 minutes
after a read, then climbs 30 to 130 MiB in a minute or two with no
read, to the Go runtime (80 to 90 MiB) plus the caches' reported size,
and stays there after the caches expire. Under no cap, every app's four
windows at once and then one person's screen moving through every
app's windows for an hour peaked at 414 MiB with the rules (393
without), flat for the hour after. With nobody reading, the rules and
scrapes alone hold the store at 186 to 194 MiB. By the box's size, the
broadest read alone peaked at 213 MiB for 5 apps, 277 for 10, 328 for
20.

So `MemoryMax=384M`, the owner's "300 and something" (2026-11-20),
holds an ordinary box and not every reading of a large one:

| Reading (rules and scrapes running) | Peak | Under `MemoryMax=384M` |
|---|---|---|
| 3 apps, two people's screens through every window for an hour | 251 to 257 (at 320M, 352M and 384M) | held, 133 MiB (34 %) free |
| 3 apps, every app's four windows at once, then two people's screens | 240 (at 352M) | held |
| 10 apps, one person's screen for an hour | 342 (at 352M, 2 % free) | inferred to hold, about 40 MiB free |
| 10 apps, two people's screens for an hour | — | **killed**, 55 minutes in (and at 352M, 68 minutes in) |
| 10 apps, every app's four windows at once, then one screen hour | 414 (at 1G) | **killed** at 64 minutes (at 320M at 17, at 256M at 18) |
| Nobody reading | 186 to 194 | held, half free |

A kill heals itself: systemd restarts the store (a second after the
first kill, longer after each, up to a minute: `RestartSteps=`), and it
comes back with the caches it saved at its last clean stop, not the
ones it was killed with (measured: 30 MiB of caches and 45 MiB resident
after, against 160 MiB before), so it is killed again only when the
same reads come again. Fetch times did not slow near the cap (the
broadest read's median 0.44 to 0.63 s, its slowest 1.05 s; a screen's
poll 2 to 4 ms). A kill is told: the drop-in's `ExecStopPost=` names it
at err under the store's unit with the limit, what is missed and how to
raise it, and leaves a line motel tells the operator of
(`metrics_store_killed`, "The chain"). Not measured on hotserve-1:
real pushes, a box's own number of series, and its own readers are the
numbers to check first (`systemctl show victoria-metrics -p MemoryPeak
-p MemoryCurrent`, and the store's `/metrics`, `vm_cache_size_bytes`
against `vm_cache_size_max_bytes`).

## The box's series

`GET /_motel/series[?range=1h|24h|7d|14d]` (liveswap's route, action
`box.series`, for a viewer of the box alone: DESIGN-access.md) gives a
person the box's own numbers over a window, as `GET
/_motel/apps/<app>/series` gives an app's: the same body (`wire.Series`
and `wire.Panel`), the same windows and steps, the same store words.
Experimental. `motel box metrics` prints them, and `motel` draws
them (`g` on the box screen, or `:metrics`). The window is the reader's
one choice, from the same closed set; anything else in the query is the
row's 422, after the caller's role is checked, so a caller who may not
read the box is told that and nothing of the query. A viewer of an app
alone is refused: the sums are every app's, so they tell of apps the
viewer may not see. Deploy tokens and the box channel are refused as on
`GET /_motel/rules`.

Six range queries over the socket, at the window's fixed step, run at
once within the same 3 s budget; none names an app, and none is the
reader's:

| Panel | Query (`STEP` the window's step) | Each point |
|---|---|---|
| `apps_memory_bytes` | `sum(max_over_time(motel_app_memory_bytes[STEP]))` | each app's highest push in the step, added: one series an app, so no app's peak is lost, and peaks at different times in the step add to more than was held at once (an upper bound; `TestSeriesViewOverTheStore`: 500 and 200 are 700) |
| `apps_cpu_cores` | `sum(increase(motel_app_cpu_seconds_total[STEP])) / STEP_SECONDS` | every unit's CPU over the step, a second of it, as an app's is counted |
| `moteld_memory_bytes` | `max(max_over_time(process_resident_memory_bytes{job="moteld"}[STEP]))` | moteld's resident memory, its highest push in the step |
| `moteld_cpu_cores` | `sum(increase(process_cpu_seconds_total{job="moteld"}[STEP])) / STEP_SECONDS` | moteld's CPU over the step, a second of it |
| `requests_per_second`, `5xx_share` | `sum by (class) (inc(motel_app_requests_total))` over `[STEP]`, the summary's guard | every observed app's responses together, as an app's panels count them |
| `disk_free_bytes` | `min(min_over_time(motel_disk_avail_bytes[STEP]))` | the least free space of the filesystems motel measures (the apps' root, Caddy's data, notify's state), each at its lowest in the step |

moteld's numbers are Caddy's own process collector's: Caddy 2.11's
`initMetrics` registers it in every config's registry, which the push
gathers under `job="moteld"` ("What motel pushes"). `scrape.yml`
keeps no scraped job's `process_*` today, but both queries name
moteld's job, so one kept later joins no panel: `TestBoxSeriesViewAsks`
holds that every `process_` read names it, `TestSeriesViewOverTheStore`
puts vmalert's beside moteld's and reads moteld's alone, and
`TestScrapeKeepsWhatMotelReads` reads the six queries as reads of the
push. The requests have no p95: a quantile of every
app's responses together is mostly the busiest app's, which its own
screen already shows, and the histogram's guard is the dearest query
of an app's ("An app's series"). The disk is the least free of several
filesystems, not their sum: the one to fill first is the one that
stops the box, and the lowest of each step keeps a dip a point at the
step would miss. A panel with no point in the window is absent, as an
app's is: the request panels with no app behind observe, every app's
with no app running.

What it does not hold, since the store holds none of it: the
machine's own memory, CPU and load, each unit's own numbers, and
Caddy's own request metrics. Those need a reader motel does not have
(`/proc`, a node exporter, Caddy's metrics kept by the scrape), each a
change of its own.

The view is the app's (`theSeries`), the box's answer kept under the
app `""`, which no app is named (liveswap's handle never gives it, and
the source answers an app read of it `unanswered` without asking): one
set of six queries per window every 30 s at most for the process,
shared by every person and config; a failure kept as long and
journalled once, as `monitor metrics: a person's read of the box's
series was answered "store":"unanswered"`, with the window and the
error. The cache holds at most four more answers, one a window, of up
to seven panels' points.

**Memory is not measured.** The read's breadth is every app's memory,
CPU and request series at once, the breadth "An app's series" found
fills the store's caches, not the window's length: it is near that
section's "every app's windows without p95" reading (181 MiB for ten
apps), but a box's own reading of it was not measured, alone or beside
people's app screens. The accepted kill row in "Triage" names it, and
its measurement is owed.

## Packaging and setup

The `.deb` **Suggests** `victoria-metrics`, for the reason it Suggests
Alertmanager (DESIGN-notify.md, "Packaging and setup"): Debian's unit
starts on install listening on `0.0.0.0:8428`, unauthenticated
(measured), and a `Depends` cannot
order motel's scripts before it. vmalert ships in the same package, so
there is one package to suggest. **`moteld monitor setup --metrics`**,
run by root, is the store's setup. On a box where Alertmanager's has
not run to its end (`motel-am.socket` not installed, not enabled or not
listening, or the service still masked: a first run that failed after
writing the socket unit), Alertmanager's runs first, as its recovery,
(DESIGN-notify.md, "Packaging and setup") and the store's only once it
has succeeded; where it has, Alertmanager's setup is not run, since it
masks and stops Alertmanager, which loses the alerts it holds in memory
and what waits in a group. The store's restarts it once, the first
time, so that it takes up its socket in the namespace (step 6), and not
again while that socket listens. `moteld monitor setup` alone is
Alertmanager's. The store's:

1. refuses unless Alertmanager's setup has run (`motel-am.socket` is
   installed): vmalert's outlet is Alertmanager;
2. `systemctl mask victoria-metrics.service`, then `stop` it;
3. `apt-get install -y --no-install-recommends victoria-metrics` unless
   installed, with `iproute2` when it is not (it is on every Debian
   install: `ip` makes the namespace);
4. writes the drop-in, the namespace unit, the store's socket and its
   proxy, Alertmanager's socket in the namespace and its drop-in
   `prometheus-alertmanager.service.d/20-motel-metrics.conf`, and
   `motel-vmalert.service` (all in the binary,
   `notify/units/metrics/`), and `/var/lib/motel-metrics` 2750
   motel:_victoria-metrics with `scrape.yml` and, unless motel has
   rendered one, a `rules.yml` of empty groups, which vmalert starts
   from until motel's render a moment later. The drop-in sets the
   store's data directory `/var/lib/victoria-metrics` to 0750 at every
   start (`ExecStartPre=+/usr/bin/chmod`): Debian ships it 0755, which
   lets every local uid read every series past the socket's group, and
   a purge and reinstall makes it so again;
   The drop-in's `ExecStartPost=` starts vmalert once the store's
   process has started, by hand or by motel's push: a `systemctl stop
   victoria-metrics` stops vmalert too, and motel's next push starts the
   store again through the socket, vmalert with it. To keep the store
   stopped, stop `motel-vm.socket` as well. The drop-in also backs the
   store's restarts off ("The store's restarts");
5. on a box set up before Alertmanager held its own listener in the
   namespace, retires the proxy shape: `disable --now
   motel-am-proxy.socket motel-am-proxy.service` and removes both
   files, so that `127.0.0.1:9093` is free for Alertmanager's socket,
   and says so. Until it runs, each load's warning names the proxy's files
   still there and says that setup retires them and restarts (or starts)
   Alertmanager once unless it listens in the namespace already;
6. `daemon-reload`, `unmask`; then, unless `motel-am-metrics.socket` is
   active, one `systemctl restart prometheus-alertmanager.service` (a
   start, and said so, when it was not running)
   (its transaction starts the namespace and the socket first), and
   says which it did;
7. `enable --now` the namespace, the store, both sockets and vmalert,
   then `restart` vmalert and `try-restart` the store's proxy, so a
   re-run's units are the ones running (the store was stopped in step
   2, so its start takes the drop-in);
8. `try-reload-or-restart moteld.service`, which renders.

Run again, it puts the store's units back as the binary ships them,
and Alertmanager's second socket and drop-in, and runs nothing of
Alertmanager's setup; `moteld monitor setup` puts Alertmanager's own
back. A re-run
that fails after the mask (an install, a unit written to a full disk, a
reload) unmasks the store on its way out, starts `motel-vm.socket` (a
connection that arrived while the store was masked fails the socket),
and starts the store and vmalert again if the store was running, so a stack that worked is not left
masked and stopped; one that fails from step 5 on also restarts
Alertmanager if its socket in the namespace is not active, so vmalert
is not left with no outlet. A first run that fails before step 6's `unmask`
stays masked, since Debian's unit without the drop-in listens on
`0.0.0.0`, and one that fails after it is left as far as it got, every
unit already written ("Accepted residuals"). Going back to a build
whose store reached Alertmanager through the proxy, that build's
`setup --metrics` fails to start its proxy's socket, since
Alertmanager holds `127.0.0.1:9093` in the namespace, until root runs
`systemctl disable --now motel-am-metrics.socket` (which stops
Alertmanager), removes it and
`prometheus-alertmanager.service.d/20-motel-metrics.conf`, and runs
`systemctl daemon-reload` (measured by the second opinion,
2026-11-12). The drop-in
replaces Debian's `ExecStart=`, so `/etc/default/victoria-metrics` (a
conffile) stays as shipped and an upgrade never prompts. One unit fact
was measured on hotserve-1 and is in the files: a socket unit bound
inside the namespace has `DefaultDependencies=no` and orders itself
after the namespace by hand (the first boot's ordering cycle).

## Paths

| Path | Mode | Owner | Writes | Reads |
|---|---|---|---|---|
| `/run/motel-metrics/vm.sock` | 0660 | root:motel | systemd (the socket unit) | root, motel |
| `/var/lib/motel-metrics/` | 2750 | motel:_victoria-metrics | setup (makes), motel | the store, vmalert |
| `…/rules.yml` | 0640 | motel:_victoria-metrics | motel, by rename; setup when absent | vmalert |
| `…/scrape.yml` | 0640 | motel:_victoria-metrics | setup | the store |
| `/var/lib/victoria-metrics/` | 0750 (the drop-in, at every start; Debian ships 0755) | _victoria-metrics | the store, vmalert's state through it | the store |
| `/run/netns/motel-metrics` | — | root | the namespace unit | systemd |
| `/etc/systemd/system/motel-metrics-netns.service`, `motel-vm.socket`, `motel-vm.service`, `motel-am-metrics.socket`, `motel-vmalert.service`, `victoria-metrics.service.d/10-motel.conf`, `prometheus-alertmanager.service.d/20-motel-metrics.conf` | 0644 | root | setup | systemd |

## Threat model

New: two resident daemons motel did not write, in a namespace of their
own, one reachable from the host by unix-socket permission alone; a
read path from the store into `GET /<app>`; and, with slice three, a
handler on every observed app's request path.

- **T1** (a poisoned dependency in an app): the socket and the state
  directory are not in its view (the probe's three keys); the store's
  TCP listener is in a namespace it is not in. It runs as the motel uid,
  so the view, not the mode, is the gate. Its responses reach the
  observer as a status, a time and a `Cache-Status` value, reduced to
  a class, a bucket and one of four results: an app can make its own
  numbers read badly, and no label of its choosing reaches the store.
- **T2** (a stolen deploy token): reads that app's `metrics` object,
  far less than the deploy it can already do, at most twenty queries
  per 30 s (ten per window); nothing of the box or of other apps; it cannot write to the
  store or reach vmalert.
- **T5** (RCE in motel): full read and write of the store (including
  its delete API) and the ability to rewrite `rules.yml`, which can make
  vmalert post any alert to Alertmanager, which T5 could already post
  itself. scrape.yml is setup's, but motel's uid owns the directory and
  could rewrite it to scrape anything the namespace reaches, which is
  the namespace's own loopback and Alertmanager: nothing T5 lacks. The
  bytes it sends through the store's proxy reach no root process ("The
  shape"), and what vmalert posts from the rules it renders reaches
  Alertmanager, as motel's own posts do.
- **T6** (a compromised config repository): can add or remove the line
  and move its socket path, and add or remove rules of motel's fixed
  kinds with their parameters, no more; no expression, query, selector
  or template is configurable. A rule reads only motel's expressions, of
  a configured app (quoted in) or every app, and reaches the audiences
  motel's own alerts about that app reach; its name, the one thing of the
  author's in a label, is held to one grammar and kept off motel's own
  names, so it cannot pose as one of them.
- **The namespace's daemons** (`_victoria-metrics`, Debian's packages):
  Alertmanager holds a listener in the namespace (`127.0.0.1:9093`,
  `motel-am-metrics.socket`), which gives whatever runs there
  Alertmanager's whole API, silences included, as the proxy it replaced
  did. Accepted: only the store and vmalert run there, and a compromise
  of either is a compromise of a root-installed Debian package, outside
  what motel defends. motel's own units give them no more: the store's
  proxy runs as no root ("The shape"), and nothing in the namespace
  holds the motel group, so the paths that group reads (the env files,
  the box's exchange tree) are not one step from them.
- The store holds label values motel chose (app, release, Caddy's
  server and handler names). A leak of it is low-sensitivity by
  construction; `GET /<app>` is app-scoped anyway, so a deployer never
  learns the box's shape from another app's numbers.
- **The box's series** (`GET /_motel/series`): a viewer of the box
  alone reads it, since its sums tell of every app; a viewer of an
  app, a deploy token and the box channel are refused before anything
  is asked. Six fixed queries, the window the only choice, at most
  six per window per 30 s for the process whoever asks. A stolen
  person's token of a viewer of the box reads every app's numbers
  already (`GET /_motel/rules`), so the sums tell it nothing new.

## Viewing

No new listener, no new credential kind, no session, as for
Alertmanager, and no UI: Debian's package is built without vmui, so
`/vmui/` answers `404 page not found`, though the store's index page at
`/` still links it (measured on 1.112.0 in the e2e box, 2026-11-12).
On the box, `curl --unix-socket /run/motel-metrics/vm.sock
http://vm/api/v1/query?...` (docs/monitor.md, "Look at the numbers",
has the queries). root, on a laptop: `mkdir -m 700 -p ~/.motel && ssh
-N -o StreamLocalBindMask=0177 -o StreamLocalBindUnlink=yes -o
ExitOnForwardFailure=yes -L ~/.motel/vm.sock:/run/motel-metrics/vm.sock
root@box` for command-line clients (`curl --unix-socket
~/.motel/vm.sock`), the unix-to-unix forward DESIGN-notify.md's
"Viewing" measured for `am.sock` (not measured for `vm.sock` itself);
or a short-lived `ssh -L 8428:/run/motel-metrics/vm.sock` for a client
that speaks only TCP, such as a laptop's own Grafana, closed after (a
TCP forward is an unauthenticated full-power API for every process on
the laptop, and for a browser page through DNS rebinding; not
measured). A deployer
reads `GET /<app>`'s `metrics`; not the store, not the rules, not
other apps. A person with the viewer role on an app reads its series
("An app's series"): four fixed queries of that app's, never a query
of theirs, over the HTTPS route and its token, no listener of its own. A viewer of the box
reads the box's ("The box's series"): six fixed queries, the same
route's way.

## Footprint

Measured on hotserve-1 (Hetzner arm64, 3.8 GB, Debian 13), the whole
stack under these caps (store `MemoryMax=256M` with the default 60 %
cache share, before `-memory.allowedBytes` was set) from 12:14 to 22:00
UTC on 2026-11-10, 2,600 series: the store 108 to 117 MB RSS
(cgroup 101 to 127 MB, peak 140 MB), vmalert 27 MB, each proxy 7 MB
while active and gone after five idle minutes, the store's disk 4.8 MB.
Alertmanager and motel unchanged. `-memory.allowedBytes=96MiB` holds the
caches under the 154 MB the default allowed, so the cap leaves room for
queries.

A day with that cap and motel pushing, on the same box from 15:00 UTC on
2026-11-11 (25 hourly samples, a cold boot at 15:04; the units of
9228935, before #426, whose changes, the proxies' users and the data
directories' modes, leave the store's memory as it was), 3,415 to 3,512
series:

| | Min | Median | Max |
|---|---|---|---|
| The store's RSS, from an hour after the boot | 174 MB | 186 MB | 191 MB |
| Its caches (`vm_cache_size_bytes`, summed), from the same hour | 101 MiB | 103 MiB | 116 MiB |
| vmalert | 27 MB | 28 MB | 28 MB |
| Alertmanager | 40 MB | 42 MB | 42 MB |
| Each proxy | 7 MB | 7 MB | 7 MB |
| motel | 63 MB | 66 MB | 67 MB |
| `GET /example` with its `metrics`, through the deploy host from the box | 22 ms | 31 ms (p95 34) | 37 ms |

The store reached its level within an hour of each start (107 MB three
minutes after setup restarted it, 174 MB an hour after the boot) and
moved 3 MB in the last twelve hours; its cgroup peaked at 203 MiB, 53 MiB
under `MemoryMax`. That is above the 156 MB it had reached on the default
share 16 hours after its start (2026-11-11 14:00, 3,264 series, before
motel pushed): the cap sizes the caches, which sit a little over it
(three of them at 32 MiB each, 96 MiB of the total), and not the rest of
the process; why the rest grew is not measured. The disk grew from 5.8 to
8.0 MB, 2.2 MB a day. No OOM kill, no restart, no failed unit. The
store's proxy no longer idles out, since motel's push keeps it busy: the
stack beside motel is about 270 MB. The response observer adds at
most 27 series per observed app and release (six classes, the
histogram's 17, four cache results), two releases each: 540 for ten
apps, against the 2,600 to 3,500 measured. The histogram had 14 when
the day above was measured; the three buckets under 5 ms (#434) are
three series more per app and release, about 60 for ten apps, which no
measurement since has taken.

Both days scraped the stack whole: over 2,000 of those series were its
own, which `scrape.yml` now drops ("What the store scrapes"); the store
under the kept list is not yet measured on hotserve-1, whose deploy of
2026-11-13 (a8038b4) came before it and kept 2,090 series of the stack
after its cold boot. The caches'
`vm_cache_size_bytes` is no longer a series the store keeps: a later
measurement reads it from the store's `/metrics`.

**From the series' follow-up (#607, 2026-11-20) the store's cap is
`MemoryMax=384M`**, 128 MiB over the 256M every figure above was
measured under. It is a ceiling, not a reservation: the store holds what
its caches have reached. Measured on the dev VM with motel's rules and
scrapes running and nobody reading, 186 to 194 MiB (the push alone, 66
to 73); an ordinary box's reading (three apps, two people's screens for
an hour) took it to 251 to 257, a ten-app box's one person to 342, and
what kills it at 384 is ten apps read by two people, or every app's
four windows at once ("An app's series"). So a box gives the store up
to 128 MiB more than before, and only once its people read broadly;
the stack beside motel's ~270 MB above can reach ~400 MB at the cap.
`docs/footprint.md` is what building motel costs, not a box's memory,
and does not change. Not measured on hotserve-1.

## Decisions

Each is a choice the fresh-slate draft or DESIGN-notify.md left open,
or a line of theirs the facts overturned:

| Decision | Why |
|---|---|
| One block, `monitor`; the store is its `metrics` line | notify, the numbers and the rules over them are one idea to the person configuring the box; `metrics` is Caddy's own global option, so the store cannot be a block of that name; one global option yields one Caddy app, so the store is a part of the monitor app, not an app of its own. A `metrics_store` block is refused by name, and `moteld metrics` exits 1 with the new spelling: unreleased, so no alias |
| The code is in the notify module | its rules are rendered from notify's receivers and its chain events go through notify's engine (the opening section) |
| No second package (`motel-metrics`); the units ship in the binary | slice one's precedent: the package installs nothing of the stack until root runs setup, so a second `.deb` would hold six unit files and a command |
| vmalert comes from `victoria-metrics` | Debian 13 ships `/usr/bin/vmalert` in it and has no `vmalert` package (`apt-cache search vmalert`, 2026-11-10) |
| The store's setup is `--metrics` on `moteld monitor setup`, after Alertmanager's | vmalert's only outlet is Alertmanager, whose socket in the namespace is handed to the service Alertmanager's setup installs |
| `--metrics` runs Alertmanager's setup only where it has not run to its end | Alertmanager's setup masks and stops a running Alertmanager, which loses the alerts it holds in memory and what waits in a group: the store is added, or its units put back, without that; `moteld monitor setup` puts Alertmanager's back when they need it. Its end is the socket enabled and listening and the service unmasked, not the socket unit's file, which a first run writes before it unmasks (Copilot round 1 on #428). /code-review pass 2 on the monitor block, reversing pass 1's every-time rule |
| `--metrics` restarts Alertmanager once, when its socket in the namespace is not active; it no longer leaves it as it runs | **Reversed on 2026-11-12** ("Alertmanager is left as it runs", with the proxy): Alertmanager takes its sockets only when it starts, and systemd refuses to start a socket whose service runs, so the listener in the namespace needs one restart. One `systemctl restart`, in one transaction, at a first run, an upgrade from the proxy, or an Alertmanager left with no listener there; a re-run with the socket active leaves it. The loss is the restart's, once per box, and setup says so |
| Alertmanager listens in the namespace itself (`motel-am-metrics.socket`), not through `systemd-socket-proxyd` | the proxy was a process of its own that held the motel group, and so needed a view built by hand (a static uid, motel as its primary group against the store's ptrace, `TemporaryFileSystem=/`) to keep that group's reach to one socket; and its socket, which only `multi-user.target` wanted, stayed down after a stop and return of the namespace, so vmalert's posts and the store's scrape of Alertmanager went nowhere, silently (S3 O4 D5 = 60, measured on 01b2fd5 and 09d2ed0). Alertmanager 0.28.1 serves every listener systemd passes; the cost is a restart of Alertmanager at setup's first run and at each restart of the namespace (an accepted row). The spike and a second opinion of 2026-11-12, then this PR's e2e rows |
| A start of the namespace restarts a running Alertmanager (`ExecStartPost=` `try-restart`), not a chain event on `up{job="alertmanager"}` | an Alertmanager that started while the namespace failed holds no listener there until it restarts (S3 O3 D5 = 45, fixed under the single-fault rule). The line ends it correct with no one acting, at the namespace's next start, which motel's push brings (size 2, risk 2: one line; the normal path's namespace start runs it as a no-op, with Alertmanager not running or starting in the same transaction, which e2e metrics 1 and 4d measure). Measured: with the line, 9093 answered 16 s after the fault went; with it cleared, 9093 was still dead 119 s on. A chain event (size 3: a new state in the chain's reads) would tell the operator and leave the fix to them; it would also tell a listener lost some other way, which no fault measured here produces |
| No vmalert `Watchdog` | the merge hazard above; motel watches the chain instead |
| `ChannelFailed` from vmalert is rendered per told channel with motel's labels | the only form in which Alertmanager deduplicates the two sources |
| The store keeps of its own scrapes only what motel reads (`scrape.yml`'s `metric_relabel_configs`), not the stack whole | a series kept later is a line added and breaks nothing; one dropped later loses its history. The kept list is held to motel's queries by a test ("What the store scrapes") |
| `MemoryMax=384M` with `MemorySwapMax=0`, `-memory.allowedBytes=96MiB`, 14 days | the owner's "300 and something" (2026-11-20), against the measured working sets ("An app's series"), with no swap so that the cap means the same on a box with swap, where the store at its limit would page its caches out and slow every read with nothing said: an ordinary box (a few apps, a person or two, the rules running) holds a third of it free; the broadest reading of ten apps is still killed, and told. `-memory.allowedBytes` stays: it moves only tsid and the small block caches, and a lower one moved nothing measured (48 MiB, and tsid and tag-filter flags at 16 MiB, read 262 MiB where 96 MiB read 257) |
| The operator's rules are a grammar of fixed kinds with parameters (`threshold`, `disk_fill`, `post_deploy`), never an expression or a template | the review's finding 17: a rule or template a config author writes could pull any app's series, or the box's, into a notification that reaches an app's deployers (T6); a kind reads only motel's own expression, of the app named or each app for itself, so a config author chooses a bound and a duration, never what is read |
| disk_fill's windows and `for` scale with `within`, below a day as beyond it, the short window and the `for` no shorter than 5 m, and wait for their history | a regression extrapolated a hundred times past its window fires on a step; scaled, a step must be the same share of free space at every horizon ("Operator rules", disk_fill's shape). Not a bound on `within`, which would refuse the horizons a disk is watched over. /code-review pass 4 on operator rules. Below a day the day's 6 h line lagged a fill that began within it, and its 30 m hold was half of an hour's horizon: `within 1h` told no fill of 1 to 4 hours before the disk was full; the 5 m floors because a minute's `for` fired at 1 h on a third of what was free written in five minutes, and a 2 m short window under it never told a fill written every three minutes (a read-only review of af7a124, and /code-review round two on this shape; measured in vmalert-tool) |
| A request metric is over a fixed five minutes, with a floor of 20 by default | long enough for a small app to reach a floor, short enough that a rule fires within its `for` and five minutes; one window keeps the expression motel's. The floor keeps two requests, one of them a 5xx, from being a 50 % share |
| A relaunch of the release serving starts no post-deploy comparison; a relaunch of a release whose instance had stopped is compared with the bound alone and told as a relaunch | the first is no new release; the observer's counters are per release, so the old and new instance share them, and a comparison would need the counters split at the cutover (a new state in the observer) to keep the new instance's answers out of the baseline. A relaunch that regresses is told by the threshold rules (Copilot round 2 on #429). The second (a rollback to the release that had crashed; deploying it again is refused as a version that exists) has no baseline, but the bound still holds, so the warning stays, worded `is over its bound … after its relaunch (its earlier instance had stopped)`, not `regressed … after its deploy`. liveswap marks both on the `cutover` (`Relaunch`), so notify does not infer a relaunch after a stop from the names; a cutover with `Previous` = the release starts no comparison with the mark or without it. The deploy events carry no mark, since the comparison is the mark's one reader. The operator's decision of 2026-11-12; the second's window starts 40 s after the cutover, past the stopped instance's last push (/code-review of the mark) |
| The post-deploy comparison is motel's, not vmalert's, and only tells | vmalert knows neither the cutover nor the release before; #418 and requirement 4: motel never refuses a cutover or rolls back over a number |
| A post-deploy check fails only when the new release is over its bound and worse than the old one (p95: by 1.2 ×; a 5xx share, when the old was over the bound too: by 1.2 × and beyond chance, a z-score of 2) | the user's decision in slice three's planning: an app that was always so is not a deploy's regression; an old release under the floor is no baseline, so the bound alone counts after a first deploy or a quiet one. The 5xx margin refines the planning's `new > old` (/code-review pass 2 on operator rules): with none, an app erring steadily over its bound is told at a deploy whose share is higher by noise alone. The operator confirmed the refinement on 2026-11-12 |
| Per-app request numbers need a handler the operator writes, `observe <app>` | Caddy's request metrics carry server and handler, never the app; a Caddy app cannot add a handler to the HTTP app's routes, and a dynamic upstream sees no response. The app is named on the line, since a cache hit never reaches the upstream |
| The observer sorts before `redir` | the earliest standard directive an order can anchor on; `cache` sorts before `rewrite`, so an observer anchored later would never see a hit (cmd/moteld's order tests) |
| Its counts follow the selected instance's release, else `current`, not `activeSocket` | a request selected after a cutover is the new release's, one selected before it the old's, however long it runs; and a release that crashed owns the errors that follow it (502s while its socket is routed, then 503s with no socket, so `current`), which is what a post-deploy comparison must see |
| Latency is to the headers, of the responses that went to the app or that the cache fetched from it | a streamed body or an upgrade has no response time to speak of; a hit is the cache's, a refusal penaltybox's |
| `metrics` is a summary, not a series; `?range=` is `1h` or `24h` | the smallest object that answers "is my app well", over the two spans a deployer asks about; a fixed set, so a token cannot ask the store for any span |
| `metrics`' queries run at once | ten one after another would not fit the 2 s budget on a slow store (the residual row this replaced) |
| The box's series is a route of its own, `GET /_motel/series`, for a viewer of the box alone, from the store's numbers alone | the owner's choices of 2026-12-03: the box's sums tell of every app, so the box's role; the store already holds every app's memory, CPU and requests, moteld's own process and the disks, so no new reader, unit or scrape; the app's body, windows, steps, cache and budget, so a client draws it with the plot it has. No p95 across apps, and the least free filesystem, not their sum ("The box's series") |

## Triage

Findings are triaged by the triage skill (`.claude/skills/triage/SKILL.md`)
on its general scales. metrics' examples:

| Axis | Examples |
|---|---|
| **Severity 5** | an app or another uid reaching the store's socket; a box or another app's series in a deployer's `metrics`; a listener on the store's port in the host namespace |
| **Severity 4** | the store or vmalert unable to start after setup or a reboot until the console; `GET /<app>` failing or stalling because the store does not answer |
| **Severity 3** | the heartbeat pinging while moteld is down; a rule alert to the wrong audience; a chain event never told |
| **Severity 2** | a duplicate or late rule alert; a number in `metrics` a minute stale |

### Accepted residuals

| Residual | Where | S | O | D | Why accepted |
|---|---|---|---|---|---|
| vmalert's `ChannelFailed` resolves 5 minutes after the last failure and re-sends the resolve for 15; with motel's labels it ends motel's own alert early, and a rise after that is told again | notify/metricsrules.go | 2 | 3 | 3 | 18; direct alerts never send a recovery, so the early end is silent; a second rise is a second failure, told |
| A cache hit after a cutover counts under the new release though the page was the old one's: the new release's 5xx and hit shares carry the old's cached answers until they expire | liveswap/observe.go | 2 | 3 | 3 | 18; latency leaves hits out, and a cache's TTL bounds the mix (30 s in the starter); telling a stored page's release needs a header the cache would store, a change to every app's responses |
| An app's threshold beside an every-app one on the same metric both fire for that app: the app's line adds a rule and cannot loosen or silence the every-app one, so when both hold its channels get two alerts | notify/operatorrules.go | 2 | 5 | 1 | 10; each alert is true and names its own rule; replacement (an app's rule taking the app out of the every-app one's selectors) is a feature for the operator to weigh, an explicit `replaces <rule>` the shape that neither breaks layered severities nor drops coverage silently; not built here (Copilot round 3 on #429) |
| A point that is not a number (NaN, an infinity) in the store's answer to a series query fails the store client's read (`parsePoint`), so the app's series in that window is `"store":"unanswered"` for 30 s, not drawn with a gap there | notify/seriesview.go | 2 | 1 | 1 | 2; the store leaves out a step with no response from a quantile's answer (measured, `TestSeriesViewOverTheStore`), so none is known to come; the read is loud and journalled with the cause (the series read's first self-review) |
| An app whose route has no `observe` has no request numbers, and nothing says so at load | liveswap/observe.go | 2 | 3 | 2 | 12; `metrics` then has no `requests`, which a deployer sees; a load-time check needs the HTTP app's routes, which the liveswap app cannot read. A rule naming such an app is refused by cmd/moteld's gate ("Operator rules") |
| An every-app `request_rate <` alert firing for an app whose `observe` line is taken out resolves at the first push without its `motel_app_observed` (`PUSHED`), a recovery the traffic did not make | notify/metricscollector.go (`collectRequests`), notify/operatorrules.go (`pushedNow`) | 2 | 5 | 3 | 30, accepted under the skill's rule 4: the rule no longer covers the app, and the alert ends rather than firing on numbers nobody measures any more, which it did before #434; telling the two apart needs a rule per app for an absent series (size 3, risk 2). /code-review pass 2 on #434 |
| The upgrade to the buckets under 5 ms (#434): a window that spans it holds the responses before it in the 5 ms bucket alone, so for up to a day `GET /<app>`'s p50 and p95 of a fast app read between 2.5 and 5 ms, and a post_deploy baseline read across the restart is high, so a regression right after the upgrade can read as no worse | liveswap/observe.go (`ResponseBuckets`) | 3 | 4 | 3 | 36, accepted under the skill's rule 4: once per box, at this upgrade, for at most the 24 h range; leaving the earlier samples out needs the store to know when a series' bucket set began (size 3, risk 2). /code-review pass 1 on #434 |
| `requests.per_second` is the window's total over the window's whole length, so in the first window after the observer begins counting an app's responses (`observe` added to its route, a new app) it reads low by the share of the window before; `total` counts the same responses | notify/metricsview.go (`summarizeRequests`) | 2 | 5 | 3 | 30, accepted under the skill's rule 4: the covered span needs the series' first sample (an eighth query, `tfirst_over_time`; size 3, risk 2), and that sample holds every count since motel began counting, an unknown span (hours, when the store is set up on a running box), so a rate over the covered span reads high where this one reads low. It ends correct once the series is a window old, and a deploy starts no new span: every release in the window is summed. /code-review pass 1 on slice three. The operator accepted it on 2026-11-12 |
| A miss Souin coalesced onto another request's upstream call counts under the release current when it began, not the one the call went to: across a cutover, the waiters of a call in flight at that instant can be counted under the other release | liveswap/observe.go (`markUpstream`) | 2 | 5 | 3 | 30, accepted under the skill's rule 4: only the first request's selection is made, inside Souin's singleflight, and the waiters learn nothing of it but the shared response; carrying it to them needs a change to Souin (size 3, risk 3). It is bounded to the misses on one URL waiting at the cutover instant, the same mix the cached-page row above accepts, and their latency is counted. /code-review pass 2 on slice three. The operator accepted it on 2026-11-12 |
| With no cache in front, an app's own `Cache-Status` is read as a cache's verdict: its own hits are counted in `cache_hit_share` and left out of the latency, so an app that marks every response a hit leaves its own latency out of its numbers | liveswap/observe.go (`parseCacheStatus`) | 2 | 5 | 3 | 30, accepted under the skill's rule 4: telling Souin's entry from an app's needs Souin's `cache_name` (the observer would read the cache app's configuration, a dependency liveswap does not have) or the request's path through the cache, which a stale hit's background revalidation shares (it runs on a clone of the request, vars and all); size 3, risk 2. The app's own cache is a cache that spoke, and an app moves only its own numbers (T1); the post-deploy comparison reads latency through it too, for both releases alike. /code-review pass 2 on slice three. The operator accepted it on 2026-11-12 |
| A crash (a panic, a SIGKILL, the OOM killer) ends motel with the counts since the last tick never pushed: up to a push of every app's, so for the five minutes the restart sits in the window `request_rate` reads low by the gap's share of the span its samples cover (`SPAN`): the time from the last tick to the new process's first push, up to about a tenth throughout, where a clean stop reads within 0.25 % (#463). The `min_requests` floors' counts fall alike, and `GET /<app>`'s `per_second` by the loss's share of its hour or day, and a `<` within that share under the traffic can fire and recover, as one did after a clean restart on the hotserve-1 deploy of ecb829a before the push at stop. A clean stop whose push the store does not take within its 2 s loses them alike | notify/metricspush.go (`release`, `finalPush`) | 2 | 4 | 3 | 24, accepted under the skill's rule 4: the counts die with the process, and keeping them across a crash is state written at every request (size 3, risk 3); it ends correct once the window has passed the restart, and the crash is in the journal beside the alert. The store not answering at a clean stop is a second fault (2 × 2 × 3 = 12), told by its own warning line. The deploy's finding |
| The requests the HTTP server finishes after the monitor app's Stop are never pushed: Caddy stops a config's apps in map order, so at half the stops the push at stop comes before the HTTP app's, and what is in flight then, and what comes in the milliseconds before its listeners close, is lost | notify/metricspush.go (`release`) | 2 | 5 | 3 | 30, accepted under the skill's rule 4: a push after every app has stopped is a Cleanup, whose order beside liveswap's Caddy does not fix (size 3, risk 3); the loss is a few requests at most, a reading low by their share of the window's count (one request of 1.877 a second is 0.2 %) |
| The push at stop's 2 s bounds its import alone: a statfs that hangs (a network mount among the disk paths) holds the loop's last gather, which release waits for, or the push's own, up to `diskStatWait` (2 s) once, so with a store that does not answer too the stop spends about 4 s of the unit's 5 s before the rest of it (the engine's and the comparator's release) | notify/metricspush.go (`finalPushTimeout`) | 2 | 2 | 1 | 4; two faults, and past 5 s systemd's SIGKILL is in the journal, naming the timeout; what it cuts short holds nothing a restart needs. A budget over the gather too is a goroutine and a timer around a call with no context (size 2, risk 2). /code-review pass 1 on the push at stop |
| A fresh counter is read through `increase`, which drops a first push that is large beside the next (a burst, then a lull), in two cases the store cannot tell from a gap or from a lifetime: one that comes with the push's first sample after the store's start or after a gap in the pushes of over two minutes (a new release deployed in the gap, a class's first response in it: the series' first sample is the push's), and under a release name the store saw within the day whose fresh count is above the last it had (a rollback past the two releases the observer keeps). The window under-reads that push for its length: five minutes for a rule, an hour or a day for `GET /<app>` | notify/operatorrules.go (`counterIncrease`), notify/metricsview.go | 2 | 5 | 3 | 30, accepted under the skill's rule 4: both read the same as a series that holds counts from before the window, which `increase_pure` would count whole; telling them apart needs the series' age from motel (a label or a series per process and release on every request series: size 3, risk 3). An under-read of one push, against a lifetime read in its place. /code-review pass 4 on operator rules; the gap case pass 5's, the push term narrowed from a day to two minutes; narrowed 2026-11-12 from the first five minutes after the push first came, or came back, to the series that came with that push, so that a series born after it counts from zero on a store younger than the window (`GET /<app>`'s Owed row) |
| A gap in every push over 75 s (moteld down, or the store refusing every push) takes every app out of the request thresholds, the shares and quantiles too: one pending starts again after it, one firing resolves (a recovery the traffic did not make) and, still over its bound, fires again after its `for` once the pushes are back | notify/operatorrules.go (`pushedNow`) | 2 | 3 | 3 | 18; it ends correct once the pushes are back (rule 2), and the cause is told by motel's heartbeat with motel down, by `metrics_store_read_only` for a read-only store, by `metrics_store_down` once the pushes have failed for five minutes (a gap of 75 s to five minutes otherwise told by nothing but the resolve); read through the gap, every app's readings fell a push's worth a push instead, and each `<` fired falsely for every app, while a share or a quantile was read over the part of the window left, whose summary says five minutes, and one guard holds for every request kind (/code-review of the guard, for the shares and quantiles) (the unscored note on #434's Owed row, 18 and fixed here as a cheap fix: the guard's push window, size 1, risk 1). Holding a firing alert through a gap is vmalert's `keep_firing_for`, a field per rule whose length no gap bounds. Scored with the guard (#434's Owed row) |
| A gap in every push over 75 s takes every app out of `memory_share`, `cpu_cores` and `app_memory_high` too (`MEM`, `UNIT_CPU`): one firing resolves, a recovery the app did not make, and, still over its bound, fires again after its `for` (10 m for `app_memory_high`) once the pushes are back. Before, a bare selector and `rate` read the last push for five minutes, so they resolved at about five minutes of the gap instead | notify/operatorrules.go (`memoryShare`, `unitCPU`) | 2 | 3 | 3 | 18; it ends correct once the pushes are back (rule 2), and the cause is told as in the row above: motel's heartbeat, `metrics_store_read_only`, `metrics_store_down`. The 75 s is what stops a stopped or replaced unit being read for five minutes (the row below); a longer window for the gap alone cannot tell the two apart. The review of af7a124 scored the five-minute version 3 × 3 × 3 = 27, accepted under rule 4 |
| An app that stops is still read for up to 75 s after its last push, two of vmalert's minutely evaluations at most: a firing `memory_share`, `cpu_cores` or `app_memory_high` resolves that much late in the query's time (by the clock, with vmalert's 65 s offset and the evaluation that then finds it gone, up to about three and a half minutes after the stop: docs/monitor.md, "Your own alerts"), and one pending with a `for` of a minute can fire in them on the last push. A cap a deploy drops (`memory_max` taken out) divides the new unit's working set for those 75 s alike. For 30 s after a cutover `cpu_cores` reads the old unit's last rate, until the new one has a second push, and past the 75 s when that push is lost: the 75 s bound is the app's, not the unit's (`unitCPU`) | notify/operatorrules.go (`memoryShare`, `unitCPU`) | 2 | 5 | 3 | 30, accepted under the skill's rule 4: the alert is about numbers that held up to the stop, and was five minutes late before this change (S2 O4 D3, 24, and the CPU over-read at every cutover, 30). Reading the latest push alone, or `motel_app_up == 1`, ends it at the next push, but a motel restart's first push can come before liveswap has reattached the unit, and would resolve a firing alert at a common fault (2 × 4 × 3 = 24, rule 2); telling a stop from a reattach needs the latest push's `motel_app_release_info` (absent before the reattach) beside `motel_app_up`, a term on each rule (size 2, risk 2). The review of af7a124. The operator accepted it on 2026-11-14 |
| Before liveswap has reattached an app's release after a moteld restart (milliseconds, or its recovery's backoff while the manager does not answer), motel's pushes carry no series of that release: the app stays in `PUSHED` (`motel_app_observed`), so its request thresholds read the old process's series, falling a push's worth a push, and `GET /<app>` misses the responses counted meanwhile under no release | liveswap/appmetrics.go (`sample`), notify/metricscollector.go (`collectRequests`) | 2 | 2 | 3 | 12; it needs the restart and a recovery slow past a push or two, and the fall reaches a `for` of a minute only past about 90 s; counting under the release state.json names from the config's start, before the reattach, is a change to liveswap's recovery (size 3, risk 2). /code-review pass 2 on the guard |
| A moteld restart whose reattach of an app's unit comes over 75 s after the old process's last push (liveswap's recovery backing off while the manager does not answer): the pushes meanwhile carry `motel_app_up` 0 and no memory or CPU for an app that runs, so its `memory_share`, `cpu_cores` and `app_memory_high` drop out, and one firing resolves and fires again after its `for` once the unit is back | notify/operatorrules.go (`memoryShare`, `unitCPU`), liveswap/app.go (`recover`) | 2 | 2 | 3 | 12; it needs the restart and a manager that does not answer for about a minute, whose recovery error is in the journal; an ordinary restart's first push before the reattach is inside the 75 s. Counting the unit as running from state.json before the reattach is the change to liveswap's recovery the row above weighs (size 3, risk 2). /code-review pass 1 on the unit series |
| An app whose units each die before their second push (a crash loop faster than 30 s, each restart a new unit) has no CPU rate: `cpu_cores` and `GET /<app>`'s CPU read nothing for it, whatever the restarts burn | notify/operatorrules.go (`unitCPU`) | 2 | 3 | 1 | 6; `rate` needs two samples of a series, so summed over every unit it read nothing too before this change (measured: a unit's first push alone adds no rate); the loop is told by the watchdog's own alerts (`watchdog_throttled`). /code-review pass 1 on the unit series |
| A moteld restart (or a crash) inside a post-deploy window loses the comparison: nothing compares that deploy again, and a regression is told only by a threshold rule | notify/postdeploy.go | 2 | 2 | 3 | 12; the comparison is in memory, and keeping it across a restart is state on disk for a notification (size 2, risk 2); a restart rarely falls in the half hour after a deploy, and the numbers stay in `GET /<app>` |
| A relaunch after a stop is compared from 40 s after its cutover (`relaunchSkip`): the relaunched instance's answers before then are in none of its checks, so a regression over by then is not told by the comparison | notify/postdeploy.go (`newWindow`) | 2 | 5 | 3 | 30, accepted under the skill's rule 4: those answers come in the first push after the cutover with the stopped instance's last ones, under the release's one set of counters, and only counters split at the cutover (a new state in the observer, size 3, risk 3) tell the two apart; read from the cutover, a crash loop's last 503s were the relaunch's in every check. The threshold rules and `GET /<app>` count them. /code-review of the relaunch mark; the operator accepted it on 2026-11-12 |
| A relaunch after a stop whose first push after the cutover the store did not take within 40 s of the cutover (an import that failed, or a push gathered late behind a slow chain check) reads the stopped instance's last push as its own: a crash loop's last 503s in every check | notify/postdeploy.go (`relaunchSkip`) | 2 | 2 | 3 | 12; it needs the release's instance to have failed before (the crash loop) and the store to fail that one import; starting the window at the pusher's first import taken after the cutover is a state shared between the pusher and the comparator (size 3, risk 2). /code-review of the relaunch mark |
| A post-deploy check needs a push of motel's in exactly the minute before its time (`checkFresh`): with one push lost, a check whose time falls after the minute from the push before it, by as much as the push after it was stamped slower than that one, has none and is missed: skipped, so a warning comes a check later (or, with `failures` equal to the window's minutes, not at all), or, the window's last, the comparison ends unfinished | notify/postdeploy.go (`checkFresh`) | 2 | 2 | 3 | 12; it needs a push lost and the next one stamped slower, over the socket's milliseconds unless the store is slow too; a wider window lets two checks count one push, the failure this guards against (size 1, risk 2). /code-review pass 1 of the push ask |
| Where the old release's window ends (the first push the store took more than 10 s after the cutover, `firstPushAfter`) is asked once a comparison and kept: a first push the store made searchable only after that ask (a late ingestion) leaves a later push as the end, and the window reads one push more of the old instance's drain, the requests its stop cut among them (the Owed row on the stop's 502s) | notify/postdeploy.go (`oldEnd`) | 3 | 2 | 3 | 18; it needs a late ingestion of that very push and a stop that cut requests within the push after it. Asking at every check would cost a query a check on every comparison over a bound, which the change was held to one a comparison, and a new branch for an end that moves (size 2, risk 2). /code-review pass 2 of the old window's end |
| The ask for motel's push is one more query inside a check's 10 s budget, so a slow store times out a check sooner: asked again, and past the grace the comparison ends unfinished on the deadline | notify/postdeploy.go (`checkRelease`) | 2 | 3 | 1 | 6; the warning names the error, and the ask is the cheapest of a check's queries (one series, a minute); folding it into the release's queries changes every one of them (size 2, risk 2). /code-review pass 1 of the push ask |
| A comparison held because the store takes no push (down, or read-only) or does not answer says so only in a debug line until 10 minutes past its window's end, its warning | notify/postdeploy.go (`check`) | 2 | 3 | 1 | 6; the store's state is told meanwhile by `metrics_store_down` (five minutes of failed pushes) or `metrics_store_read_only`, and the comparison is held, not ended as held; a warning at each held check would repeat each 10 s. /code-review pass 1 of the push ask |
| vmalert's rules have no flapping guard: a condition that flaps around its threshold fires and resolves at each crossing | notify/metricsrules.go | 2 | 3 | 3 | 18; every rule has a `for:` of 2 to 30 minutes, which bounds a flap to one pair per `for:` |
| `GET /<app>`'s p50 and p95 each run the guarded histogram expression over every bucket, the view's heaviest, where `histogram_quantiles("phi", 0.5, 0.95, …)` would run it once | notify/metricsview.go (`requestQueries`) | 2 | 2 | 1 | 4; on a store of two days of ten apps at the push's 30 s (401 series, 2.3 million samples), one p95 took 1.6 ms at the day and 2.0 ms at the hour, both quantiles in one 1.3 ms and 1.8 ms (2026-11-12, uncached), against the 2 s budget; a view over it answers `the metrics store did not answer`. One query is a `phi` label to read (size 2, risk 2). /code-review of the view's guard |
| `GET /<app>?range=24h` reads two days through the guard (`[1d] offset 1d` for the series' earlier sample) and three more rollups a series | notify/operatorrules.go (`guardedIncrease`), notify/metricsview.go | 2 | 2 | 1 | 4; on the same store, the day's request query took 1.4 ms against 0.4 ms for `increase_pure` alone, the p95 1.6 ms against 0.7 ms, against the 2 s budget, and a view over it says so; a lookback sized to the window, or no guard when the push is older than the window, is a second expression to prove against the store (size 2, risk 2). /code-review of the view's guard |
| An app started again after minutes down has no point of its old unit among `avg_5m`'s, so for its first two or three minutes `avg_5m` is the mean of its new unit's points alone, each a 2 m rate of a unit up to that old (a boot's burst), said as the last five minutes | notify/metricsview.go (`ask`) | 2 | 4 | 3 | 24, **accepted under rule 4, pending the owner**: counting a minute with no point as zero would read the downtime as idle, but would under-read a running app whose pushes failed for that minute, one wrong number for another (size 1, risk 2); the hour read it so before #577 as well, and the state line beside it says the app was relaunched. Self-review of #577's second review round |
| A newly started app read with `?range=24h` has `memory_bytes.now` from its first push but no `cpu_cores` at all, `avg_5m` with it, until a 5-minute step of the day's CPU range falls after its second push (up to about 5 minutes): `CPUSummary.Avg` is not optional on the wire, so the object needs a point of the window | notify/metricsview.go (`ask`), liveswap/wire/metrics.go (`CPUSummary`) | 2 | 5 | 3 | 30, **accepted, over the bar, pending the owner** (rule 4): it ends correct within a step, `now` beside it says the app runs, and the hour has the CPU within a minute; closing it makes `avg` optional, a shape change for every reader of the object (size 2, risk 2). Review of #577 |
| `at` in `GET /<app>` is the range's newest step, not a sample's time: the store carries a sample forward onto the step grid, so `at` can name a step up to about one step later than the sample under it, a stopped app's among them. `now` and `memory_max_bytes` are no longer judged by it (instant queries of the last push, #577); `avg_5m` is judged by the five minutes' own newest point, within two steps of now, so a stopped app still shows it for up to about 3 m 15 s after its last push (`UNIT_CPU`'s 75 s, and two 60 s steps), where `now` goes after 75 s | notify/metricsview.go (`ask`) | 2 | 3 | 3 | 18; the status beside it says whether the app runs; the source timestamps need a `timestamp()` query per series, and `avg_5m` an instant of the running unit beside it as a gate, which the review of #577 found let a restarted app read its old unit alone (size 2, risk 2). Copilot round 2 on #423; narrowed by #577 |
| vmalert's `ChannelFailed` has no baseline: the store's `increase()` counts a series' first sample from zero (measured on 1.112.0: first seen at 3 gives 3, and again after a 17-minute gap), so a failure Alertmanager counted before `moteld monitor setup --metrics`, or before a store outage of over ten minutes, is told once as new, for five minutes | notify/metricsrules.go | 2 | 2 | 3 | 12; one late warning to the operator's other channels about a channel that did fail; motel's own source keeps its baseline unless Alertmanager loaded after moteld started (then its first read counts from 0 too, `loadSince`). A gate on the counter's age changes the expression every channel's rule shares (risk 2) and wants a run against the store to prove. /code-review pass 3 on #423 |
| vmalert's `ChannelFailed` reads a config load's stamp against its own clock (`time() - max(alertmanager_config_last_reload_success_timestamp_seconds) < 300`): a clock stepped back by D after a load keeps a failure counted since it firing for D and five minutes, not five; one stepped forward by over five minutes just after a load leaves the count that came back to its value before the load unseen by the store, as before this rule read the stamp | notify/metricsrules.go (`channelFailedRules`) | 2 | 2 | 3 | 12; a clock step and a failure across a load: a real failure told too long, or the second source missing what motel's own reads (its stamp is compared by change, `newLoad`, with no clock). `changes()` over the stamp needs no clock but misses a load whose earlier sample is out of the window (a store outage), and was measured the same otherwise (size 1, risk 2). /code-review pass 2 of the config-load rows' PR |
| A failed re-run's put-back starts `motel-vm.socket` (and `motel-am.socket`) whether or not it was active when setup began: one an operator had stopped to keep the store stopped is started, and a re-run after a first run that failed past the drop-in starts the socket of a stack that never ran | notify/setup.go (`putBackOnFailure`) | 2 | 2 | 3 | 12; a setup that succeeds enables and starts the same socket, which is what the operator ran it for; with the drop-in in place the store it can start is confined to the namespace. /code-review pass 2 on #425 |
| A first run of either setup that fails after its own `unmask` (`disable`, `enable --now`, a `restart`, the moteld reload) is left unmasked and maybe partly started, not masked | notify/setup.go, notify/metricssetup.go | 2 | 3 | 1 | 6; every unit and drop-in is written before the unmask, so what can run is motel's confined shape (Alertmanager on its socket with no cluster port, the store in its namespace); setup ends on its error naming the step, and the next run is a re-run, with the put-back. A remask there (size 2, risk 2) would mask a service whose socket may be enabled already, so a connection fails the socket: the state the put-back exists to undo. Copilot round 3 on #425 |
| A store that turns read-only while `metrics_store_down` or `metrics_rules_down` already fires leaves that warning firing beside the critical until the store is writable (the read-only path holds back new ones, and does not clear old ones) | notify/metricspush.go (`checkReadOnly`) | 2 | 2 | 3 | 12; the warning was true when raised and the critical beside it names the cause; clearing them there is two more branches in the path every read takes. Copilot on #425 |
| A reload that moves the `metrics` line to another socket starts the counts afresh (`setLive`) but keeps what already fires, `metrics_store_read_only` among them, until the new store answers: a read-only alert raised for the old store stays told while the new one does not answer | notify/metricspush.go (`setLive`) | 2 | 2 | 1 | 4; it needs the old store read-only and the new one not answering; the first answer of the new store clears it, and the new store's own silence fires `metrics_store_down`, which names the push failing, once `readOnlyStale` asks have gone unanswered (`heldReadOnly`, as for any read-only store that stops answering). Clearing it at the move would resolve it on no evidence. Copilot round 2 on #425 |
| A reload that fails at an app's Start after the monitor app's: the candidate's rules are in `rules.yml` until the fallback writes the serving config's back (`pusher.release`, `applyRules`), and the gap lasts until the failing Start gives up (up to tens of seconds: liveswap's probe of a user manager that does not answer, `probeTimeout` and `dialTimeout`, 10 s each, and the sandbox's re-measure), so a vmalert check (`-configCheckInterval=5s`) inside it runs them. A rule the candidate drops or changes (vmalert keys a rule by its definition) loses its alert: vmalert stops sending it, Alertmanager ends it with a `[RESOLVED]` while the condition holds when its `for` outlasts the life vmalert last gave it, and it fires again after its `for` once the rules are back | notify/metrics.go (`MetricsStore.start`, `applyRules`) | 3 | 2 | 3 | 18; a failed reload whose candidate drops or changes a rule that fires; writing the rules at the old config's Stop, as notify's engine settles (DESIGN-notify.md, "Reloads"), is a branch in `pusher.release` and a write held back at `start` (size 2, risk 2). /code-review of the failed-reload fix |
| A reload that fails at an app's Start after the monitor app's, the gap lasting until that Start gives up (up to tens of seconds, as in the row above), so that a comparator tick (every 10 s) falls in it: a post-deploy comparison in flight for an app the candidate has no `post_deploy` rule for is dropped (`tick`: no rule in the config serving; its Info line says `the config it now follows has no post_deploy rule`) and the fallback does not bring it back, so that deploy is not compared again and a regression is told only by a threshold rule | notify/postdeploy.go (`comparator.tick`) | 2 | 1 | 3 | 6; scored as the restart row above, which loses a comparison the same way; it needs a failed reload, a candidate that drops the rule and a deploy inside its window; keeping the run until the candidate serves is a branch in `tick` and a prune at the old config's Stop (size 2, risk 2). /code-review of the failed-reload fix |
| A reload that fails at an app's Start after the monitor app's, whose candidate moves the `metrics` line to another socket while the old store is down or read-only: a push (every 30 s) or a check (every minute) against the candidate's store in the gap, which lasts until the failing Start gives up (up to tens of seconds), clears `metrics_store_down` or `metrics_store_read_only` (a check clears `metrics_rules_down` too), and after the fallback (`setLive` starts the counts afresh) the old store's failure fires again, `metrics_store_down` only after `storeDownAfter`: a recovery told while the condition holds, then a second `[FIRING]` | notify/metricspush.go (`setLive`, `pushOnce`, `checkReadOnly`) | 3 | 2 | 3 | 18; two faults (the old store failing, a reload failing at an app's Start); keeping the pusher on the old store until the candidate serves is the engine's split again, in the pusher (size 2, risk 2). /code-review of the failed-reload fix |
| `moteld monitor setup --metrics` on a box where Alertmanager is not set up yet reloads moteld twice, Alertmanager's setup's first, before the store is installed: a `metrics` line that this reload loads for the first time (written, never reloaded) starts the push's failure count then, so an install of the store slower than five minutes fires `metrics_store_down`, and the journal has a `not set up` and a `push failed` line, until the first push after the store's setup clears it | notify/cmd.go (`runSetup`) | 2 | 2 | 1 | 4; it needs Alertmanager not set up, the line unloaded before setup and a slow install; the alert names its cause and clears itself, and the two setups run as two commands had the same order; skipping Alertmanager's reload under `--metrics` is a flag through its setup (size 2, risk 2). /code-review pass 1 on the monitor block |
| A rule refused at Provision (an `app` the liveswap block does not configure, `memory_share` of an uncapped app, rules in a block with no channel, a rule naming an app with no liveswap block) names the rule, not its Caddyfile file and line: Provision reads the adapted JSON, which carries no position | notify/metrics.go (`provision`) | 2 | 5 | 1 | 10; the rule's name is unique in the block, so the refusal points at one line, and notify's own Provision refusals (an `operator` or `bind` naming no channel) name keys, not lines, alike; a position in each rule's JSON, set by the adapter alone, is a field every config carries (size 3, risk 2), and moving the no-channel check into the parse fixes one refusal of four (size 2). Copilot round 3 on #429 |
| e2e metrics 4 reads vmalert's send counters, `vmalert_alerts_sent_total` and `vmalert_alerts_send_errors_total`, which are per notifier and so every group's, not the ChannelFailed group's: a send error of another group's alert (an operator rule firing in the wait) fails the check, and another group's send raises the sent count | e2e/metrics/run.sh | 2 | 2 | 1 | 4; it needs another alert firing and Alertmanager refusing its post, which is a failure of the outlet the check exists to catch, and the fail line names the counters; vmalert 1.112.0 has no per-group send counter. The group's own evaluation count is the gate, and the sent count only corroborates. /code-review passes 1 and 2 on #430 |
| e2e metrics 4 no longer sees vmalert's post inside Alertmanager: it proves a send vmalert counted as accepted and one alert held, so a notifier pointed at another Alertmanager that answers 2xx would pass it | e2e/metrics/run.sh | 3 | 1 | 1 | 3; metrics 10 fails on it, naming it: it reads `errors_high`, which vmalert alone posts, in Alertmanager with vmalert's `generatorURL`. The outlet is `motel-am-metrics.socket`, handed to the Alertmanager that holds `/run/motel-notify/am.sock` (metrics 4d sees both in its one process), pinned by `TestMetricsUnitsAreTheMeasuredOnes`, and the store's scrape of Alertmanager (metrics 4's `up{job="alertmanager"}`) reaches the same listener; reading the post in Alertmanager without the phase race needs motel's post held off or both phases timed (size 3, risk 2). The merged alert's latest poster is still printed. /code-review pass 2 on #430; rescored from 15 by the review of the rebased tree |
| e2e metrics 4 takes vmalert's counters from one scrape, which is not one instant: vmalert writes the send-error counter earlier in the page than the group's evaluation count, so a second evaluation whose send fails between the two lines is counted with its error unseen, and a refused post passes | e2e/metrics/run.sh | 3 | 1 | 5 | 15; it needs Alertmanager refusing vmalert's post, the first evaluation's send having succeeded, and the failure landing in the microseconds between two lines of one page; one more scrape after the gate closes it (size 1, risk 2). /code-review of the rebased tree on #430 |
| The e2e suites assume a wall clock that does not step back: a step back while the store runs stamps its last scrape after a floor taken later (`stamp()`, metrics 4b's and 4d's four waits for a fresh sample), so a stale sample passes as fresh, a false red that blames Alertmanager or, with a real regression at that moment, a false pass; the same step breaks every whole-second `journalctl --since` floor and `date +%s` wait loop in both suites | e2e/metrics/run.sh, e2e/notify/run.sh | 2 | 3 | 3 | 18 (size 2, risk 2). A clock step is occurrence 3, so rule 2 would make it owed if it applies to a test's environment; the skill has no clause for one, and a backward step of over a second on a CI runner is unlikely. Accepted by the owner's decision of 2026-11-14. The clock-free fix: gate the waits on the running store's own per-process view of the target (for example `/api/v1/targets`), not verified on 1.112.0. Review of the 4d floor fix |
| A restart of the namespace restarts Alertmanager (its socket there is `PartOf=` it, and the socket the namespace's): what it holds in memory goes, a one-shot waiting in a group among it | notify/units/metrics/20-motel-metrics.conf | 3 | 2 | 5 | 30, accepted under the skill's rule 4: inherent to the design, since Alertmanager takes a socket only when it starts and a new namespace is a new socket; keeping it running needs the proxy back, whose own socket was the bug this replaced. The namespace is restarted by hand, never by setup or a push; the journal has the restart, and motel posts each firing state again within a minute. The second opinion on the namespace socket, 2026-11-12 |
| `moteld monitor setup` (Alertmanager's) re-run masks Alertmanager while `motel-am-metrics.socket` listens: a connection there during the mask could fail that socket, and neither the setup's end nor its put-back starts it | notify/setup.go | 2 | 3 | 3 | 18; measured not to happen (the re-run with 9093 knocked every 50 ms throughout left the socket `success` and answering), and were it to, Alertmanager's next start through `am.sock` (motel reads its counters every minute) starts the socket again (`Wants=`); starting it from Alertmanager's setup is a branch on the store's units in a setup that knows nothing of them (size 2, risk 2). /code-review pass 1 on #435 |
| `--metrics` now restarts a running Alertmanager once: one that runs on a config it could not load again (a render it refused at its reload, a storage path gone unwritable) does not come back, and notify is down until the console | notify/metricssetup.go (`amListenInNamespace`) | 4 | 2 | 1 | 8; two faults, an Alertmanager whose next start would fail and a setup run meanwhile; setup ends on the restart's error with systemd's words, and Alertmanager's own journal names the cause. Checking its config first (`amtool check-config`) is a probe of a state motel's own renders already hold to (size 2, risk 2). /code-review pass 1 on #435 |
| A failed re-run whose own restart of Alertmanager failed restarts it once more in the put-back, and says the failure twice | notify/metricssetup.go (`then`) | 2 | 2 | 1 | 4; the second try is a retry of the step that failed, and setup ends on the error either way; remembering that the restart ran is a state carried into the put-back (size 2). /code-review pass 1 on #435 |
| A re-run over the proxy shape that fails after the new units are written but before the proxy is retired (a full disk at the state directory) leaves both shapes on disk: the put-back's reload gives Alertmanager the drop-in, whose socket then fails at its next start (the proxy holds 9093), and the proxy carries vmalert's posts as before | notify/metricssetup.go | 2 | 3 | 1 | 6; setup ends on the error, and its next run finishes the upgrade; vmalert keeps its outlet throughout. Retiring the proxy before the writes instead leaves no outlet after the same failure. /code-review pass 1 on #435 |
| A re-run over the proxy shape whose `daemon-reload` is refused after the proxy is retired (systemd refuses one with `/run` nearly full, or past `ReloadLimitBurst=`) leaves the manager on the units it had: the put-back's own reload is refused too, and its restart of Alertmanager takes the definition without `20-motel-metrics.conf`, so at worst Alertmanager comes back on `motel-am.socket` alone and vmalert's posts to 9093 have nowhere to go until the next run | notify/metricssetup.go | 4 | 3 | 1 | 12; setup ends on the reload's error, and the put-back says it failed too, naming `systemctl daemon-reload`: "put back" is said only when the put-back's reload got through, and then the new units are loaded and its restart gives Alertmanager its socket in the namespace. The next run once reloads work finishes the upgrade. Not measured: the fault persists, so the put-back's message is the same whatever systemd starts from memory (vmalert's put-back start on its old definition may bring the proxy's socket back). The reload before the retirement keeps the proxy through the same failure (size 1, risk 2: the upgrade's order changes under its test). Copilot round 2 on #435 |
| A re-run rewrites `motel-am-metrics.socket` but, with it active, restarts neither it nor Alertmanager: a socket whose `ListenStream=` or namespace a later binary changed keeps the old listener until the namespace restarts or the box reboots, while setup says Alertmanager was left as it runs | notify/metricssetup.go (`amListenInNamespace`) | 2 | 2 | 3 | 12; no binary has changed it, and `motel-vm.socket` and the namespace unit are alike (a re-run leaves them running too: the Owed row's `ExecStartPre`); a restart of the socket when its file changed is a comparison and a new step, to measure (size 2, risk 2). /code-review pass 2 on #435 |
| `metrics_store_disk_fill` reads `vm_free_disk_space_bytes` with no `job` matcher, and `TestScrapeKeepsWhatMotelReads` gives a read with no job to the job its prefix names (`vm_` to `victoria-metrics`): a second source of a `vm_*` series would join the rule's `min` and pass the test | notify/metricsrules.go, notify/metricssetup_test.go (`readJob`) | 2 | 2 | 3 | 12; the store's one other writer is motel's push (`job="moteld"`, `motel_*` names) and vmalert's remote write (`ALERTS*`), so it takes a change that adds a source and a series of that name. `{job="victoria-metrics"}` on the rule changes an expression the vmalert-tool tests pin (size 1, risk 2). /code-review pass 1 on the keep list |
| `metrics_store_disk_fill` cannot fire for the first 5 h after the store's setup or a wipe of its data: its history term ("Rules") wants a sample older than 5 h, so a store disk filling fast then is told by `disk_low` alone, at 80 and 90 % | notify/metricsrules.go | 2 | 5 | 1 | 10; without the term a write of 1 GB at 20 GB free on a store half an hour old fired (S2 O5 D3 = 30, fixed). `disk_low` measures motel's state directory, on the same filesystem as `/var/lib/victoria-metrics` unless the operator mounted one there, and names it; a store's first hours hold little. Ticket B of the af7a124 review |
| Under a `within` of 2h24m disk_fill's short window is 5 m, ten pushes: a gap of 4 m 30 s or more in the pushes while it fires (moteld down for minutes, the store refusing them) leaves the window under two samples, so the alert resolves and fires again 5 m (its hold) after they resume (vmalert-tool; 4 m rides out) | notify/operatorrules.go (`diskFillShape`) | 2 | 3 | 3 | 18; a restart pushes at start and at stop, so its gap is under a minute. A longer floor rides out more but lets shorter writes fire, as 5 m did against 2 m (30 % over ten minutes at 1h). The request rules drop every app after 75 s without a push the same way (docs/monitor.md). Ticket B of the af7a124 review |
| `TestScrapeKeepsWhatMotelReads`'s scan refuses a selector with a single-quoted matcher (`x{job='moteld'}`), which MetricsQL accepts: the test fails on a valid query of motel's until it is written with double quotes | notify/metricssetup_test.go (`storeReads`) | 2 | 5 | 1 | 10; red and named (`matcher "job='moteld'"`), never a false pass, and every query motel writes uses Go's `%q` or literal double quotes; single quotes in the matchers' split and unquote are a second quoting path to test (size 2, risk 1). /code-review pass 2 on the keep list |
| While the store is read-only, `moteld monitor rules` lists `metrics_store_down`'s failing time past its 5 m with nothing firing: the read-only hold keeps the alert back | notify/ruleslist.go | 2 | 3 | 3 | 18; `metrics_store_read_only`, critical, fires and names the cause beside it, and a reading that changes meaning under the hold would be a second state to explain |
| While the store is read-only, each minute's read-only answer resets the rules count to 0 and stamps it, so `metrics_rules_down` lists 0 reads, just read, while an alert raised before the hold still fires | notify/metricspush.go (`checkReadOnly`) | 2 | 3 | 3 | 18; the read-only alert, critical, names the cause, and the firing one is the accepted residual above it |
| With no `metrics` line, a `rules.yml` that holds another moteld version's render of no rule (setup keeps a file that is there, and a moteld not run as the state directory's owner retires nothing: `NotOwner`) is listed as `differs`, its line saying vmalert may evaluate rules not listed | notify/ruleslist.go (`rulesFile`) | 2 | 2 | 3 | 12; it needs a version whose render of no rule differs, and the gate's retire at that version's start not run (moteld not its owner) or failed (its own journal line); the line says "may", and moteld.service's start at the upgrade retires the file. Reading the groups for a rule rather than comparing bytes is a YAML parse of the file (size 2, risk 2). /code-review pass 1 on the listing's `rules_file` |
| The listing's `differs` line sends the operator to the journal, which has no line for a `rules.yml` changed outside motel (by root's hand, a package) or for the other version's render of the row above | notify/ruleslist.go (`rulesFileText`) | 2 | 1 | 3 | 6; a file only root and the motel user can write, changed by them, or the row above's two faults; the line still says the file is not this config's, which is the fault to mend, and a reload or restart writes it back. Keeping each write's last error for the listing is a state in the store and the pusher (size 3, risk 2). /code-review pass 2 on the listing's `rules_file` |
| A `request_rate` rule has no value until the store holds a push from before its window: for five minutes after setup, and after a gap in the pushes of over five minutes, a real change of traffic is not judged, so a `>` (or a `<`) over its bound then fires up to five minutes late | notify/operatorrules.go (`windowSpan`) | 2 | 2 | 3 | 12; it needs the traffic to cross the bound in those five minutes, and it ends correct once the window holds the pushes. Over 300 the rate read from nothing up then, and a `<` fired after every setup on a running box; dividing by the span since the store's first push instead reads the counts a series holds from before that push (its first value, counted from zero when it is small) as the window's, up to a division by zero at the first push (size 2, risk 2). Found measuring the divisor |
| A `request_rate` rule has no value for an app until the push its window counts from observed it (`OBSERVED`): for five minutes after the app's `observe` line comes, or comes back after over five minutes out, or the app is new, a real drop or rise in its traffic is not judged, so a `request_rate` alert on it fires up to five minutes late | notify/operatorrules.go (`observedBefore`) | 2 | 2 | 3 | 12; it needs the traffic to cross the bound in those five minutes, and it ends correct once the window holds the app's pushes, as `BEFORE`'s row above. Without the guard the rate read from nothing up then, and a `<` fired a few minutes after every `observe` line; reading over the time the app has been counted instead needs its series' first sample in the window, against a push it may share by milliseconds (size 2, risk 2). The fix of that firing, from a read-only review of the operator rules |
| An app whose `observe` line is taken out and put back within five minutes counts nothing meanwhile and from zero after, and the push its window counts from observed it: for five minutes less the gap after the put-back `request_rate` reads low by the gap's share of `SPAN`, so a `<` within that share can fire and recover; for the gap's length after that it has no value (`OBSERVED`) | notify/operatorrules.go (`observedBefore`) | 2 | 5 | 3 | 30, accepted under the skill's rule 4: the counts the rate misses were never made, the gap is one the operator's edit made and undid, and it ends correct five minutes after the put-back. Holding the app out until every push of the window carried it compares the app's samples with the push's, which one push stamps milliseconds apart, so a window edge between them drops a live app for an evaluation and resolves its firing alert (size 2, risk 2). From the same review; before `OBSERVED` the reading was low for the whole five minutes |
| Across a moteld restart, an evaluation whose window starts within the milliseconds between one push's samples (the store stamps an import chunk by chunk) at one end and not the other reads that push's counts against the other's span: up to a tenth high or low, at that phase, while the restart sits in the window | notify/operatorrules.go (`windowSpan`) | 2 | 2 | 3 | 12; the phase must fall within those milliseconds of the 30 s cycle (about 1 in 10 000 restarts at a millisecond), and without a restart both ends fall alike. Reading each app's span from its own counters (`max by (app)`) moves the straddle inside an app's series and doubles the term (size 2, risk 2). Found measuring the divisor |
| `SPAN`'s base is the push within `prevReach` (5 m) before the window, which is the store's own reach for an instant query only while the step is 5 m: vmalert's `-datasource.queryStep` default, which motel-vmalert.service leaves unset. A vmalert whose default changed, or a step passed by hand to the listing's `value_query`, gives the counters a shorter reach than the push's, and after a gap in the pushes over the window's start `request_rate` reads the gap's span against counts without it, low | notify/operatorrules.go (`prevReach`) | 2 | 2 | 3 | 12; it needs a changed default (Debian's 1.112.0 is pinned, and a dist-upgrade's flag check is Owed) and a gap over the window's start, and it ends correct once the window has passed the gap. Writing `-datasource.queryStep=5m` into the unit is a unit change every box takes through setup's re-run (size 1, risk 2, and upgrading.md's order). Measured: a 150 s gap reads flat at 1.112.0's 5 m. /code-review pass 1 on the divisor |
| A connection to `vm.sock` queued as the store's proxy exits (five idle minutes, `--exit-idle-time=5min`, or stopped with the store or the namespace) is closed unanswered (`FlushPending=yes`), where it used to start the proxy again: that one push of motel's, or one read (`GET /<app>`'s metrics, `moteld monitor rules`), fails | notify/units/metrics/motel-vm.socket | 2 | 4 | 1 | 8; it needs a connection in the instant of the exit: the proxy idles only while moteld is down, since moteld connects every 30 s (its push), and a stop of the store is by hand or a package's. Measured: 1 of 100 connections timed against the idle exit, with moteld stopped and the idle time cut to 2 s, and none while moteld runs. motel logs the failed push, and its next one, 30 s on, carries the counters whole; a stopped store is started by that next push as before. Without the flush, one connection while the store's chain cannot start failed the socket for good (#450, S4 O3 D3 = 36); a retry of a failed push in motel is a new branch (size 2, risk 2). The measurements of #450, 2026-11-14; the stop case from /code-review pass 1 on #450's fix |
| The first connection through `vm.sock` after a cold start of the store is reset: the store is `Type=simple`, so the proxy, started after it, connects before it listens; that one push or read fails | notify/units/metrics/10-motel.conf | 2 | 4 | 1 | 8; once a start of the store (motel's push after a stop, a fault gone), and motel logs the failed push, whose counters its next one carries whole. Waiting for the port in the drop-in (an `ExecStartPost=` loop) is a new branch in the store's start (size 2, risk 2). Seen in the measurements of #450, 2026-11-14; e2e metrics 4d's wait for the store after the fault allows for it |
| The backoff's step is the store's restart count, which a run that went well does not reset (only a stop by hand does): after six failures in the store's life (an OOM kill at `MemoryMax=` once a week, say), each later one waits a minute before the restart, where it waited a second | notify/units/metrics/10-motel.conf (`RestartSteps=`) | 2 | 4 | 1 | 8; a connection to `vm.sock` that starts the store ends the wait, but one whose process died after its start leaves the proxy running, so motel's pushes fail (logged) until the restart, a minute at most, and their counters come whole with the next. Measured: runs of 4 s, then exit 1, restarted 2, 4, 8 and 16 s apart. Resetting the count after a healthy run is a timer and a state (size 3, risk 2). /code-review pass 1 on #470 |
| A store whose process exits after its start (`ExecStart=` failing, not `ExecStartPre=`) comes back at the backoff's pace once the fault is gone, not at the next connection: the proxy stays up, so connections do not start it | notify/units/metrics/10-motel.conf (`RestartSteps=`) | 2 | 3 | 1 | 6; measured 30 to 31 s after the fault went, against 1 to 2 s before the backoff; a minute at most, the pushes meanwhile failing and logged. A shorter `RestartMaxDelaySec=` trades it against the restarts of a fault that lasts (size 1, risk 2). The measurements of #470 |
| A restart of moteld while `metrics_store_down` fires and the store stays down: the new process has no failure history, so it fires the alert again only once its own pushes have failed for five minutes (`storeDownAfter`), about five and a half minutes after the start with the state route's 30 s wait, while Alertmanager ends the old alert at `resolve_timeout`, five minutes after motel's last re-post (a minute apart; the resolve the stop reports is held and goes with the engine). So the old alert ends a little before the new one is posted: the channels may get `[RESOLVED]` (when a group flush falls in the gap), then `[FIRING]` again, for a store that never came back. The other chain events are told again inside the old alert's life: `metrics_store_read_only` at the start's first read, `metrics_rules_down` at the third read a minute apart (about two minutes). A `metrics_rules_down` or `metrics_store_read_only` firing beside a store that does not answer is not, since such a store gives no reading: each ends the same way, until the store answers | notify/metricspush.go (`pushOnce`: `failingSince` is in memory; `release`) | 3 | 2 | 3 | 18; two faults, the store down and a restart of motel; the new `[FIRING]` names the push failing, and the journal has `push failed` from the new process's first push. Keeping the failing-since time across a restart is state on disk (size 3, risk 2). Review of the feature branch, 2026-11-14 |
| The push's label is `job="moteld"`; a store that holds pushes from before the binary took that name has them under `job="motel"`, so every read that asks whether the store had a push before a time (`pushSeries`) finds none before the upgrade, and every app's series starts again under the new label with the first push after it. For the request rules' window and the reach before it (about ten minutes after the upgrade) `request_rate` rules judge nothing, and the other request rules read every app through `increase`, which drops a series' first value when that is large beside the next step; the metrics view reads the same way for its span (up to 24 h). The box's series ("The box's series") read it as it is too: the two moteld panels name `job="moteld"` and have no point before the upgrade, for as long as the store keeps those pushes (14 days), and `apps_memory_bytes` adds an app under both labels twice in the one step that spans the upgrade | notify/operatorrules.go (`pushSeries`), notify/metricsstore.go (`extra_label`), notify/seriesview.go (`boxSeriesQueries`) | 2 | 5 | 3 | 30, **accepted, the owner's decision** (2026-11-18, with this effect named: the label follows the binary; 2026-12-04 for the box's series, which do nothing for a box upgraded across the rename): bounded as above, on a store that reads as one newly set up, a state every rule is written for; the alternative weighed was to keep `job="motel"` as a stored name, as restic's host and tag are kept |
| A box read broadly still takes the store to its `MemoryMax=384M` and the kernel kills it: ten apps' windows read by two people's screens over an hour (killed 55 minutes in), or every app's four windows at once ("An app's series", measured); an ordinary box, three apps read by two people with the rules running, peaks a third under it. The box's series (`GET /_motel/series`) reads every app's series at once, the same breadth, and is not measured (its Owed row). The store restarts by itself (a second after a first kill, up to a minute after more: `RestartSteps=`) with the caches of its last clean stop, so it is killed again only by the same reads; meanwhile pushes fail (their counts come with the next), vmalert misses an evaluation, and people's rules and metrics reads say `unanswered` (a series read for up to 30 s, its cache) | notify/units/metrics/10-motel.conf (`MemoryMax=`, `ExecStopPost=`), notify/metricspush.go (`checkKilled`) | 2 | 5 | 1 | 10; the kill is named at err under the store's unit with the limit held and how to raise it, and told to the operator's channels at most once an hour with the count (`metrics_store_killed`). Holding the broadest reading with a quarter free takes 640M (measured). The owner's decisions of 2026-11-21: a modest cap, 384M, with every panel on every window (dropping p95 from 7d and 14d held the broadest ten-app reading at 384M with 14 % free, measured, and was not taken), and the way to give a store more is `systemctl edit victoria-metrics` on that box, which the kill line, the alert's detail and docs/monitor.md name (a setup flag or a Caddyfile word was scoped and left). A box-wide out-of-memory kill of the store is told apart (its cgroup counted no `oom`) and says a higher limit would not help. Was the Owed row of #586 (3 × 5 × 1, then 3 × 5 × 3 = 45 rescored on #607) |
| A `metrics_store_killed` the engine's limit per key drops (four an hour, then one a quarter-hour) is still taken: its lines are removed and the hour's hold written, so those kills are told by the store's journal alone. The hold allows one an hour, so it needs the hold's file to fail to write (a full or read-only state directory) or a clock stepped back past it, beside the kills | notify/metricspush.go (`checkKilled`), notify/engine.go (`reportIfTelling`) | 3 | 2 | 3 | 18; two faults, and the drop is a journal line of the engine's (`suppressed`) beside the store's err line for every kill. Telling the caller what the bucket did is a return through `reportLocked`, which every detector's report goes through (size 2, risk 2). Round 3 of this change's review |

### Owed

| Owed | S | O | D | Lands in |
|---|---|---|---|---|
| vmalert refusing a `rules.yml` motel rendered (after a version change, say) keeps its old rules, and `up{job="vmalert"}` stays 1, so `metrics_rules_down` never fires and neither motel nor `moteld monitor rules` can tell (30, owed by the owner's decision of 2026-11-14): `scrape.yml` drops every vmalert series but `up`, and the chain (notify/metricspush.go) reads only `up`. The fix keeps `vmalert_config_last_reload_successful` in `scrape.yml` and reads it beside `up` (size 3, risk 2). The listing's `rules_file` speaks for the file, not for this. Read-only review at af7a124 | 3 | 2 | 5 | its own PR, with the `scrape.yml` change and the `moteld monitor setup --metrics` re-run on every box that docs/upgrading.md would order |
| The old instance's stop is read as the old release's answers: a request it still held when its stop came (`drain`, 5 s by default, then SIGTERM, and SIGKILL after `grace`, 10 s) and that the stop cut before any header is a 502 counted under the old release, and timed as slow. The old window holds it whenever the first push the store took after the cutover came after the stop: with no outage, often at the defaults, since that push is anywhere in the 30 s after the cutover; with the store down over the cutover, whenever the store is back after the stop. Each such 502 raises the baseline's 5xx share and p95, so a regression's warning can be withheld (`old.share() > max_5xx_share`, `shareRose`, `p95Margin`), the more so the fewer the old release's responses in its window | 3 | 5 | 3 | its own change, the owner to choose how: liveswap counting the requests a stop cuts apart from the release's answers, or a window that ends before the stop, which the store cannot show when no push came between. Not this change: its window reads no more of the stop than the base's with no outage, and ends at the first push after the cutover, not at the check, which would read all of a long drain (/code-review of the old window's end; 15 5xx where 10 were due in `TestPostDeployTheBaselineOverTheStore`) |
| A check of a rule whose only bound is `max_p95` that sent `min_requests` responses and has no p95 (too few timed, or the store answered the count or the quantile with no sample) weighs no bound, and is counted as skipped in the comparison's end line (#511), yet it passes: it resets the failures in a row, where a check skipped under `min_requests` sent leaves them. After a failing check, the windows being cumulative, that needs the store to answer one ask with no sample, so one failing check, one with no p95, and one failing again end the window `held, though its last judged check failed` where `failures` 2 would have told `post_deploy_regressed`; the line says the last judged check failed by its own verdict, so a failing check followed only by checks with no p95 says so too, with `failing_in_a_row` 0 (27: S3 × O3 × D3). The fix resets the count only in the judged branch of `comparator.check` (size 1, risk 2). Not #511's change, which changes no check's verdict. /code-review round 3 on #668 | 3 | 3 | 3 | its own change, with a test of the three checks |
| The store's peak under the box's series (`GET /_motel/series`), every window, alone and beside people's app screens, ten apps under `MemoryMax=384M` as "An app's series" measured; not measured, so the kill row's O is not known to hold for it. Scored with the kill row it widens (S2, O5, D1 = 10, under the bar). And its time against the 3 s budget, also not measured: the six queries run at once within one budget, and any one that fails or is not in by it makes the whole body `unanswered`, every panel with it, kept so for 30 s (the view's cache) for everyone; the heaviest is the responses by class over every app's series through the guard, at 14 days. So on a box of many apps the 14-day read may always answer `unanswered`, said and journalled (S2, O5, D1 = 10; /code-review rounds 3 and 4 of the box's series, and the review of 185fc746) | — | — | — | a measurement on the dataset and VM of "An app's series", before the screen is called more than experimental |
| The store's RSS on a 1 or 2 GB box (a day on hotserve-1's 3.8 GB is in "Footprint") | — | — | — | a deploy to a box of that size |
| On a booted Debian host, the delete-a-leftover branch of the namespace unit's test before its delete (#430's `ExecStartPre`), measured in the e2e box alone. A reboot cannot reach it: a cold boot has an empty `/run`, so hotserve-1's of 2026-11-13 at a8038b4 took the nothing-to-delete branch alone (the unit's start took 165 ms, with no `Cannot remove namespace` line), and setup's re-run does not restart the namespace unit, which is active. #426's proxies have had their cold boot: the deploy of 01b2fd5 to hotserve-1 rebooted it at about 17:53 UTC on 2026-11-12, and both came back as no root | — | — | — | a start of the namespace unit on hotserve-1 with `/run/netns/motel-metrics` already there (a start after one that failed past its `ip netns add`), not a reboot |
| Debian's security support for `victoria-metrics` 1.112.0 and `prometheus-alertmanager` 0.28.1 on trixie, whose binaries are built with Go 1.24.2 (the store, vmalert) and 1.24.1 (Alertmanager), and a dist-upgrade check of both drop-ins' flags | — | — | — | before any release |

## e2e rows

`make e2e-metrics` (e2e/metrics/run.sh): a box built from notify-box's
image with Debian's `victoria-metrics` installed and masked
(e2e/Dockerfile, `metrics-box`), and the same stub receiver. The suite
runs `moteld monitor setup` and then `moteld monitor setup --metrics`
itself and asserts: nothing of the store set up without `--metrics`,
and with it the store's setup alone (Alertmanager not masked), the
first run restarting Alertmanager once (one start in its journal, 9093
answering in the namespace after) and saying so, a second run leaving
it as it runs (the same invocation, no start) and saying so;
a store killed by the kernel at a limit lowered under it at runtime (part 4g) leaving the kill named at err under its unit with the limit and the remedy, and one `metrics_store_killed` at the operator's channel, a second kill within the hour held in `store-killed`, and none for the stops, restarts and failed starts of the parts before;
no TCP listener on 8428, 8880 or 9093 in the host namespace, all three
in the namespace; the socket `srw-rw---- root motel` and the state
directory `drwxr-s--- motel _victoria-metrics`; the store's data
`drwxr-x--- _victoria-metrics _victoria-metrics`; root and motel reach the
store and nobody does; the store's and vmalert's `MemoryMax`; the
rendered `rules.yml` passes `vmalert -dryRun`; notify's thirteen tests
over vmalert, vmalert-tool and the store's own binary, which `make test` skips for want of them
(the dry runs, the fixed rules firing, the threshold and disk_fill
rules firing, a counter after a push gap, a counter on a fresh store,
the request thresholds over the pushed apps alone, a histogram read
whole, disk history over a gap, a disk step, `GET /<app>`'s request
queries over the store, a relaunch read past its stopped
instance, and `scrape.yml` checked by `victoria-metrics` with unknown fields refused), every test that calls `vmTool`
(`TestE2EMetricsListsEveryVMAlertTest` holds the list to them), and notify's three over `amtool` (Alertmanager's router over the rendered tree, and Alertmanager itself on it against a stub that redirects; that test holds their list too), run
from a test binary built for the box (`e2e/bin.sh`'s `notify.test`, which the metrics box's image takes), none skipped; motel's push arrives
(`job="moteld"`), with a deployed app's `motel_app_up`, release and CPU,
and its memory where the host's memory controller reaches the user
manager's units (Debian 13 delegates it; a CI container's host may not,
and the suite then asserts the series absent); `moteld monitor rules
--json` lists the store's rules with their queries (the offset 65 s, a
guarded rule, a pinned one) and `disk_low` with its readings, no
`Watchdog`, no summary and no URL, and a listed guard's query run on
`vm.sock` at that offset has the app's series, and the text table
prints; `GET /<app>` with the
deploy token carries `metrics`, and without one is the refusal, Go's not-found; an observed, cached site's
responses counted by class, cache result and latency, and a site of an
app with nothing running counted as 5xx; `GET /<app>?range=24h` carrying
`requests`; at the hour and the day, on the store minutes old, the
store's own 2xx count and the cache misses counted (a hit share under
0.1, where `increase` alone read 1); and `?range=7d` a 422; vmalert's
rules loaded, and its `ChannelFailed` for the failing channel firing
with motel's labels while Alertmanager holds one such alert, not two; the store keeping of each job only `up` and what motel reads (its free space, Alertmanager's failed-notification counter, nothing of vmalert's), and its free space read live;
the store's proxy running as a uid not root with no capability;
one Alertmanager process holding `am.sock` and the namespace's
`127.0.0.1:9093` and answering on both (metrics 4d); after a SIGKILL,
started again on both by the next connection; a restart of the
namespace restarting Alertmanager once, 9093 answering in the new
namespace; a stop of the namespace stopping Alertmanager and its socket
there with `am.sock` listening on, then the namespace and 9093 back with
nothing done by hand and the store scraping Alertmanager again (the
proxy's socket stayed down here: 22 s for the namespace, 9093 still dead
75 s on, measured at 09d2ed0); the namespace failing to start,
Alertmanager started on `am.sock` alone, 25 connections to `vm.sock`
back to back closed unanswered with the socket listening on (without
`FlushPending=`, the first failed it for good: #450; with it alone,
the trigger limit did), and once the fault is gone the
namespace's start restarting Alertmanager onto 9093 and the store
answering through `vm.sock` again; the store exiting after each start,
ten connections to `vm.sock` a second apart with the socket listening
on (the proxy's start limit failed it: metrics 4e), and the store and
vmalert back once the fault is gone; with moteld down, the
namespace stopped and started by hand and the store started, vmalert's
start starting the socket and the store's scrape Alertmanager through
it (without vmalert's `Wants=`, measured on 6471dee: the socket and
Alertmanager inactive 150 s on, two of vmalert's sends refused, back
only at moteld's start); the store scraping Alertmanager again after the
namespace's restart;
the store stopped by hand, started again by motel's next push with vmalert beside it;
the store failing at its start: 6 s after its start no more than 3 restarts (#470: 237 to 384 before), and once the fault is gone the store answering through `vm.sock` with vmalert beside it (metrics 4f);
the store made read-only (its free-space floor set above any disk): no sample of its free space kept from then while one from before is (the flag itself is no series it keeps), and motel's `metrics_store_read_only` is in Alertmanager, critical;
a reload to a monitor block that is a `metrics` line alone writing no
alerting rule, vmalert loading none, and its warning;
moteld's shutdown leaving `rules.yml`'s alerting rules, and a reload
without the `metrics` line (and its rule lines) writing none; a restart without it
writing none too, and vmalert loading zero alerting rules after, and
its stop pushing blog's requests served since the last tick (the store's
sum at least what the admin `/metrics` counted just before, in a sample
the store took after the stop began: a tick before then is no pass, one
from then to the loop's cancel (systemd's signal, and the apps Caddy
stops before the monitor app, in map order) still is);
the operator's rules (e2e/metrics/Caddyfile's four `rule` lines): the
`motel-operator` group in `rules.yml` through the counter guard (`inc`), keyed
`rules/<subject>/<name>`, with no post_deploy in it, vmalert loading
it, an every-app `5xx_share` threshold firing for shop (whose site
answers 503) and reaching Alertmanager with `app="shop"`,
`source="rules"`, its key and vmalert's `generatorURL`; every app
`motel_app_observed` named in the last 75 s in `PUSHED` at each second
of two minutes of the pushes as the store stamped them, blog and shop
throughout; and a deploy of
`demo-errors` (healthy, every page a 500) after the probe release
producing one `post_deploy_regressed` for blog, release `errs1`, with
`5xx share 1 against 0 before it`, delivered to the operator's channel
and blog's deployer's;
the view probe's three metrics keys closed from inside a sandboxed app;
the store's socket stopped, `GET /<app>` answering at once (13 ms
measured) with the error and the rest of the status whole, and the
`push failed` line; an upgrade from the proxy shape (its two units
planted, Alertmanager on `am.sock` alone): `--metrics` retiring both
(stopped, disabled, removed) and saying so, then restarting
Alertmanager once, which holds 9093 itself (metrics 11). First run 2026-11-10 on the lima arm64 VM: the
two sources' `ChannelFailed` held by Alertmanager as one alert, with
vmalert's `generatorURL`.
The suite runs as four splits, a box each, at once (`SPLIT` in
e2e/metrics/run.sh, `METRICS_SPLITS` in the Makefile): view (notify's
tests, metrics 3 and 3a), vmalert (4, 4a), store (4b to 6) and rules
(5, 7 to 11), each after the prelude (metrics 0 to 2). Its parts wait on
the store's and vmalert's clocks, not the CPU, so the lane takes its
longest split: 253 s against 630 s for the whole suite on one box, the
same 110 distinct checks passing (the prelude's on every box) (2026-11-13, lima arm64 VM, with other suites
running beside it). A split holds the parts that share state, and each
box is fresh, so a part that moves the store, Alertmanager or the
Caddyfile moves them for its own split alone; `METRICS_SPLITS=all` runs
the suite whole, in its old order, on one box. The suite refuses to
start when a part is in no split.
Not in e2e (unit-tested only): `metrics_store_down`'s five minutes and
`metrics_rules_down`'s three reads, the cache's 30 s; the post-deploy
comparison's old-is-worse guard, its p95 bound, a pass resetting the
count, a redeploy cancelling it and its window's end (a fake store and
clock); `disk_fill` firing (vmalert-tool over input series, as the
threshold kinds are too).

## History

Dated one-liners; the full text of each is in git.

- 2026-11-10 — Designed and built as slice two on `notify/slice-two-metrics`,
  stacked on #422: Debian's `victoria-metrics` in a private namespace
  behind `systemd-socket-proxyd` (the units measured on hotserve-1 the
  same day), motel's push, the per-app collector, rendered rules,
  `metrics` in `GET /<app>`, `moteld metrics setup`. **The draft's vmalert
  `Watchdog` beside motel's is reversed** (the merge hazard, "Rules");
  vmalert's `ChannelFailed` is kept as a second source in the one form
  Alertmanager deduplicates.
- 2026-11-11 — /code-review pass 3 (xhigh, the user's) on #423, triaged: the CPU
  averages rounded (the response filter withheld an idle app's status),
  the working set for `motel_app_memory_bytes`, `max` absent with no raw
  sample, the disk rule's second window, the store's `Wants=` for
  vmalert; one row accepted, two owed.
- 2026-11-11 — The two rows pass 3 left owed: `metrics_store_read_only` is
  motel's own read of the store's `/metrics` (the rule could never fire,
  and is gone), and both setups unmask on a failed re-run.
- 2026-11-11 — Copilot round 3 on #423, triaged: a reload that takes the
  `metrics_store` block away retires its rules (the both-to-neither row
  goes with it); moteld's shutdown keeps them (e2e metrics 8).
- 2026-11-11 — Copilot round 4 on #423, triaged: a restart (not a
  reload) after the block is removed retires the rules too, from
  cmd/moteld's gate at `moteld run` (e2e metrics 9); `motel_app_release_info`
  documented as the current release, running or not.
- 2026-11-11 — #425 rebased onto #423's merge; Copilot round 2 on #425,
  triaged: a store move's carried alert accepted (row), the booted-host
  checks named in the reboot row.
- 2026-11-11 — Copilot round 3 on #425, triaged: a first run that fails
  after its unmask is left unmasked in motel's confined shape (row); the
  three sentences that said it stays masked corrected.
- 2026-11-11 — The audit of hotserve-1 on the feature branch: both
  socket proxies run as no root (the am proxy in a deny-by-default view,
  for the motel group it needs, which is its primary group so the store
  cannot attach to it), and the drop-in sets the store's data to 0750 at
  every start (Debian ships 0755).
- 2026-11-11 — Slice three's response observer, `observe`:
  request series per release in the push, `requests` and `?range=` in
  `GET /<app>`, whose queries now run at once (the serial-queries row
  goes); the request path measured before and after.
- 2026-11-11 — One block, `monitor`: `metrics_store` is the monitor
  block's `metrics` line, the store a part of the monitor app, and
  `moteld metrics setup` is `moteld monitor setup --metrics` ("Decisions").
- 2026-11-11 — The operator's `rule` lines: `threshold` and `disk_fill`
  rendered into `motel-operator`, `post_deploy` evaluated by motel; the
  two slice-three rows of "Owed" close.
- 2026-11-11 — /code-review pass 1 on operator rules, triaged: rules in a
  block with no channel are refused, a dead instance is no release's
  baseline, the post-deploy checks due together run at once, a disk
  series keeps its path's name, a refusal of two rule lines names its
  line, `max_p95` kept to the nanosecond.
- 2026-11-12 — /code-review pass 2 on operator rules, triaged: the cutover
  is the swap, the old release's window runs a push past it, a late tick
  makes the window's last check, a 5xx rise over an old release already
  over its bound must be beyond chance, and the disk series counts
  `f_frsize` blocks, read by the disk source's own statfs.
- 2026-11-12 — Copilot round 1 on #429, triaged: the comparison starts at
  liveswap's `cutover`, told at the swap, not with the deploy's result
  after the drain.
- 2026-11-12 — Copilot round 2 on #429, triaged: `cutover` is told from
  inside the publication, before the persist and the caps' sync; a
  relaunch of the release serving starts no comparison.
- 2026-11-12 — /code-review pass 3 on operator rules, triaged: a path
  moved to another filesystem names that one's disk series, a disk
  statfs that hangs holds back no gather, an observed app's current
  release is pushed at zero (`request_rate <` for an app no one has
  reached), a post-deploy check the store did not answer is asked again,
  the regression's summary says why there was no baseline, and a
  disk_fill alert's key names its filesystem.
- 2026-11-12 — /code-review pass 4 on operator rules (another model's), triaged:
  a request counter after a push gap, or one that came with the push, is
  not read as its lifetime (`counterIncrease`); disk_fill's windows and
  `for` scale with `within` beyond a day and wait for their history; a
  post-deploy p95 needs `min_requests` responses timed; a rule on an app
  it could never fire for is refused (`memory_share` uncapped, at
  Provision; a request rule unobserved, by the gate); a post-deploy
  query is read to the millisecond; notify's vmalert tests run in the
  e2e metrics box. Two rows accepted, `GET /<app>`'s counters owed.
- 2026-11-12 — /code-review pass 5 on operator rules, triaged: the guard's
  push term asks for a push in the two minutes before the window, not
  the day, so a counter born or reset in a push gap is not read as its
  lifetime (and the over-a-day row closes); a histogram's buckets are
  told new or fresh by its count, as one; disk_fill's history term
  takes any sample before the long window's last five sixths, so a push
  gap leaves no hole; the e2e metrics box runs every vmalert test, held
  to the list by a test. No row added; the fresh-counter row widened to
  the first five minutes after a gap.
- 2026-11-12 — Copilot round 3 on #429, triaged: notify's disk source
  runs its statfs as the disk series' do, so a filesystem that hangs
  holds back no poll of the engine (DESIGN-notify.md); a regression's
  summary says when the release before had too few responses timed for
  a p95; a refusal at Provision names its rule and not its line, a row.
  an app's threshold beside an every-app one on the same metric both
  fire (S2 O5 D1 = 10), a row; whether an app's rule should override,
  and how, is a feature for the operator to weigh, and "Operator rules"
  now says a threshold's scopes are independent.
- 2026-11-12 — `GET /<app>`'s Owed row closed: its four request queries
  read the counters through the operator rules' guard (`inc`, `hinc`)
  with the window as theirs, so a gap in the pushes over the window's
  start, or the metrics line first loaded on a box whose observer had
  counted, is not read as the window's own (4 990 and 7 800 under
  `increase_pure`, 990 and 600 now). The guard's push term is now the
  push's first sample in the window and the four pushes before it,
  half a push before the series' own, not a push in those four: on a
  store younger than the window, as e2e metrics 3a's is, a series that
  comes after the first push counts from zero (21 misses had read as 0
  through `increase`, a hit share of 1), for the rules too; the
  fresh-counter row narrows to the series that came with that push.
  Measured against the store in `TestMetricsViewCountsOverTheStore` and
  `TestOperatorRulesCountOnAFreshStore`, both in the e2e list.
- 2026-11-12 — The operator's decisions on #429: a relaunch of a
  release whose instance had stopped (a rollback to the release that had
  crashed) is still compared with the bound alone, and its
  `post_deploy_regressed` says `is over its bound … after its relaunch
  (its earlier instance had stopped)`; liveswap marks a relaunch on the
  `cutover` (`Relaunch`), and the comparison reads the mark, not
  `Previous` = the release. The refined 5xx rule (1.2 × and a z-score of
  2 over an old release already over its bound) confirmed. #427's three
  rows scored 30 (`per_second` low for a young series, a coalesced miss
  counted under the release current when it began, an app's own
  `Cache-Status` read with no cache in front) accepted.
- 2026-11-12 — /code-review of the view's guard and the relaunch mark
  (ten findings): a relaunch after a stop is compared from 40 s after
  its cutover (`relaunchSkip`), since the stopped instance's last
  answers, a crash loop's 503s among them, come with the first push
  after it under the same counters and were read as the relaunch's in
  every check (10 503s against 40 2xx at the first, measured against
  the store); a cutover with `Previous` = the release starts no
  comparison whatever its mark. Both cases are told from what holds at
  the swap; a relaunch `state.json` alone names had stopped, nothing
  routing to it and the launch's sweep stopping any unit (the finding
  that said otherwise did not hold). e2e metrics 3a reads the store's
  2xx beside each view. Accepted: the relaunch's first 40 s (30,
  accepted by the operator), a first push the store did not take (12), p50 and
  p95 apart and the day's two-day scan (4 each, measured at 1.3 to
  2.2 ms a query against the 2 s budget). The `inc` text on a gap inside the window corrected.
- 2026-11-12 — A day on hotserve-1 with the store's caps and motel
  pushing, and a cold boot ("Footprint", "The shape"); the two rows that
  owed them narrowed to what is left. The namespace unit deletes a
  leftover only when there is one, so a start with none logs no error; e2e
  metrics 4 counts vmalert's post at its send, not by the merged alert's
  `generatorURL`, which motel's post can hide.
- 2026-11-12 — /code-review of #430's rebased tree (ten findings),
  triaged: a reading of vmalert must hold the send-error counter's
  line, which a renamed counter had read as no error (30); the fail
  line says which reading failed; the namespace check looks for
  `motel-metrics` alone before setup. The Owed row asks for the reboot
  the new `ExecStartPre` needs. Accepted: a send error between two
  lines of one scrape (15); the other-Alertmanager row rescored to 3,
  since metrics 10 sees vmalert's post in Alertmanager.
- 2026-11-12 — **The am proxy is gone**: Alertmanager holds
  `127.0.0.1:9093` in the namespace itself (`motel-am-metrics.socket`,
  its drop-in `20-motel-metrics.conf`), after a spike and a second
  opinion. It fixes the proxy's socket staying down after a stop and
  return of the namespace (S3 O4 D5 = 60). Setup restarts Alertmanager
  once, retiring the proxy on an upgrade; the namespace's start restarts
  an Alertmanager left without its socket there (45), and its start is
  bounded to 30 s. "Alertmanager is left as it runs" reversed; the
  proxy's sandbox (its uid, primary group and view), its e2e checks and
  `TestE2EProxyViewHidesTheMotelPaths` go with it.
- 2026-11-13 — Copilot on #435: a start of the namespace alone does not
  start Alertmanager's socket in it (measured: with moteld down, both
  stayed inactive until moteld came back); vmalert `Wants=` the socket.
  A restart was measured to reach it (`Requires=`), as e2e 4d had it.
  Its round 2, accepted (12): a `daemon-reload` refused after the
  proxy's retirement can leave vmalert no outlet, red and named.
- 2026-11-13 — #434's Owed row closed (#442): the request thresholds
  read the apps motel's last push says are observed (`PUSHED`,
  `pushedNow`, over a new `motel_app_observed`, pushed for every
  observed app from the config's first push, since a restart's first
  pushes can come before liveswap reattaches the release the counts are
  under), so an app whose `observe` line is taken out is out from the
  first push without it, as its readings first fall, and no
  `request_rate <` fires for it; the shares and quantiles too, which
  read the part of the window left. The row's unscored note, every push
  stopped, scored 18 and fixed as a cheap fix (the guard's push window
  75 s): every app is out then, and what that does to a firing alert is
  a row (18). Measured over imported pushes on 1.112.0 and in
  `TestOperatorRulesReadThePushedApps`, in the e2e list; e2e metrics 10
  holds every pushing app in the guard at each second of two minutes.
- 2026-11-13 — The store keeps of its scrapes only what motel reads
  ("What the store scrapes"): its free space, Alertmanager's failed
  counter, `up`; 82 of over 2,000 series on hotserve-1. A test holds
  the list to motel's queries, and each load warns of a `scrape.yml`
  setup wrote before.
- 2026-11-13 — The deploy of a8038b4 (#435) to hotserve-1 and a cold
  boot ("The shape"): `setup --metrics` retired the proxy and restarted
  Alertmanager once, and after the boot every unit of the stack was up
  within about a second of `sysinit.target`, Alertmanager started once
  by its sockets, with no manual start, restart or failed unit; the
  heartbeat's gap was 6 min 50 s. The cold-boot Owed row closes; the
  leftover row stays, since a cold boot takes the nothing-to-delete
  branch alone. Setup's mask no longer says it is for an install on a
  run that installs nothing, the drift warning names the proxy setup
  will retire, and the help names `moteld`, not `caddy`.
- 2026-11-13 — `moteld monitor rules [--json]` ("How close each alert
  is"): each store rule's expression split into value, op, threshold and
  guards, `rules.yml` byte-identical; the detectors' last numbers listed
  beside their thresholds. Recording rules and pushed Go series deferred
  with the spike's measured costs.
- 2026-11-14 — The push at stop ("What motel pushes"): on the hotserve-1
  deploy of ecb829a a clean restart lost the counts since the last tick
  (about 48 requests), and a `request_rate < 1.75` over a steady 1.877
  fired and recovered. The stop now pushes them, the import within
  2 s of its own. The row that scored the loss severity 1 is replaced by the
  crash's (24, accepted) and the HTTP server's drain's (30, accepted).
- 2026-11-14 — `request_rate` over the time its samples cover (`SPAN`,
  "Operator rules"), not 300 s: across a moteld restart the two
  processes' pushes are on grids apart, and with the push at stop a
  steady rate read up to a tenth high or low for part of each 30 s;
  over `SPAN` it reads within 0.25 % (measured on 1.112.0, 24 values
  of the stop's distance from the last tick). With no push before the
  window the rule has no value, where over 300 it read from nothing up
  after setup. The fixed divisor's Owed row (24, #461's) is closed.
- 2026-11-19 — `GET /<app>`'s memory `now` from an instant query of
  the last push within 75 s, as `app_memory_high` reads it (#577): read
  from the range's newest point it was the memory of up to 5 minutes
  before under `?range=24h` (24 MiB where the hour said 13, on a real
  box), and a stopped app's carried sample read as now. `avg_5m` the
  mean of the hour's CPU points covering the five minutes up to the
  newest, said with a point in the last two steps, for the same reason
  (a self-review of #577, then its two reviews: an instant rate of the
  newest unit covered that unit's life alone, and an instant gate let a
  restarted app read its old unit), and `memory_max_bytes` from the
  cap's last push, the memory range asking for memory alone. Ten
  queries; the step-timestamp row narrowed to `at`.
- 2026-12-03 — The box's series, `GET /_motel/series` (`box.series`,
  a viewer of the box): six fixed queries of the store's numbers
  (every app's memory and CPU, moteld's own, every observed app's
  requests, the least free disk), the app's body, windows and cache;
  `motel metrics` with no app, and the box's metrics screen. Its
  memory and its time against the budget are owed.
- 2026-12-04 — The box's series are printed by `motel box metrics`, as
  `motel box status` is the box's status (the owner's decision);
  `motel metrics` needs an app again, as before the box's series.
