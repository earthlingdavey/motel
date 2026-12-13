# boxhealth: the box's own health, read by moteld

moteld reads facts about the host it runs on, each at its own pace, keeps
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
started, a row older than its bound, or for the security and reboot
rows a state no read settles (below); it is never shown as ok. The
window row, and the security and reboot rows where they neither look
nor cannot tell, send a fourth state, `fact`: told and not judged,
printed as neither ok nor look.

| Row | Reads | Look when |
|---|---|---|
| `security_updates` | whether `/usr/bin/unattended-upgrade` is there; the mtime of `/var/lib/apt/periodic/upgrade-stamp`; `APT::Periodic::Unattended-Upgrade` and `APT::Periodic::Enable` by `apt-config shell`; `apt-daily-upgrade.timer`'s `SubState`, `LastTriggerUSec` and `Unit`, and that unit's `LoadState`, on the bus; `Date:` and `Valid-Until:` inside each `/var/lib/apt/lists/*-security_InRelease` (or `_Release` where a mirror serves no `InRelease`) whose `Codename:` or `Suite:` is `<VERSION_CODENAME>-security` (sources.list may name the suite `stable-security`; Ubuntu's `Codename:` is the release's), and the `Packages` files it lists; that list's `*_Packages*` files by `apt-helper cat-file`; `/var/lib/dpkg/status`; `dpkg --compare-versions` | below |
| `reboot` | `/run/reboot-required` (its modification time, the last package's ask) and `.pkgs`; `btime` in `/proc/stat`; the manager's `KernelTimestamp` on the bus; the ctime of each `/lib/modules/*/modules.order`; `/etc/kernel/postinst.d/unattended-upgrades` (its type, mode and md5); `dpkg-query -W -f '${db:Status-Abbrev}|${Package}|${Version}|${db-fsys:Last-Modified}\n${Conffiles}\n'` (each package's state, version and file list's mtime, and the md5 dpkg records of the hook); the running kernel in `/proc/sys/kernel/osrelease`, `dpkg-query -S '*lib/modules/*/modules.order'` (each kernel's package) and `dpkg --compare-versions`; `/run/systemd/shutdown/scheduled` | the file is there, whatever else could not be read; or, where the hook is not verified, a kernel's `modules.order` changed after the boot and its package's file list after it too. Beside the file no kernel is named. A scheduled shutdown is said in every state, first but in an ok. Its states are below |
| `window` | `apt-daily-upgrade.timer`'s `SubState`, `LastTriggerUSec` and `NextElapseUSecRealtime`; `apt-config shell` of `Unattended-Upgrade::Automatic-Reboot/b`, `-WithUsers/b` and `-Time` | never: a fact |
| `moteld_release` | the release this process runs; `dpkg-query -W -f '${db:Status-Abbrev} ${Version}' moteld` | the two differ, or the package's state is not installed (the abbreviation's second letter not `i`) or carries an error flag |
| `clock` | `timedatectl show --property=NTPSynchronized --value`: timedated's "System clock synchronized", systemd's `ntp_synced()` | it says `no` |
| `failed_units` | `ListUnitsFiltered(["failed"])` on the system manager and on the apps' manager (liveswap's connection) | either holds a failed unit; up to two of each named |

### The reboot row

Its ok rests on unattended-upgrades' kernel hook,
`/etc/kernel/postinst.d/unattended-upgrades`, which touches
`/run/reboot-required` and adds the package to `.pkgs` at each kernel
install. `/run` is emptied at a boot, so with the hook in place the
file's absence says no kernel install asked for a reboot since the
boot. The hook is verified, not assumed: a regular file, executable
(run-parts skips one that is not), and of the md5 that dpkg records
for it among the conffiles of the `unattended-upgrades`
paragraph, whatever that package's state (removed but not purged, `rc`,
the hook stays and runs). What is compared is what is on disk, never a
time. The owner chose this ok, after a second opinion, on 2026-12-13.

