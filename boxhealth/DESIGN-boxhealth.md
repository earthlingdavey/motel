# boxhealth: the box's own health, read by moteld

moteld reads facts about the host it runs on, each at its own pace, keeps
what it found in memory, and serves it at `GET /_motel/health` to a
person with a `health` grant (liveswap/access/DESIGN-access.md;
docs/people.md, "What a health reader reads"). `motel box health`
prints it. The reader writes nothing to the host. The security row's
mirror probe (below) is a transient unit of the motel user's manager,
which writes its own state directory,
`/var/lib/motel/.local/state/motel-apt-probe`, and makes the reader's
one request off the box.

The reader runs inside moteld, as the motel user, under the unit's
sandbox as shipped. No privilege, group, helper or unit file was added
for it: the probe's unit is started on the manager liveswap starts the
apps on, as liveswap starts theirs, under a sandbox of its own. It is
not part of notify and raises no alert.
`cmd/moteld/health.go` installs it in liveswap
(`liveswap.SetHealthSource`), and liveswap starts it at its app's first
`Start` in the process, so `moteld validate` never reads the host.

## The rows

Each row is `ok`, `look` or `could_not_tell`, with when it was read.
A look carries one command to run on the box (the row's code holds
it); the client prints it and runs nothing. A could not tell is a read that failed (its error in the
row and in moteld's journal, at Warn), a row not read yet since moteld
started, a row older than its bound, or for the security row a state
no read settles (below); it is never shown as ok. The window row, and
the security row where it neither looks, cannot tell nor proves its
ok, send a fourth state, `fact`: told and not judged, printed as
neither ok nor look.

| Row | Reads | Look when |
|---|---|---|
| `security_updates` | whether `/usr/bin/unattended-upgrade` is there; the mtime of `/var/lib/apt/periodic/upgrade-stamp`; `APT::Periodic::Unattended-Upgrade` and `APT::Periodic::Enable` by `apt-config shell`; `apt-daily-upgrade.timer`'s `SubState`, `LastTriggerUSec` and `Unit`, and that unit's `LoadState`, on the bus; `Date:` and `Valid-Until:` inside each `/var/lib/apt/lists/*_InRelease` (or `_Release` where a mirror serves no `InRelease`) whose `Codename:` or `Suite:` is `<VERSION_CODENAME>-security` (sources.list may name the suite `stable-security`, or a mirror by a name of its own; Ubuntu's `Codename:` is the release's), and the `Packages` files it lists; that list's `*_Packages*` files by `apt-helper cat-file`; each package's name, architecture, version, status and section by `dpkg-query -W`; `dpkg --compare-versions`; where the row would be a fact, the mirror probe: `apt-config dump Acquire::http Acquire::https`, and `apt-get update` in a unit of its own (below) | below; ok where nothing is older and the probe proves the list the newest its mirror serves |
| `reboot` | `/run/reboot-required` (its modification time, the last package's ask) and `.pkgs`; `btime` in `/proc/stat`; the manager's `KernelTimestamp` on the bus; the ctime of each `/lib/modules/*/modules.order`; `/run/systemd/shutdown/scheduled` | the file is there, whatever else could not be read; or a kernel's `modules.order` changed after the boot. Beside the file no kernel is named. A scheduled shutdown is said in every state, first but in an ok |
| `window` | `apt-daily-upgrade.timer`'s `SubState`, `LastTriggerUSec` and `NextElapseUSecRealtime`; `apt-config shell` of `Unattended-Upgrade::Automatic-Reboot/b`, `-WithUsers/b` and `-Time` | never: a fact |
| `moteld_release` | the release this process runs; `dpkg-query -W -f '${db:Status-Abbrev} ${Version}' moteld` | the two differ, or the package's state is not installed (the abbreviation's second letter not `i`) or carries an error flag |
| `clock` | `timedatectl show --property=NTPSynchronized --value`: timedated's "System clock synchronized", systemd's `ntp_synced()` | it says `no` |
| `failed_units` | `ListUnitsFiltered(["failed"])` on the system manager and on the apps' manager (liveswap's connection) | either holds a failed unit; up to two of each named |

The reboot row compares no kernel names: it asks whether a kernel's
files changed after the boot, so the boot loader's order, a pinned entry
or a flavour does not matter, and a package upgraded under its own name
is seen.
Measured on Debian 13 in a container (#727): unpacking a `linux-image`
package sets its `modules.order`'s ctime (its mtime is the build's);
`depmod`, `update-initramfs -u` and a DKMS module's install leave it
as it was; a removed kernel (`rc`) keeps its directory and
`modules.dep`, but not `modules.order`. A reinstall of the running
kernel's package, or an older kernel installed, is a look until the next
boot. unattended-upgrades' hook, `/etc/kernel/postinst.d/unattended-upgrades`,
writes `/run/reboot-required` at every kernel install; without it a
kernel package writes no file.
A ctime moves for more than an install. Measured by #727's fourth
review: a `chmod` that changes nothing, `chown -R`, making or removing a
hard link to the file, `tar --atime-preserve=replace` reading it, and
`touch -a`. Each is a look until the next boot, so the row says the
kernel's files changed, not that it was installed.
An entry of `/lib/modules` that is a link to a directory is a kernel;
one that is not a directory once followed, or a link that loops, is
not. One moteld may not search is could not tell: skipping it could
hide a kernel.

