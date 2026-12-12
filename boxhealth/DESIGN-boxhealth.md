# boxhealth: the box's own health, read by moteld

moteld reads facts about the host it runs on, each on a timer, keeps
what it found in memory, and serves it at `GET /_motel/health` to a
person with a `health` grant (liveswap/access/DESIGN-access.md;
docs/people.md, "What a health reader reads"). `motel box health`
prints it. The reader writes nothing to the host.

The reader runs inside moteld, as the motel user, under the unit's
sandbox as shipped. No privilege, unit, group or helper was added for
it. It is not part of notify and raises no alert.
`cmd/moteld/health.go` installs it in liveswap
(`liveswap.SetHealthSource`), and liveswap starts it at its app's first
`Start` in the process, so `moteld validate` never reads the host.

## The rows

Each row is `ok`, `look` or `could_not_tell`, with when it was read.
A look carries one command to run on the box (the row's code holds
it); the client prints it and runs nothing. A could not tell is a read that failed (its error in the
row and in moteld's journal, at Warn), a row not read yet since moteld
started, or a row older than its bound; it is never shown as ok. The
wire has a fourth state, `fact`, for a row told and not judged, which
the client prints as neither ok nor look; none of these rows is one.

| Row | Reads | Look when |
|---|---|---|
| `reboot` | `/run/reboot-required` (its modification time, the last package's ask) and `.pkgs`; `btime` in `/proc/stat`; the ctime of each `/lib/modules/*/modules.order`; `/run/systemd/shutdown/scheduled` | the file is there, or a kernel's `modules.order` changed after the boot. Beside the file no kernel is named. A scheduled shutdown is said in either state, first in a look |
| `moteld_release` | the release this process runs; `dpkg-query -W -f '${db:Status-Abbrev} ${Version}' moteld` | the two differ, or the package's state is not installed (the abbreviation's second letter not `i`) or carries an error flag |
| `clock` | `timedatectl show --property=NTPSynchronized --value`: timedated's "System clock synchronized", systemd's `ntp_synced()` | it says `no` |
| `failed_units` | `ListUnitsFiltered(["failed"])` on the system manager and on the apps' manager (liveswap's connection) | either holds a failed unit; up to two of each named |

The reboot row compares no kernel names: it asks whether a kernel was
installed after the boot, so the boot loader's order, a pinned entry or
a flavour does not matter, and a package upgraded under its own name is
seen.
Measured on Debian 13 in a container (#727): unpacking a `linux-image`
package sets its `modules.order`'s ctime (its mtime is the build's);
`depmod`, `update-initramfs -u` and a DKMS module's install leave it
as it was; a removed kernel (`rc`) keeps its directory and
`modules.dep`, but not `modules.order`. A reinstall of the running
kernel's package, or an older kernel installed, is a look until the next
boot. unattended-upgrades' hook, `/etc/kernel/postinst.d/unattended-upgrades`,
writes `/run/reboot-required` at every kernel install; without it a
kernel package writes no file.

`btime` is the wall clock now less the time since the boot (Linux's
`getboottime64`, read in its source, not measured), so a step of the
wall clock moves it. A kernel installed after the boot and before a
forward step longer than the time between them is not seen by the
kernel check; one installed shortly before the boot is a look after a
backward step.

The clock is asked of timedated, not read with `adjtimex(2)`: that
call is in systemd's `@clock` set, and under
`SystemCallFilter=@system-service`, which an operator may add to
moteld's unit as `motel-box-apply.service` has it, the kernel kills
moteld at the read.

The programs are `/usr/bin/dpkg-query` and `/usr/bin/timedatectl`, by
absolute path, with fixed arguments, `LC_ALL=C` and a 10 s timeout; a
read is bounded at a minute. Files are read through one `fs.FS` at `/`
(a file's ctime by `stat(2)`), the bus with
go-systemd, so the tests fake each read.

## Timers and bounds

The rows are first read 30 s after the start. Then the reader wakes
every minute and reads each row never read, read later than now by the
wall clock (it stepped back), or read longer ago than its pace: an
hour, or 5 minutes for as long as it says look. It keeps no due time,
so a clock step or a pause is met at the next minute. A row is sent as
could not tell once its read is more than 3 hours old by the wall
clock. A request is given the stored rows; it never starts a read.

## Triage

Findings are triaged by the triage skill on its general scales.
boxhealth's examples:

| Axis | Examples |
|---|---|
| **Severity 5** | a row says ok where the box is not; a row read by someone without a `health` grant; the reader writes to the host, or holds moteld's start |
| **Severity 4** | a read wedges moteld until a restart |
| **Severity 3** | a look the box does not deserve, trusted; a stale row shown as current |
| **Severity 2** | a could not tell where a read could have told |
| **Severity 1** | a journal line's or a row's wording |

### Accepted residuals

| Failure | S | O | D | SOD | Fix: size, risk | Why |
|---|---|---|---|---|---|---|
| A reinstall of the running kernel's package, or an older kernel installed, after the boot is a look until the next boot, though a reboot boots the same kernel | 3 | 3 | 1 | 9 | 3, — (naming the kernel the boot loader picks, which the row stopped doing) | under the bar, and red and named: the row names the kernel and that it was installed after the boot (#727's fourth review) |
| With `/run/reboot-required` there, a later read of the row that fails (the boot time, `/lib/modules`, the shutdown schedule) makes the row could not tell, not look: the reboot the file asks for is not said | 2 | 5 | 1 | 10 | 2, 2 (a state for the first failure, and a branch letting the file win) | under the bar; the row is not ok, and the failure is in it and in moteld's journal at Warn (#727's review) |