| State | When | Says |
|---|---|---|
| look | `/run/reboot-required` is there | `a reboot waits: /run/reboot-required (T) for a, b` |
| could not tell | a read failed: the file, the schedule, the boot's two clocks, `/lib/modules`, the hook or dpkg-query | `could not read X: <error>` |
| fact | `/lib/modules` holds no kernel (a container, a kernel booted directly), on any box | `/lib/modules holds no kernel, and there is no /run/reboot-required` |
| could not tell | a package not fully installed: `half-installed`, `unpacked` or `half-configured` (`H`, `U`, `F`), or `reinstreq` (`R`), on any box | `a reboot may wait: a kernel asks for one only as its install ends, and dpkg has not finished N packages (a, b)`, with `dpkg --audit` |
| could not tell | a package not fully installed, its kernel's files changed after the boot or not, on any box | as above: the unfinished install is the cause named. Without the hook a reboot does not end it: an install left `iU` is still named after it, where a fact would say nothing changed (the third independent review) |
| look | the hook not verified, every install finished, a kernel's files changed after the boot, and its package's file list written after it too (below) | `a reboot waits: dpkg unpacked X after the boot at T` |
| could not tell | the hook not verified, every install finished, and a kernel's files changed after the boot, but none of their packages' file lists written since | `a reboot may wait: dpkg unpacked no kernel's package since the boot at T, but in /lib/modules, X changed after it`, with the command that shows the running kernel and each `modules.order`'s ctime |
| could not tell | the hook not verified, every install finished, and a kernel whose `modules.order` no package holds changed after the boot | `a reboot may wait: in /lib/modules, a kernel no package holds changed after the boot at T: X`, with the same command |
| could not tell | the hook not verified, every install finished, and a kernel's files changed after the boot, its package's file list written within the boot's two clocks (below), or of no time dpkg gives | `a reboot may wait: the wall clock was set by D since the boot at T, and dpkg unpacked within that the package of a kernel changed after it: X`, or `… in /lib/modules, a kernel whose package dpkg gives no unpack time for changed after the boot at T: X`, with the same command |
| could not tell | the hook verified, every install finished, and a kernel's files changed after the boot | `a reboot may wait: there is no /run/reboot-required, but after the boot at T, in /lib/modules, X changed`, with the command that shows the running kernel and each `modules.order`'s ctime |
| could not tell | a kernel changed between the boot's two clocks (below), on any box | `a reboot may wait: the wall clock was set by D since the boot at T; changed within that: X` |
| fact | the hook not verified, every install finished, and no kernel changed after the boot | why, then what was read: `nothing for run-parts at /etc/kernel/postinst.d/unattended-upgrades` (no file, or a link to none), `… is not executable`, `… is not a regular file`, `… differs from dpkg's md5` or `dpkg records no md5 of …`; `; none of the N kernels changed after the boot at T` |
| could not tell | the hook verified, nothing above, and the running kernel's package not above every other kernel's: the running kernel not in `/lib/modules`, a kernel whose `modules.order` no package holds, or another kernel's package not below the running kernel's by `dpkg --compare-versions` (a later version, or the same: another flavour) | `a reboot may wait: the running kernel's package, K (V), is not above that of K2 (V2)`, `… the running kernel, K, is not in /lib/modules`, or `… no package holds K's modules.order, so its version is not known`, with `uname -r; dpkg -l 'linux-image-*'` |
| ok | the hook verified, no file, no kernel changed after or within the boot, every package's install finished, and every other kernel's package below the running kernel's | `there is no /run/reboot-required, and in /lib/modules none of the N kernels changed since the boot at T` |

A box can run an older kernel than one installed: a one-time choice
(`grub-reboot`), a default saved, or GRUB's fallback after a boot that
failed. No file waits then, and no kernel's files changed since the
boot, but a reboot brings up the later kernel. So the ok also asks
that every other kernel's package be below the running kernel's (by
`/proc/sys/kernel/osrelease`, the name of its directory in
`/lib/modules`) in dpkg's own order, `dpkg --compare-versions`. The
boot loader is not read, and no kernel names are ordered by the row:
dpkg's order of the packages stands in for the boot loader's choice.
GRUB's default is the first of `/boot/vmlinuz-*` by `version_sort -r`
of the names (`/etc/grub.d/10_linux`), not by package. Two flavours of
one version (`-cloud-arm64` and `-rt-arm64`, both `6.12.118-1`) dpkg
ranks equal, and GRUB may put either first: a package not below, not
only a later one, takes the ok away (the second independent review,
measured). What still holds the ok wrongly is a kernel whose package
dpkg ranks below the running one's while GRUB's order of the names
puts it first, as a vendor's package versioned apart from its kernel;
the owner accepted that on 2026-12-13 (Accepted residuals). This can
only take the ok away, to a could not tell, never give a look: an
operator who boots an older kernel on purpose sees could not tell for
as long as the later one is installed.