The boot is placed by two clocks. `btime` is the wall clock now less
the time since the boot (Linux's `getboottime64`, read in its source),
so a step of the wall clock moves it, and so does a pause of a VM that
the clock is then set across. systemd's `KernelTimestamp` is the same
sum as it stood when PID 1 started, kept since (systemd 257's
`main.c`, read; kept across `daemon-reexec` and a soft reboot). On the
VM #727 was built in, measured: `KernelTimestamp` was 2026-12-03 17:07,
matching the kernel's `rtc-efi` line in the journal, and `btime` 2026-12-06 00:44, 55.6
hours later, from the VM's pauses. In a container systemd leaves it
unset (measured), and `btime` alone judges.
When the two agree within 2 s, a kernel changed after the boot is a
look. When they are apart, a kernel changed after the later is a look,
one changed between them, 2 s included, is could not tell (the row says
a reboot may wait, how far the clock was set, and names the kernel;
its command shows the running kernel and each `modules.order`'s ctime),
and one changed before
the earlier is ok. A sentence quotes systemd's boot time when it is
set. If the bus cannot be read the row is could not tell: without
systemd's time nothing bounds how far `btime` has moved, so an ok could
be wrong. Run with the real reader in a time namespace, which moves
`btime` and not file times or `KernelTimestamp` (#727's fourth round,
both directions): a kernel changed between the two was could not tell,
one after both a look, and one before both ok.

What the guard leaves:

- A step of the clock in the previous boot. A kernel installed while
  the clock was ahead keeps a change time later than the true one, and
  is a look until a boot after that time.
- A hardware clock kept in local time: systemd takes its time before it
  warps the clock to UTC, so the two differ by the zone's offset, and a
  kernel changed within that of the boot is could not tell for the
  whole boot. A box with no hardware clock (a Raspberry Pi) has a
  `KernelTimestamp` near 1970 or the build date: every kernel is could
  not tell. Neither was measured.
- A step back before a kernel's install and a step forward after it,
  each longer than the awake time from the boot to the install. The
  steps need not cancel, and the two clocks may end apart: the change
  time is before both, and the row says ok. The step back can be the
  boot's correction of a hardware clock that ran ahead (systemd's time
  is taken before it), the step forward a later pause of the VM.

`ProcSubset=pid` hides `/proc/stat`, `ProtectKernelModules=yes` hides
`/lib/modules`: added to moteld's unit, as `SystemCallFilter=` may be,
either makes the row could not tell at every read, unless
`/run/reboot-required` is there.

### The security row and the window

The security row says four things: when unattended-upgrade last
succeeded (the upgrade stamp, with the setting and the timer that make
it run), whether apt holds a security list it may still use (the dates
inside it), which installed packages are older than their version in
that list, and whether the box's mirror serves a newer list (the mirror
probe, below). Its ok means exactly: no installed package is older than
its version in the box's security list, and that list is the newest its
own mirror serves, as of the read. An ok that only meant nothing was
found is not said: the probe is what proves the list current, and a
probe that did not run to the end, or found anything else, leaves the
row a fact that says so. Its states, in full:

