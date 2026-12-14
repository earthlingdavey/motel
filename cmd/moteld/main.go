// Command moteld is the smallhours app server: Caddy with
// zero-downtime app deploys (liveswap), rate-limit hint enforcement
// (penaltybox), backups (the declaration's gate and the box's backups
// for a viewer), the config channel (box: box/DESIGN-box.md), notify
// (who motel tells, through Alertmanager: notify/DESIGN-notify.md) and
// HTTP caching (Souin + Otter storage) compiled in.
// It is distributed as its own binary and OS packages — see the repo
// README — and behaves like a custom Caddy build: same CLI, same
// Caddyfile, same admin API. Its response headers name neither Caddy
// nor Souin (quiet.go).
package main

import (
	"os"

	"github.com/caddyserver/caddy/v2"
	caddycmd "github.com/caddyserver/caddy/v2/cmd"

	// Standard Caddy modules — this is what makes the binary equivalent
	// to a stock caddy distribution (http, tls automation, caddyfile
	// adapter, ...); upstream cmd/caddy/main.go does exactly this.
	_ "github.com/caddyserver/caddy/v2/modules/standard"

	// motel modules. Importing liveswap also makes this process
	// non-dumpable before main runs (see liveswap/harden).
	_ "github.com/smallhoursorg/motel/box"
	"github.com/smallhoursorg/motel/liveswap"
	"github.com/smallhoursorg/motel/notify"
	_ "github.com/smallhoursorg/motel/penaltybox"

	// HTTP cache (Souin) with in-memory Otter storage.
	_ "github.com/darkweak/souin/plugins/caddy"
	_ "github.com/darkweak/storages/otter/caddy"
)

// longDescription is `moteld --help`'s text above the commands.
const longDescription = `moteld is the smallhours app server: Caddy with zero-downtime app
deploys (liveswap), rate-limit hint enforcement (penaltybox), backups,
the box's config channel, monitor (who motel tells, and the numbers)
and HTTP caching compiled in. Its commands, Caddyfile and admin API are
Caddy's, under the name moteld.

On a box, moteld runs as moteld.service from /etc/motel/Caddyfile, and
systemctl starts, stops and reloads it. With a box repository, change
the Caddyfile by a push: the next push replaces an edit made here.
Without one, after an edit:

	moteld validate --config /etc/motel/Caddyfile
	systemctl reload moteld

moteld's own commands are listed below beside Caddy's; the motel
repository's README and docs/ describe them. The examples are Caddy's.
`

func main() {
	// Before Caddy's own validate and reload, whether a backup run would
	// see what the Caddyfile declares (backupcheck.go). Caddy's commands
	// cannot be registered twice, so this comes first.
	stop, args := gateArgs(os.Args[1:], os.Stderr)
	if stop {
		os.Exit(1)
	}
	os.Args = append(os.Args[:1], args...)
	// Provisioning cannot tell `moteld validate` from a load; notify's
	// refusals of the box's secrets differ between the two
	// (notify/DESIGN-notify.md, "Secrets at load").
	if len(os.Args) > 1 {
		notify.SetCommand(os.Args[1])
	}
	// GET /_motel/backups reads the backups through this binary, which
	// links both modules (backups.go).
	liveswap.SetBackupsSource(backupsLook{})
	// GET /_motel/health: the box's own health, read on the reader's
	// tick (health.go).
	liveswap.SetHealthSource(boxHealth())
	// The networks people's keys were used from, kept across a restart
	// (liveswap/people_networks.go): read and written only by a process
	// that admits a person, so validate and reload never touch it.
	liveswap.KeepPeopleNetworksIn(liveswap.PeopleNetworksFile)
	// The binary's name in every usage line Caddy's CLI prints
	// (`moteld monitor setup [--metrics]`, not `caddy monitor …`), and
	// moteld's own description at the root's help in place of Caddy's,
	// which tells the reader to run `caddy run`. The root's examples are
	// Caddy's, fixed in its command, and still say `caddy`.
	caddy.CustomBinaryName = "moteld"
	caddy.CustomLongDescription = longDescription
	caddycmd.Main()
}