The ok covers kernels alone. Of the Debian 13 cloud image's packages
only `dbus` also writes the file; libc6, systemd and openssl, which a
reboot also brings in, write none, and the ok says nothing of them.

A kernel package's postinst (Debian 13, read) runs `depmod`, then
`linux-run-hooks image postinst`, which runs `run-parts --report
--exit-on-error` over `/etc/kernel/postinst.d` and then
`/usr/share/kernel/postinst.d`. A hook sorted before
`unattended-upgrades` (`dkms`, `initramfs-tools`) that fails stops the
rest, and a dpkg stopped between unpacking a kernel (which sets its
`modules.order`'s ctime) and configuring it never runs the hooks.
Either leaves the package short of installed, so no ok is said while
any package is: that closes the path without a clock. Without the
hook the unfinished package is the cause named too, before the
kernels' files: a reboot does not end an install, and dpkg killed after
a kernel's files and before its file list leaves the files after the
boot and the list before it (the third independent review, measured).
dpkg-query is
asked, not `/var/lib/dpkg/status` read: dpkg writes each change to
`/var/lib/dpkg/updates/` first and folds it into the status file at a
checkpoint or as it exits, so a dpkg killed leaves it in the journal
alone until dpkg next runs. dpkg-query reads both. Every package counts, not only those with files under
`/lib/modules` or `/boot`: a package killed in its first unpacking has
no file list in `/var/lib/dpkg/info` to tell by. `triggers-awaited` and
`triggers-pending` come after the postinst has run, the hook with it,
and do not count.

Measured on Debian 13 in a container with systemd (unattended-upgrades
2.12, the kernels `linux-image-6.12.1xx+deb13-cloud-arm64`), the
status read by the motel user:

- Stock, the hook is `-rwxr-xr-x root root`, md5
  `21f0ac567d9738d1a017fc16e0150a35`, as `Conffiles:` records it.
  `chmod -x` keeps the md5; a line added changes it. Removed, not
  purged, the package is `deinstall ok config-files` and keeps the
  `Conffiles:` line and the hook, and a kernel installed then writes
  the file. `/var/lib/dpkg/status` is `0644`, and the motel user runs
  `dpkg-query`.
- A kernel installed alone by `apt-get install` writes the file and
  `.pkgs`, which names the kernel's package. With the hook
  `chmod -x`, `dpkg-reconfigure` of a kernel writes none; with `+x`
  again it does.
- With `/etc/kernel/postinst.d/00fail` exiting 1, `apt-get install` of a
  kernel exits 100, no file is written, and its status is `install ok
  half-configured` (`iF`). Its `modules.order`'s ctime was set.
  With `00fail` removed, `dpkg --configure -a` writes the file.
- `dpkg --unpack` of a kernel's `.deb` leaves `install ok unpacked`
  (`iU`), its `modules.order`'s ctime set and no file; `dpkg
  --configure -a` then writes it.
- `dpkg-query -S '*lib/modules/*/modules.order'` names each kernel's
  package in one call (8 ms, as the motel user): Debian 13's packages
  list `/usr/lib/modules/…`, so the path under `/lib` alone is held by
  none. A `-dbg` package's copy is under `/usr/lib/debug/lib/modules`.
  A path no package holds is not printed, and with none it exits 1.
  `/proc/sys/kernel/osrelease` is the running kernel's directory name.
- dpkg killed (`SIGKILL`) in a kernel's first unpacking: `install
  reinstreq half-installed` is in `/var/lib/dpkg/updates/0000` alone,
  the status file has no paragraph of the package, and its
  `/lib/modules` directory no `modules.order` yet. Read from the status
  file the row said ok (the first self-review's finding); `dpkg-query`
  answers `iHR`, and the row says could not tell naming the package.

The row's check of the kernels' files compares no kernel names: it
asks whether a kernel's files changed after the boot, so a flavour
does not matter, and a package upgraded under its own name is seen. It
can only take an ok away.
Measured on Debian 13 in a container (#727): unpacking a `linux-image`
package sets its `modules.order`'s ctime (its mtime is the build's);
`depmod`, `update-initramfs -u` and a DKMS module's install leave it
as it was; a removed kernel (`rc`) keeps its directory and
`modules.dep`, but not `modules.order`. A reinstall of the running
kernel's package, or an older kernel installed, writes the file, and
without the hook is a look until the next boot.
A ctime moves for more than an install. Measured by #727's fourth
review: a `chmod` that changes nothing, `chown -R`, making or removing a
hard link to the file, `tar --atime-preserve=replace` reading it, and
`touch -a`. Each is a could not tell until the next boot where the hook
is verified, and the row says the kernel's files changed, not that it
was installed. Where the hook is not verified, the row asks dpkg as
well.

Without the hook verified, a kernel's files changed after the boot is a
look only when its package's `db-fsys:Last-Modified` is after the boot
too; otherwise it is could not tell. The owner chose this on
2026-12-13. The field (`dpkg-query`, since dpkg 1.19.3) is the mtime of
the package's file list, `/var/lib/dpkg/info/<package>.list`, in whole
seconds, and nothing more: dpkg writes the list as it unpacks the
package, after the package's files, and also as it removes the package
(an `rc` package keeps a list of its directories) or as another
package takes one of its files over (`Replaces`); a `touch` moves it
too. The row takes each kernel's package from `dpkg-query -S`, and the
field from the query it already makes of every package. Its time is
placed against the boot as the files' time is: after the span's later
edge it is after the boot; within the span of two clocks apart, 2 s
included, it is could not tell; with the two clocks agreeing, one in
the boot's own second is not after it. A kernel that no package holds
is could not tell, named. This can only take a look away: no ok comes
of it, and with the hook verified the field is not read.

Measured on Debian 13 (dpkg 1.22.22, arm64) in a container with
systemd, `/usr/lib/modules` and `/var/lib/dpkg` on ext4, the hook moved
aside, with four real kernel packages:

- Every unpack set the kernel's `modules.order` ctime and its
  package's field in the same second, 8 of 8: two first installs,
  `apt-get install --reinstall`, a revision upgrade by `dpkg -i`, `dpkg
  --unpack` of a new kernel and of the installed one over itself, an
  `apt-get install` of a kernel left `rc`, and an unpack under
  `strace`, which showed the list renamed into place 69 ms after
  `modules.order`.
- Every no-op that moved the ctime left the field as it was: a `chmod`
  that changes nothing, `chown -R`, a hard link made and one removed,
  `tar --atime-preserve=replace` reading the contents, `touch -a`, a
  `cp -a` or `rsync -a -I` restore of the kernel's directory over
  itself, and a `tar -xp` restore of `/var/lib/dpkg` followed by a
  `chmod`. The row said could not tell for each.
- Neither moved for `dpkg --configure`, `dpkg-reconfigure` of a kernel,
  triggers, `update-initramfs -u -k all`, `depmod -a`, an unrelated
  install or removal, `apt-get autoremove`, or another kernel removed.
- The field moved alone for a `touch` of the list, a `cp -r` restore of
  `/var/lib/dpkg` (every package's), and another package taking a file
  over from the kernel's with `Replaces`. Each is a false look only
  with a no-op on the kernel's files after the boot as well.
- A package `dpkg-query -S` finds has a list, so its field is never
  empty; a package whose list is gone has an empty field, and `-S`
  cannot find its files either. The field was the list's mtime for 289
  of 289 packages.
- The motel user reads it under moteld's sandbox. It adds one `stat` of
  each list to the query: about 0.4 ms over 289 packages. Every act
  above that moved either value needs root.
An entry of `/lib/modules` that is a link to a directory is a kernel;
one that is not a directory once followed, or a link that loops, is
not. One moteld may not search is could not tell: skipping it could
hide a kernel.

The independent review's first round, run again (the container's
running kernel is the host's, 6.12.118): with 6.12.121 installed and
the boot after every ctime, could not tell naming both and their
versions; 6.12.121 removed, ok; 6.12.117 beside it, ok. A kernel left
`iF` by `00fail`, `iU` by `dpkg --unpack`, or `iHR` by a dpkg killed,
its files changed after the real boot: could not tell naming the
package, with `dpkg --audit`.

Run with the real row as the motel user on Debian 13 in a container,
the boot placed by a time namespace where said: stock, the boot after
every kernel, ok; a kernel then installed, look from the file; the hook
`chmod -x` or removed, a fact naming why, and a look with the kernels
after the boot; a no-op `chmod` on a `modules.order`, could not tell;
`00fail` and a kernel installed, could not tell from the ctime, and
with the boot placed after its unpacking, could not tell naming the
package; then `dpkg --configure -a`, look; the hook edited, a fact;
the package `rc`, ok; dpkg killed in a kernel's first unpacking, could
not tell naming the package.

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
When the two agree within 2 s, a kernel changed after the boot is
changed after it (a look, or could not tell with the hook). When they
are apart, a kernel changed after the later is changed after the boot,
one changed between them, 2 s included, is could not tell (the row says
a reboot may wait, how far the clock was set, and names the kernel;
its command shows the running kernel and each `modules.order`'s ctime),
and one changed before
the earlier is not changed. A sentence quotes systemd's boot time when it is
set. If the bus cannot be read the row is could not tell: without
systemd's time nothing bounds how far `btime` has moved, so an ok could
be wrong. Run with the real reader in a time namespace, which moves
`btime` and not file times or `KernelTimestamp` (#727's fourth round,
both directions): a kernel changed between the two was could not tell,
one after both a look, and one before both ok.

What the guard leaves:

- A step of the clock in the previous boot. A kernel installed while
  the clock was ahead keeps a change time later than the true one, and
  is a look (could not tell with the hook) until a boot after that
  time.
- A hardware clock kept in local time: systemd takes its time before it
  warps the clock to UTC, so the two differ by the zone's offset, and a
  kernel changed within that of the boot is could not tell for the
  whole boot. A box with no hardware clock (a Raspberry Pi) has a
  `KernelTimestamp` near 1970 or the build date: every kernel is could
  not tell. Neither was measured.
- A step back before a kernel's install and a step forward after it,
  each longer than the awake time from the boot to the install. The
  steps need not cancel, and the two clocks may end apart: the change
  time is before both. The step back can be the boot's correction of a
  hardware clock that ran ahead (systemd's time is taken before it),
  the step forward a later pause of the VM. Without the hook verified
  the row then says a fact, never ok. With it, the install wrote the
  file, so the row says ok only if, besides the steps, the install
  went past the hook: the file removed by hand, the hook missing or
  not executable at the install and put back since, or a kernel put in
  place by other than a package's postinst.

`ProcSubset=pid` hides `/proc/stat`, `ProtectKernelModules=yes` hides
`/lib/modules`: added to moteld's unit, as `SystemCallFilter=` may be,
either makes the row could not tell at every read, unless
`/run/reboot-required` is there. So does an operator's hook made
unreadable to the motel user, or a `dpkg-query` that fails.

### The security row and the window

The security row says three things: when unattended-upgrade last
succeeded (the upgrade stamp, with the setting and the timer that make
it run), whether apt holds a security list it may still use (the dates
inside it), and which installed packages are older than their version
in that list. It has no ok: its ok could only mean that nothing was
found, and the owner will not have that said as ok. Its states, in full:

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
| fact | otherwise, joined by `; `, the names first, as the client cuts a line at 200 runes | `no installed package is older than its version in the trixie-security list` or `N installed packages are older than their version in the trixie-security list: a, b and N more`; `unattended-upgrade last succeeded T`; `trixie-security list made T` |

A could not tell that is a state, not a failed read, is followed by
what is older and not logged: no stamp lasts until a run succeeds, or
for ever. A run's look carries the tail of unattended-upgrade's log,
which names each package held back; the unit cannot read it.

Older is dpkg's order: an installed package (not `not-installed` or
`config-files`) whose name and architecture (dpkg's own and `all` as
one) are in the suite's list at a version `dpkg --compare-versions`
puts above it; its component is its `Section:`'s prefix, or main.
apt's resolver is not asked: a hold, a pin, `Default-Release`, another
source's higher version or a dependency no source has each hid an
older package from `apt-get -s` (measured).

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
`LC_ALL=C` and a 10 s timeout (30 s for apt-helper); a
read is bounded at a minute. Files are read through one `fs.FS` at `/`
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
| **Severity 5** | a row says ok where the box is not; a row read by someone without a `health` grant; the reader writes to the host, or holds moteld's start |
| **Severity 4** | a read wedges moteld until a restart |
| **Severity 3** | a look the box does not deserve, trusted; a stale row shown as current |
| **Severity 2** | a could not tell where a read could have told; a row that states true facts where a look was due, its look coming late |
| **Severity 1** | a journal line's or a row's wording |

### Accepted residuals

| Failure | S | O | D | SOD | Fix: size, risk | Why |
|---|---|---|---|---|---|---|
| A reinstall of the running kernel's package, or an older kernel installed, after the boot is a look until the next boot, though a reboot boots the same kernel: from the file the hook writes, or without the hook from the kernel's files and its package's file list | 3 | 3 | 1 | 9 | 3, — (naming the kernel the boot loader picks, which the row stopped doing) | under the bar, and red and named: the row names the file's packages, or the kernel and that dpkg unpacked it after the boot (#727's fourth review) |
| A kernel's `modules.order` ctime moved by other than an install (a no-op `chmod`, `chown -R`, a hard link made or removed, a `tar` that reads the files, `touch -a`, a `cp -a` or `rsync -a -I` restore) is could not tell until the next boot: with the hook verified, or without it and the package's file list not written since the boot | 2 | 5 | 1 | 10 | — | under the bar; red and named: no /run/reboot-required, or dpkg unpacked no kernel's package, and the kernel's files changed after the boot. Without the hook this was a look (3, 5, 3: 45) until the owner chose dpkg's field, 2026-12-13 |
| Without the hook verified, a kernel installed with no package (`make modules_install`, a vendor's tarball) after the boot is could not tell where a look is due, until the next boot | 2 | 5 | 1 | 10 | — (the owner's choice: a kernel no package holds is could not tell, as a `chmod` of one would be) | under the bar: an operator's act, so occurrence 5; red and named, the kernel with it. Worse than before the field, which said look (measured) |
| Without the hook verified, `/var/lib/dpkg` restored from a backup taken before a kernel install made after the boot is could not tell where a look is due, until the next boot: no package holds the kernel any more | 2 | 1 | 1 | 2 | — | under the bar; red and named. Worse than before the field (measured). It needs root, and the restore undoes dpkg's own record of the install |
| Without the hook verified, a kernel's package's file list written after the boot by other than an unpack (a `touch` of it; `/var/lib/dpkg` restored by a copy that does not keep times, which moves every package's) and a no-op on the kernel's files after the boot too, is a look until the next boot | 3 | 1 | 3 | 9 | 3, 2 (reading dpkg.log's `status unpacked` lines, which logrotate rotates monthly) | under the bar: a false look, as before the field. dpkg's own state, which only root writes, is no longer as dpkg wrote it, and the kernel's files are changed as well (measured) |
| Without the hook verified, another package taking a file over from a kernel's package (`Replaces`) after the boot, which writes the kernel package's file list, and a no-op on the kernel's files after the boot too, is a look until the next boot | 3 | 2 | 3 | 18 | 3, 2 (as above) | under the bar: a false look, as before the field; two independent conditions, a package that replaces a kernel's file and a no-op after the boot (measured) |
| Without the hook verified, two clocks agreeing, a kernel's package unpacked in the boot's own second is could not tell, not a look | 2 | 1 | 1 | 2 | — (the field is in whole seconds) | under the bar; red and named. No package is unpacked in the first second of a boot |
| With the hook verified, a kernel install the hook did not see (the file removed by hand; the hook missing or not executable at the install and put back since; a kernel put in place by other than a package's postinst) is could not tell, not a look, until the next boot | 2 | 5 | 1 | 10 | — (nothing on disk tells such an install from a `chmod`) | under the bar; red and named, the kernel with it |
| A package not fully installed, any package, makes the row could not tell on any box, for as long as it stays so; and a read during an apt run that unpacks one, for the hour to the next read | 2 | 5 | 1 | 10 | 2, 2 (only packages with files under `/lib/modules` or `/boot`: a package killed in its first unpacking has no file list to tell by, so a kernel could pass) | under the bar; red and named, with `dpkg --audit` |
| Without the hook verified, any package not fully installed (an `nginx` left `iF` by a failed postinst) is named first, and hides the look for a kernel dpkg unpacked after the boot: could not tell, naming the other package, until that package is finished | 2 | 3 | 3 | 18 | 2, 2 (`unpackedSince` first on a box without the hook, a found unpack winning; or the early case limited to the packages of the kernels changed) | under the bar; red and named, a true unfinished package with `dpkg --audit`, so the single-fault criterion holds. Brought in by naming an unfinished kernel install first on any box (the third independent review); accepted by the coordinator, 2026-12-13 |
| A step of the clock in the previous boot, ahead at a kernel's install and set right before the reboot, is a look (could not tell with the hook) until a boot after the change time | 3 | 2 | 3 | 18 | — (nothing kept says how the clock stood at the install) | under the bar (#727's fourth review) |
| A hardware clock in local time, or none, makes the row could not tell for a boot, for a kernel changed near the boot (local) or for every kernel (none) | 2 | 2 | 1 | 4 | — | under the bar; the row says how far the clock was set (#727's fourth review) |
| A kernel whose package's version orders below the running kernel's while the boot loader would pick it (a vendor's package versioned apart from its kernel, under a GRUB that orders by the kernel's name), installed past the hook or with the file gone, and the box booted the older since (a one-time choice, GRUB's fallback): ok where a reboot brings it up | 5 | 2 | 5 | 50 | — (reading the boot loader's choice, which #727's rounds found faults in at every reading) | **severity 5: accepted by the owner, 2026-12-13.** It is the same class as a local build above the archive: the box's own package manager ranks the running kernel newest. A kernel the boot loader picks by default is booted at the next boot, so the box must also have booted another (the independent review's first round) |
| An operator who boots an older kernel on purpose (a saved default, `GRUB_DEFAULT` naming an entry), or keeps two flavours of one version installed, sees could not tell for as long as the other kernel's package is installed | 2 | 5 | 1 | 10 | — | under the bar; red and named, the two kernels and their versions with it |
| A kernel no package holds (built by hand, a directory linked in, a container's host kernel among installed ones) makes the row could not tell on a box with the hook | 2 | 5 | 1 | 10 | — (its version is not known, and names are not ordered) | under the bar; red and named |
| With the hook verified, the clock set back before a kernel's install and forward after it (a pause included), each by more than the awake time from the boot to the install, and the install past the hook (the file removed by hand; the hook missing or not executable at the install and put back since; a kernel put in place by other than a package's postinst), makes the row ok where a reboot waits. Without the hook verified the row says a fact, not ok | 5 | 1 | 5 | 25 | — (`btime` keeps only the net of the steps, and systemd's time none of them; no record of the file's removal is kept) | **severity 5: accepted by the owner, 2026-12-13.** It needs root to bypass the hook (removing the file, a kernel put in place by hand) and two clock steps besides. Of #727's row (5, 2, 5: 50) the hook leaves only the installs it did not see: an install whose hooks stopped before it, or dpkg stopped before them, leaves its package unfinished, and no ok is said (#727's fourth and fifth reviews; this change) |
| `/run/systemd/shutdown/scheduled` unreadable, with `/run/reboot-required` absent, makes the row could not tell without the kernel check: a kernel's look is shown as could not tell | 2 | 3 | 1 | 6 | — | under the bar; red and named (#727's fifth review) |
| The hook unreadable to the motel user, or `dpkg-query` failing, makes the row could not tell, naming the failed read, before the kernel check: a kernel changed after the boot, a look where the hook is not verified, is shown as could not tell | 2 | 3 | 1 | 6 | 2, 2 (a branch that takes a failed read for an unverified hook when a kernel changed) | under the bar; red and named, as the unreadable schedule above (this change's second self-review) |
| `ProcSubset=pid` or `ProtectKernelModules=yes` added to moteld's unit makes the row could not tell at every read | 2 | 5 | 1 | 10 | — (the unit as shipped has neither) | under the bar; a look from `/run/reboot-required` is still said (#727's fourth review) |
| An entry of `/lib/modules` that moteld's account may not search makes the row could not tell at every read | 2 | 5 | 1 | 10 | — (skipping it could hide a kernel: an ok that is wrong) | under the bar; root made it, and the row names it (#727's fourth round, self-review) |
| A moteld not installed from its package makes `moteld_release` could not tell, with a Warn line each hour | 2 | 5 | 1 | 10 | — | under the bar; the box is not as motel ships it (#727's fourth review) |
| A restart of moteld forgets which packages it found older, so a package the runs keep leaving is stated as older, by name, in a fact, and its look comes at the next run that leaves it: a day on the stock timer. Each upgrade of the package restarts moteld. Under `Automatic-Reboot`, the reboot follows the very run whose look it then loses: occurrence 5, an operator's setting (third review) | 2 | 5 | 3 | 30 | 3 (a file in moteld's state directory: written by the reader, read back at start, with its own corrupt, truncated and future cases; about 60 lines) | **over the bar: the owner's to accept.** The row ends correct a run later, so the single-fault rule holds; the fact names the package and when a run last succeeded |
| An `apt update` that fails is a fact for up to seven days, until the list is past its `Valid-Until`: the packages said older are those of the list apt holds | 2 | 3 | 3 | 18 | — (apt-daily ends `success` and renews its stamps; no read tells sooner) | under the bar; the fact prints the list's date, and the row looks once apt would refuse the list |
| Ubuntu's security list names no `Valid-Until`, so there the row is could not tell at every read, followed by what is older | 2 | 5 | 1 | 10 | — (a bound of the row's own would be a guess) | under the bar; Debian 13 is what motel supports, and the row names why |
| A package an operator's `apt-get update` lists while a run is under way, first found by moteld before the run ends, is taken for one the run left | 3 | 2 | 3 | 18 | 3 | under the bar; apt.systemd.daily's own update cannot run during a run (its daily lock) |
| A box off for two days or more: at the boot the timer's catch-up run is under way, its firing after the stamp, and a read then looks, `has not succeeded since T`, until the read after the run | 2 | 3 | 3 | 18 | 1, 2 (not judging the stamp while the timer runs: a run that hangs would then never look, the fault no stamp's could not tell was made for) | under the bar; the look is true when made, and the read after the run is a fact |
| `Unattended-Upgrade::Update-Days` set: on a day it names not, the run exits 0, the stamp moves, and the row looks, `succeeded at T and left N installed packages older…` | 3 | 5 | 1 | 15 | 3 (reading the days and the weekday); or 2, 2: require unattended-upgrade's own `unattended-upgrades-stamp` to move too, which it moves only having worked out the upgrade set, but also at `--dry-run` and at a run that fails | under the bar; the sentence is true, and the operator set the days it installs nothing; a second stamp is one more file whose meaning is another program's |
| The service's `LoadState` read failing fails the timer's read whole, so the window row, which does not use it, is could not tell too | 2 | 1 | 1 | 2 | 2, 2 (a timer answer without a load state needs the security row to tell unread from masked) | under the bar; red and named (third round) |
| A program the row runs that forks and hangs leaves its children in moteld's cgroup after the timeout: `runProgram` kills the direct child only, as in #727 | 2 | 2 | 3 | 12 | — | under the bar; dpkg, apt-config and apt-helper do not fork so (third review) |