| State | When | Says |
|---|---|---|
| look | no `/usr/bin/unattended-upgrade` | `unattended-upgrades is not installed: no /usr/bin/unattended-upgrade` |
| look | `APT::Periodic::Unattended-Upgrade` is `0` or unset | `apt's configuration sets APT::Periodic::Unattended-Upgrade to "0": unattended-upgrade does not run`; `apt's configuration does not set APT::Periodic::Unattended-Upgrade: …` |
| look | `APT::Periodic::Enable` reads in apt.systemd.daily's shell as the integer 0 | `apt's configuration sets APT::Periodic::Enable to "0": apt.systemd.daily does nothing` |
| look | the timer is neither waiting nor running | `apt-daily-upgrade.timer does not fire again` |
| look | the unit the timer starts is not loaded | `apt-daily-upgrade.service is masked: apt-daily-upgrade.timer starts no run`, the `LoadState` as systemd names it (`masked`, `not-found`, …) |
| could not tell | no `/var/lib/apt/periodic/upgrade-stamp` | `no run of unattended-upgrade has succeeded on this box yet`, short so that what is older fits after it in 200 runes; its `do` is `systemctl status` of the timer and service, as a box with no run has no log |
| look | the stamp is older than 48 hours, or than the setting's interval and a day, and the timer fired after it or has no firing known | `unattended-upgrade has not succeeded since T` |
| look | no list of the suite, or now past its `Valid-Until` | `apt holds no list of the trixie-security suite`; `the trixie-security list apt holds was made T and was valid until T` |
| could not tell | the list names no `Valid-Until` | `the trixie-security list apt holds was made T and names no date it is valid until` |
| could not tell | the suite's `Release` lists, not empty or only compressed, the `Packages` of an installed package's component and architecture, and apt holds none | `apt holds no trixie-security list of contrib/binary-arm64, of which packages are installed` |
| look | a package moteld found older, at the same installed version, is older still and the stamp has moved since | `unattended-upgrade succeeded at T and left N installed packages older than their version in the trixie-security list: a, b and N more` |
| could not tell | a read failed, and nothing above is a look | `could not read X, Y: <the first error>` |
| ok | otherwise, with nothing older, and the probe's rule (below) finds every list apt holds of the suite, one a mirror, dated at or after the one its source served at this read | `no installed package is older than its version in the trixie-security list; list made T, and its mirror serves none newer; unattended-upgrade last succeeded T` (`and its N mirrors serve none newer`) |
| fact | otherwise, joined by `; `, the names first, then the list and what the probe found, as the client cuts a line at 200 runes | `no installed package is older than its version in the trixie-security list` or `N installed packages are older than their version in the trixie-security list: a, b and N more`; `list made T`, then what the probe found: `, and its mirror serves none newer`; or each of `; deb.debian.org/debian-security has served a newer one, made T` (apt keeps the newer list when a mirror rolls back, so not necessarily at this read), `; 127.0.0.1:8081/sec2 serves one apt does not hold`, `; deb.debian.org/debian-security could not be asked: <why>` (the source an `Err:` line names, with the reason under it, or one an `E:` line is about with no `Err:` line, with that line's, each without a sub-process's preamble, a URI or a quoted repository), `; deb.debian.org/debian-security gave the probe no list`, `; https://deb.debian.org/debian-security shares its list name with another source`; or one of `; its mirror could not be asked: <why>` (a `W:` or `E:` line about no source the run named, apt-get's exit, the unit's job, its answer, or the start), `; its mirror was not asked, as apt's configuration sets Acquire::http::Proxy-Auto-Detect`; then `unattended-upgrade last succeeded T`. A name is cut at 36 bytes and a reason at 36 (60 for `its mirror`), so the clause fits after the names; the journal has apt's lines whole |

A could not tell that is a state, not a failed read, is followed by
what is older and not logged: no stamp lasts until a run succeeds, or
for ever. A run's look carries the tail of unattended-upgrade's log,
which names each package held back; the unit cannot read it.

Older is dpkg's order: an installed package (not `not-installed` or
`config-files`, as `dpkg-query` tells it) whose name and architecture (dpkg's own and `all` as
one) are in the suite's list at a version `dpkg --compare-versions`
puts above it; its component is its `Section:`'s prefix, or main.
apt's resolver is not asked: a hold, a pin, `Default-Release`, another
source's higher version or a dependency no source has each hid an
older package from `apt-get -s` (measured). `dpkg-query`, not the
status file: dpkg writes a change to `/var/lib/dpkg/updates/` first and
folds it into the status file later. Measured on Debian 13, a `dpkg -i`
killed in its unpacking left a new package in the journal alone
(`install reinstreq half-installed`, absent from the status file), so
an install of a version older than the suite's, killed so, was an ok;
an upgrade or a downgrade killed so kept its old version in both.

Which packages a run left is what moteld saw, in memory alone: each
package found older, by name, architecture and installed version, with
the stamp as it stood then. Older still at that version with the stamp
moved, a run succeeded and left it. With no stamp nothing is judged
left. The stamp is read before dpkg's status and judged with it, and
again after the lists for a package first found, so a run that ends
during a read never makes an early look.

Measured on Debian 13 (apt 3.0.4, unattended-upgrades 2.12) with signed
local suites; `apt.systemd.daily` and `unattended-upgrade` read:

- The stamp is touched when unattended-upgrade exits 0. With a held
  update it moved at the run that left it, not at a second firing that
  day, `apt-get update`, `apt-daily.service`, a run by hand or a reboot.
- While a run installed two updates, those older fell 2, 1, 0 as the
  stamp moved; 223 reads across a run gave no early look (third review).
- The comparison named what a run then left (a hold, pins,
  `Default-Release`, a missing dependency) and what it installed; not a
  build above the suite's or a package removed but not purged. On the
  real trixie-security it named the 20 the run's log named.
- Lists are plain, or `.lz4` under `Acquire::GzipIndexes`; `apt-helper
  cat-file` read each as the motel user in 10 ms, with no write or lock
  (`strace`). moteld's first read of all six rows took 35 ms of CPU.
- `Section:` has no prefix in a stock status or two third-party
  repositories; contrib's and non-free's carry theirs.
  trixie-security's `Release` lists non-free's arm64 `Packages` at
  size 0, and apt then stores no file.
- apt.systemd.daily exits at `Enable` `0`, `00` or `" 0"`, not
  `false` or `""`. With `Unattended-Upgrade ""` it ran and installed
  at a firing. A masked service's timer still waits.
- Debian's suite sets `Valid-Until` 7 days after `Date`; Ubuntu
  24.04's names none. `apt-config shell K Key/b` gave `apt_pkg`'s
  `find_b` for 17 values.

### The mirror probe

Where the security row would be a fact, moteld has apt ask the box's
own sources for their lists, as `apt-get update` would, and sets what
each answered beside the lists apt holds. It runs inside the row's
read, at the row's pace, and only for a fact: a look or a could not
tell has no ok to prove. A probe that fails takes the ok away and
nothing more: it makes no look and no could not tell, and is logged at
Warn with apt's lines.

**Why it is confined.** apt's http method and `sqv` parse bytes a
plain-http source sends. Run as moteld, they would hold everything the
motel user holds: the TLS keys, the apps' data, the apps' user manager
and the journal group. So moteld runs none of it. It starts one
`Type=oneshot` transient service per probe, `motel-aptprobe_<nonce>`,
on the motel user's manager, over its private socket
(`/run/user/<uid>/systemd/private`): no grant, no polkit, as liveswap
starts apps ("The shipped mechanism" in DESIGN-threat-model.md). The
connection is godbus's own unix transport, made for each probe:
liveswap's connection (`dialPrivate`, the generic transport) cannot
pass file descriptors, and the unit's stdout and stderr are the write
ends of two pipes moteld reads. Its properties are `probeProperties`
in `probeunit.go`:

- a view of a read-only tmpfs at `/` with `/usr`, the usrmerge links,
  `/etc/apt`, the CA store, sqv's policy (`/etc/crypto-policies`,
  `/var/lib/crypto-config`: without it the probe refused a list the
  host's policy took, or took one it refused, measured), the
  resolver's and the loader's files, `/etc/passwd` and `/etc/group`
  bound back read-only: no
  `/var/lib/motel` but its own state directory, no `/var/lib/liveswap`,
  `/etc/motel`, `/run`, `/var/lib/apt/lists` or `/var/lib/dpkg`;
- `RestrictAddressFamilies=AF_INET AF_INET6`: no `AF_UNIX`, so no bus,
  manager or journal socket even were one in the view;
- `PrivateUsers=`, `PrivatePIDs=`, `PrivateTmp=`, `PrivateDevices=`,
  `PrivateIPC=`, `ProtectProc=invisible`, `ProcSubset=pid`, a read-only
  `/dev/shm`, the `Protect*` set, an empty capability bounding set,
  `NoNewPrivileges=`, `RestrictNamespaces=`, `RestrictSUIDSGID=`,
  `LockPersonality=`, `MemoryDenyWriteExecute=`, liveswap's system call
  filter (`@system-service` less `io_uring_setup`, native ABI only);
- `MemoryMax=128M` with no swap (its tmpfs `/tmp` counts against it),
  `TasksMax=16`, `LimitCORE=0`, `TimeoutStartSec=30s`,
  `TimeoutStopSec=5s`, `KillMode=control-group`,
  `CollectMode=inactive-or-failed`;
- `StateDirectory=motel-apt-probe`: the manager's state directory,
  `/var/lib/motel/.local/state/motel-apt-probe`, the one place it
  writes that outlives it.

Measured on Debian 13.8 (systemd 257, apt 3.0.4) from inside a unit with
these properties: it runs as the motel user with no capability,
`NoNewPrivs: 1` and `Seccomp: 2`; `/var/lib/motel` holds only
`.local/state/motel-apt-probe`, so the TLS keys and every other file
there are `No such file or directory`, and a write there is
`Read-only file system`; `/var/lib/liveswap`, `/etc/motel`, `/run/user`,
`/var/lib/apt/lists` and `/var/lib/dpkg` are not there; `/proc` lists
only its own processes, and the user manager's pid is `No such
process`; an `AF_UNIX` socket is `Address family not supported`, and
with the manager's, the bus's and the journal's sockets bound into the
view each connection still was; a setuid-root program ran as the motel
user; `unshare`, `mount`, `ptrace` and a writable and executable mapping
were refused. It can still: open any IPv4 or IPv6 connection the host
can, loopback and a cloud metadata address included (`IPAddressDeny=`
does nothing on a user manager, measured); read the world-readable
files in its view (the sources and keyrings, the CA store,
`/etc/passwd`); write its own `/tmp` and state directory; and lie in
its answer. A compromised probe can at worst lie to this row, and its
files in the state directory are parsed by the next probe's apt, which
is confined the same way. On the user manager `CapabilityBoundingSet=`
needs `PrivateUsers=`, `ProtectProc=` and `ProcSubset=` need
`PrivatePIDs=`, and `RuntimeMaxSec=` and `IPAddressDeny=` do nothing
(measured), hence the set as it is.

**What runs in it.** `/bin/sh` with `probeScript`, given as
`ExecStartEx` with `no-env-expand` (with plain `ExecStart` the manager
put its environment into the script's `${f##*/}` and `$?`, measured),
and the host's `Acquire::http(s)::Proxy` lines as its one argument
(they hold newlines, which `Environment=` refuses). It writes an
`APT_CONFIG` into its `/tmp` and runs `/usr/bin/apt-get update` under
it, with `LC_ALL=C` and `RES_OPTIONS=timeout:2 attempts:1`. apt reads
`APT_CONFIG` before `/etc/apt/apt.conf.d`, so only there can
`Dir::Etc::Main` and `Dir::Etc::Parts` point away from the host's
configuration, and no hook of the host's runs: run with the host's
configuration, packagekit's, apt-show-versions', pk4's, daptup's and
auto-apt-proxy's hooks ran as the motel user, and `#clear` in an
`APT_CONFIG` file does not stop them (measured). The file points apt at
the host's own sources (`/etc/apt/sources.list` and
`sources.list.d`), so each entry is read as the host's apt reads it,
its key, options and `Enabled:` included; at the state directory for
its lists; at a cache in `/tmp` with no package cache file; and sets
`#clear Acquire::IndexTargets` (each source's `InRelease`, or `Release`,
alone), `APT::Update::Error-Mode "any"` (without it a refused
connection, a name that does not resolve, a silent server and a bad
signature each exit 0), `Acquire::AllowReleaseInfoChange "true"` (a
release's `Suite:` moves at each Debian release),
`Acquire::http(s)::Timeout "10"` and `Acquire::Retries "0"`. A `Proxy-Auto-Detect` (or
`ProxyAutoDetect`) in the host's configuration names a program: set,
the probe is not run, and the row says why. What else of the host's
configuration the probe does not carry (an `auth.conf.d`, which is
root's 0600, a key outside the view) fails that source.

**The answer.** The script writes `exit N` (apt-get's), then frames,
each `file NAME SIZE` and SIZE bytes: apt's stdout, its stderr, then
the first 8 kB of each `*Release` in its lists. moteld takes it only as
the script writes it (`framed`): each frame at most 64 kB, the whole at
most 1 MB, at most 256 lists, a list's name a Release's with no `/`,
and nothing after the last frame; the script's own stderr at most 4 kB;
both read to their end within the unit's 30 s and 10 s more. Past any
bound, or not framed, it is no ok. moteld then reads the host's lists
itself, as the row does.

**The rule**, with S `<VERSION_CODENAME>-security` (`judge`). Only
apt's lines say which source answered: a failed or killed run still
leaves every list it held, stale (measured).

1. The job's result is `done` and apt-get exited 0 or 100.
2. A source is its URI and suite as apt's lines write them, `Hit:`,
   `Get:`, `Ign:` or `Err:` (a `cdrom:` URI holds spaces); its stem is
   apt's name of its lists (`stemOf`, apt's `URItoFileName`). Under
   `Error-Mode any` a failure is an `Err:` line and exit 100: of every
   failure measured (below), each had its `Err:` line, or an `E:` line
   and exit 100, or ended the unit's job. The one failure that is only
   a `W:` line at exit 0 is a sources file apt cannot read, whose
   sources go unasked. So the other lines are not sorted by message: a
   line is about a source when it holds `<URI> <suite> ` or
   `<URI>/dists/<suite>/` of one this run's lines named. A `W:` line
   about one goes to the journal and judges nothing (sqv's `Policy
   will reject signature within a year`, `Conflicting distribution`).
   Any other `W:` line is no ok, and the row names it; so is an `E:`
   line not about a source with an `Err:` line (an expired list after a
   `Hit:`), but apt's summary that index files failed; exit 100 with
   no `Err:` line; and two sources of one stem (apt's name drops the
   scheme, user and password). A `W:` form apt adds later costs an ok,
   and never gives a wrong one.
3. A source an `Err:` line names has failed, even beside a `Hit:`. It
   is set aside only when apt holds a list of its stem whose
   `Codename:` and `Suite:` are not S; else it is no ok, "could not be
   asked".
4. A source with a `Hit:` or `Get:` that has not failed answered. Its
   list is the probe's of its stem (the newer of `InRelease` and
   `Release`). With none, no ok. If that list is S, apt must hold a list
   of the stem dated at or after it: "has served a newer one", or
   "serves one apt does not hold".
5. Every list apt holds of S belongs to a source that answered with a
   list of S. Else no ok: without this a `[trusted=yes]` mirror of S
   answering 404 to both files, which apt-get leaves at exit 0 with
   `Ign:` lines, was an ok (measured).

Measured against apt's lines on Debian 13, each case with the rule's
verdict: the stock sources, a one-line `sources.list`, a security
mirror written `stable-security` or at a path of its own, a second
mirror down at the host's update and serving at the probe's, down at
both, a vendor source answering 404 or not resolving, a `cdrom:` line,
a `file:` source outside the view, a `[trusted=yes]` source with
`Release` alone, a flat one, a `[trusted=yes]` mirror of S refused or
answering 404, an inline `Signed-By:`, a key the host lacks or keeps
outside the view, sqv's policy warning and refusal, `Conflicting
distribution`, a tampered, an unsigned, an expired and a not yet valid
list, a held list past its `Valid-Until`, a resolver or a server that
never answers, one that drips, a redirect, a proxy that refuses, a
source with no `Packages` for this architecture, a
`deb-src` line, an `Enabled: no` entry, a sources file root alone may
read, a user and password in a URI, and a newer list. In each the rule
said what was so; `mirror_test.go` holds the cases.

The lists stay in the state directory between probes, so a probe after
the first is a conditional request to each source. moteld never reads
the directory, and never seeds it from the host's lists: seeded, the
probe sends the host file's mtime as `If-Modified-Since`, and a host
list whose mtime is ahead of a newer file's `Last-Modified` gets a 304,
an ok against a newer mirror (measured). The lock is apt's own `fcntl`
lock in its lists, which keeps two probes apart. A failed or killed
probe leaves its lists as they were, and apt keeps the newer list it
holds when a source serves an older one.

**Bounds.** apt's own, under those options, for all but a server that
keeps sending: 20 s for a silent server (two connects of 10 s), 4 s for
a resolver that does not answer. The manager stops the unit at 30 s
(`probeTimeout`): past apt's bounds, so apt names its own failure, and
half the row's minute, so the reads before it keep theirs. A unit that
outlives moteld (killed while the unit runs) ends at its own bound.

**Costs**, measured with moteld on Debian 13 against the stock sources
(`deb.debian.org`'s trixie, trixie-updates and trixie-security) and one
local mirror: 0.16 s of wall time a probe, 0.25 s for the first; 1.8 kB
in and 1.4 kB out a probe (a 304 from each source), 236 kB in for the
first, the three `InRelease` whole, and after each wipe of the state
directory, which then holds 248 kB; 6.3 to 6.8 MB of memory at its peak
(the same properties under `systemd-run`). The requests are apt's own:
`User-Agent: Debian APT-HTTP/1.3 (3.0.4)`, `Cache-Control: max-age=0`
and `If-Modified-Since`. So moteld makes one request an hour to each
source the box's apt sources name, and one 30 s after each start. Each
probe writes two lines to the motel user's manager's journal
(`Starting motel-aptprobe_…`, `Finished …`), and in most a third,
systemd 257's `Supervising process … which is not our child` (liveswap's
#380); apt's lines go to moteld alone.

Run with moteld on Debian 13, as packaged, and read with `motel box
health`: the real trixie-security was ok at the first probe and at the
next; a local signed mirror of S, held, was ok beside it ("its 2
mirrors"), and when it published a newer list, the fact "has served a
newer one"; a third mirror in the sources the host never updated was
"serves one apt does not hold"; the local mirror stopped, "could not be
asked: Could not connect"; a vendor source answering 404, "could not be
asked: 404 File not found"; a host sqv policy that warned of every
list, ok, and one that refused them, "could not be asked: Signing key
on …". A host `APT::Update::Pre-Invoke`,
`Post-Invoke-Success` and `Post-Invoke` hook that ran at the host's
`apt-get update` ran at no probe.

What the ok does not cover: a mirror that itself lags behind Debian's
security archive; a node of a CDN (`deb.debian.org` is Fastly's) that
serves both the box and the probe an older list than the origin's,
which the ok then calls the newest (the list's `Valid-Until`, seven
days on Debian, bounds it); two mirror nodes, one for apt's run and one
for the probe; a source the host's apt reads that the probe does not
(sources moved from `/etc/apt` by `Dir::Etc::SourceList`, or behind
`mirror+http`), unless apt holds a list of S from it, which rule 5
makes no ok; a source that fails at the probe, set aside by the
`Codename:` of the list apt holds, whose URI and suite now serve S; a
package built locally above the archive's version, which no list
names; a box that lies about itself, or a probe that lies; and anything
no row checks.

The window row is a fact: when the timer fires next (with its random
delay of up to an hour), and the keys by which unattended-upgrade
reboots the box. `Automatic-Reboot-Time` is given to `shutdown -r`,
which reads `hh:mm` in the box's zone, the zone named only then. It
says `apt-daily-upgrade.timer fires next at T` (`fired at T, and its
run is under way`; `waits to fire, at no time of day`; `does not fire
again`), then `; Automatic-Reboot is off`, or `is on`, `, not while a
user is logged in` when `-WithUsers` is false, and `, with no time: as
a run that needs one ends` or `, at shutdown's time "02:00", in the
box's zone`. Any read that fails is could not tell, naming it.

The clock is asked of timedated, not read with `adjtimex(2)`: that
call is in systemd's `@clock` set, and under
`SystemCallFilter=@system-service`, which an operator may add to
moteld's unit as `motel-box-apply.service` has it, the kernel kills
moteld at the read.

Each clock read writes five lines to the system journal (measured by
#727's fourth review): 120 a day, and 1,440 a day while the row says look.

The programs are `/usr/bin/dpkg-query`, `/usr/bin/dpkg`,
`/usr/bin/timedatectl`, `/usr/bin/apt-config` and
`/usr/lib/apt/apt-helper`, by absolute path, with fixed arguments,
`LC_ALL=C` and a 10 s timeout (30 s for apt-helper); the probe's unit
is given 30 s and its answer 10 s more; a read is bounded at a
minute. Files are read through one `fs.FS` at `/`
(a file's ctime by `stat(2)`), the bus with
go-systemd, so the tests fake each read.

## Pace and bounds

The rows are first read 30 s after the start. Then the reader wakes
every minute and reads each row never read, read later than now by the
wall clock (it stepped back), or read longer ago than its pace: an
hour, or 5 minutes for as long as it says look. It keeps no due time,
so a clock step or a pause is met at the next minute. A row is sent as
could not tell once its read is more than 3 hours old by the wall
clock. A request is given the stored rows; it never starts a read. A
read that panics is that row's could not tell, with the panic in the
row and the journal, and moteld goes on.

## Triage

Findings are triaged by the triage skill on its general scales.
boxhealth's examples:

| Axis | Examples |
|---|---|
| **Severity 5** | a row says ok where the box is not; a row read by someone without a `health` grant; the reader writes to the host outside the probe's state directory, or holds moteld's start; the probe reaches what the motel user holds |
| **Severity 4** | a read wedges moteld until a restart |
| **Severity 3** | a look the box does not deserve, trusted; a stale row shown as current |
| **Severity 2** | a could not tell where a read could have told; a row that states true facts where a look was due, its look coming late |
| **Severity 1** | a journal line's or a row's wording |

### Accepted residuals

| Failure | S | O | D | SOD | Fix: size, risk | Why |
|---|---|---|---|---|---|---|
| A reinstall of the running kernel's package, or an older kernel installed, after the boot is a look until the next boot, though a reboot boots the same kernel | 3 | 3 | 1 | 9 | 3, — (naming the kernel the boot loader picks, which the row stopped doing) | under the bar, and red and named: the row names the kernel and that its files changed after the boot (#727's fourth review) |
| A kernel's `modules.order` ctime moved by other than an install (a no-op `chmod`, `chown -R`, a hard link made or removed, `tar --atime-preserve=replace`, `touch -a`) is a look until the next boot | 3 | 5 | 3 | 45 | — (no file time is moved only by an install) | **over the bar: the owner's to accept.** The sentence says the files changed, not that a kernel was installed (#727's fourth review) |
| A step of the clock in the previous boot, ahead at a kernel's install and set right before the reboot, is a look until a boot after the change time | 3 | 2 | 3 | 18 | — (nothing kept says how the clock stood at the install) | under the bar (#727's fourth review) |
| A hardware clock in local time, or none, makes the row could not tell for a boot, for a kernel changed near the boot (local) or for every kernel (none) | 2 | 2 | 1 | 4 | — | under the bar; the row says how far the clock was set (#727's fourth review) |
| The clock set back before a kernel's install, and forward after it (a pause included), each by more than the awake time from the boot to the install, makes the row ok where a reboot waits. The steps need not cancel; the back step can be the boot's correction of a hardware clock that ran ahead, the forward one a later pause | 5 | 2 | 5 | 50 | — (`btime` keeps only the net of the steps, and systemd's time none of them) | **severity 5: the owner's to accept or reject.** Unless unattended-upgrades' hook wrote `/run/reboot-required` (#727's fourth and fifth reviews) |
| `/run/systemd/shutdown/scheduled` unreadable, with `/run/reboot-required` absent, makes the row could not tell without the kernel check: a kernel's look is shown as could not tell | 2 | 3 | 1 | 6 | — | under the bar; red and named (#727's fifth review) |
| `ProcSubset=pid` or `ProtectKernelModules=yes` added to moteld's unit makes the row could not tell at every read | 2 | 5 | 1 | 10 | — (the unit as shipped has neither) | under the bar; a look from `/run/reboot-required` is still said (#727's fourth review) |
| An entry of `/lib/modules` that moteld's account may not search makes the row could not tell at every read | 2 | 5 | 1 | 10 | — (skipping it could hide a kernel: an ok that is wrong) | under the bar; root made it, and the row names it (#727's fourth round, self-review) |
| A moteld not installed from its package makes `moteld_release` could not tell, with a Warn line each hour | 2 | 5 | 1 | 10 | — | under the bar; the box is not as motel ships it (#727's fourth review) |
| A restart of moteld forgets which packages it found older, so a package the runs keep leaving is stated as older, by name, in a fact, and its look comes at the next run that leaves it: a day on the stock timer. Each upgrade of the package restarts moteld. Under `Automatic-Reboot`, the reboot follows the very run whose look it then loses: occurrence 5, an operator's setting (third review) | 2 | 5 | 3 | 30 | 3 (a file in moteld's state directory: written by the reader, read back at start, with its own corrupt, truncated and future cases; about 60 lines) | **over the bar: the owner's to accept.** The row ends correct a run later, so the single-fault rule holds; the fact names the package and when a run last succeeded |
| An `apt update` that fails is a fact, not a look, for up to seven days, until the list is past its `Valid-Until`: the packages said older are those of the list apt holds. It is never an ok while the mirror serves a newer list | 2 | 3 | 1 | 6 | — (apt-daily ends `success` and renews its stamps) | under the bar; the fact names the newer list the mirror serves and when it was made, and the row looks once apt would refuse the list |
| Ubuntu's security list names no `Valid-Until`, so there the row is could not tell at every read, followed by what is older | 2 | 5 | 1 | 10 | — (a bound of the row's own would be a guess) | under the bar; Debian 13 is what motel supports, and the row names why |
| A package an operator's `apt-get update` lists while a run is under way, first found by moteld before the run ends, is taken for one the run left | 3 | 2 | 3 | 18 | 3 | under the bar; apt.systemd.daily's own update cannot run during a run (its daily lock) |
| A box off for two days or more: at the boot the timer's catch-up run is under way, its firing after the stamp, and a read then looks, `has not succeeded since T`, until the read after the run | 2 | 3 | 3 | 18 | 1, 2 (not judging the stamp while the timer runs: a run that hangs would then never look, the fault no stamp's could not tell was made for) | under the bar; the look is true when made, and the read after the run is a fact |
| `Unattended-Upgrade::Update-Days` set: on a day it names not, the run exits 0, the stamp moves, and the row looks, `succeeded at T and left N installed packages older…` | 3 | 5 | 1 | 15 | 3 (reading the days and the weekday); or 2, 2: require unattended-upgrade's own `unattended-upgrades-stamp` to move too, which it moves only having worked out the upgrade set, but also at `--dry-run` and at a run that fails | under the bar; the sentence is true, and the operator set the days it installs nothing; a second stamp is one more file whose meaning is another program's |
| The service's `LoadState` read failing fails the timer's read whole, so the window row, which does not use it, is could not tell too | 2 | 1 | 1 | 2 | 2, 2 (a timer answer without a load state needs the security row to tell unread from masked) | under the bar; red and named (third round) |
| A source of the box's that fails at the probe, and whose `Release` apt does not hold or holds of the suite (a vendor's that answers 404, a `cdrom:` line, a key or a `file:` source outside the probe's view, a source behind `auth.conf.d`), makes the security row never ok while the line stays | 2 | 5 | 1 | 10 | 1, 2 for `cdrom:` alone (it cannot be asked from any box with no disc in) | under the bar; the row names the source and apt's reason (#737's independent review, kept strict on the confined probe) |
| A source behind a redirect is never ok: apt's lines name where it was sent, not the source apt holds the list of | 2 | 2 | 1 | 4 | 3 (following apt's redirect lines) | under the bar; the row names the source (measured on the replaced probe, #737's B9; unchecked on this one) |
| A source whose list name apt quotes otherwise than `stemOf` (an IPv6 literal's brackets, a `cdrom:` label) is never ok | 2 | 1 | 1 | 2 | 2, 2 | under the bar; the row says it gave the probe no list (unchecked against apt) |
| A server or a path on plain http that turns apt's http method or `sqv` (a parser bug) can make that probe, and through its state directory every later one, answer what it likes: an ok where a newer list is served | 5 | 1 | 5 | 25 | — (any probe that parses a server's bytes trusts that parse; root's own `apt-get update` parses the same bytes each day) | **severity 5: accepted** through the owner's choices of 2026-12-13, the confinement and the state directory, made from options that named this ("at worst lies to the one row"; "files a compromised probe wrote are parsed by the next run's apt"). The unit holds it to this row (above); the lie ends when the state directory is removed |
| A moteld restarted while its probe waits on a slow source: the new process's first probe, 30 s on, can find apt's lock held by the old one's unit, which runs to its own 30 s, and the row says its mirror could not be asked until the next read, an hour on | 2 | 2 | 1 | 4 | 2, 2 (stopping the unit when moteld gives up does not reach a process that is gone; waiting on the lock lengthens the read) | under the bar; apt's lock line is in the row (first self-review) |
| The probe has what is left of the row's minute: reads before it that take more than half of it, on a source that is slow too, end the probe's read first, and the row says its mirror could not be asked | 2 | 2 | 1 | 4 | 2, 2 (a budget of its own) | under the bar; the reads before it take well under a second on a box as shipped, and the row names the timeout (first self-review) |
| A program the row runs that forks and hangs leaves its children in moteld's cgroup after the timeout: `runProgram` kills the direct child only, as in #727 | 2 | 2 | 3 | 12 | — | under the bar; dpkg, apt-config and apt-helper do not fork so (third review) |
