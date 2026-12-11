# Vaultwarden on motel

[Vaultwarden](https://github.com/dani-garcia/vaultwarden) is a
password server that works with Bitwarden's clients: the browser
extensions, the desktop and mobile apps, the `bw` command line and the
web vault, which it serves itself. This directory runs it on a
[motel](https://github.com/smallhoursorg/motel) box. It is a program
you did not write, built from its project's source as released, so
nothing here is app code: a `Dockerfile` that pins what goes into the
release and compiles Vaultwarden, the lines for the box's Caddyfile,
and the workflow that deploys it.
motel's e2e suite builds and deploys these files, from its
`examples/vaultwarden`, on every change to motel, so what is here
works.

It is not published as a template repository. To start from it, copy
this directory to the root of a new repository of your own; the
`.github/` inside it does nothing until it is at a repository's root.
Make that repository private: see [Licences](#licences).

| File | What it is |
|---|---|
| `Dockerfile` | Every pin: Vaultwarden's release image (its web vault, and which release to compile), the Rust toolchain, the Debian that builds the shim, the shim's commit. Compiles Vaultwarden, builds the release directory and checks it |
| `scripts/bundle.sh` | Builds `app.tar.gz` with Docker: Vaultwarden, its web vault, the shim, the licences. Keeps Vaultwarden's compile in `.cache/` |
| `scripts/check-release.sh` | Run by the build: refuses a release the shim cannot reach, or one that needs a library the box lacks |
| `scripts/deploy.sh` | Tells the box to deploy a release URL (or pushes a local tarball), or to roll back |
| `.github/workflows/deploy.yml` | Build, publish a release, deploy — on every push to `main`; `Run workflow` rolls back. The box's address is the repository variable `MOTEL_URL` |
| `.github/dependabot.yml` | Pull requests that bump the pins |
| `motel.caddy` | What Vaultwarden needs from the box: the lines for its `app` block |

## Before you start

**Should the vault be on this box?** Every app on a motel box runs as
the same user and shares the box's network. motel keeps each app out
of the others' files and processes, but an app you do not trust can
still reach the vault through its site, like anyone on the internet,
and any loopback port the vault might open (see [The
shim](#the-shim)). A password vault holds what opens everything else
you have. Put it on a box whose other apps you would trust with that,
or on a box of its own.

**What you trust.** The binary is compiled in your CI, from
Vaultwarden's source at the tag of the release the pinned image
holds: you trust that source as its project tags it, and the several
hundred Rust crates its `Cargo.lock` names, which `cargo` fetches from
crates.io and whose build scripts run in the build, as in any Rust
program's. Only the compiled binary leaves that stage of the build,
with the commit it was built from and the compiler's version, as text
for `SOURCES.md`.
After the first build, the workflow takes the binary from its cache
and skips the compile (step 3), so you trust that cache too. GitHub
keeps a cache per branch, and a build on `main` reads `main`'s, which
any workflow run on `main` can write, under a key anyone can work out
from this `Dockerfile`. Of a binary from the cache, the build checks
only that it is the release's version, links what a bare Debian 13
has, and answers under the shim; it does not prove the binary was
compiled from that source. A pull request, a fork's included, writes
only its own cache, which `main` never reads. So the cache is as safe
as every workflow that runs on `main` in your repository: one that
runs code you did not write there (a `pull_request_target` workflow
that checks out the pull request, say) could put its own binary in
it. To trust no cache, remove the workflow's `actions/cache` step:
every build then compiles, five to eight minutes.
The web vault is not compiled here: it is the one in Vaultwarden's
image, as its project built it. ip2unix is compiled from a pinned
commit.

You need a Debian 13 server with motel installed and a DNS name for
the vault, `vault.example.com` below. [Your first
deploy](https://github.com/smallhoursorg/motel/blob/main/docs/first-deploy.md)
is the path from a fresh server, and
[examples/box](https://github.com/smallhoursorg/motel/tree/main/examples/box)
the repository that holds the box's Caddyfile and secrets; the steps
below assume both. The box serves the site over https with a
certificate of its own: the web vault refuses a server that is not
https.

## Put it on a box

The box needs nothing installed for it: the binary is built with
SQLite alone and links only libraries a bare Debian 13 has, which the
build checks.

**1. Make the admin page's password.** The admin page is where the
first account is invited. It is guarded by `ADMIN_TOKEN`, which should
be an Argon2 hash of a password, not the password. On your laptop,
with Docker, in your copy of this directory, Vaultwarden makes one; it
asks for the password twice. This `docker build` compiles nothing: it
fetches the Vaultwarden image the `Dockerfile` pins, whose binary is
the release the build compiles, after a bump too, so it hashes as the
deployed one checks:

```sh
docker run --rm -it "$(docker build -q --load --target vaultwarden .)" /vaultwarden hash
```

It prints `ADMIN_TOKEN='$argon2id$v=19$…'`. Store the part between the
quotes as the app's secret, in your box repository (see
[Secrets](https://github.com/smallhoursorg/motel/blob/main/docs/secrets.md)):

```sh
make secret APP=vault VAR=ADMIN_TOKEN
```

The `$`s are part of the value; it reaches the app as you paste it.

**2. Add the app to the box's Caddyfile**, with the lines from
`motel.caddy` inside its `app` block, `DOMAIN` changed to your site's
https URL, and the `env_file` line `make secret` printed. In a box
repository that is `<host>/Caddyfile`, committed signed and pushed to
`main`, with the secret in the same commit. The app's part, and its
site:

```caddyfile
{
	liveswap {
		artifact_allowlist api.github.com/repos/your-org/

		app vault {
			# the lines from motel.caddy go here, DOMAIN changed
			env_file /etc/motel/secrets/vault.env

			deploy_trust github {
				audience deploy.example.com
				claim repository   your-org/vault
				claim ref          refs/heads/main
				claim workflow_ref your-org/vault/.github/workflows/deploy.yml@refs/heads/main
			}
		}
	}
}

vault.example.com {
	reverse_proxy {
		dynamic liveswap vault
	}
}
```

The box repository's file keeps its own `box` block and deploy host
as they are. The copy on the box is the one that counts: motel never
reads `motel.caddy` from a deploy.

**3. Point the workflow at the box.** In your repository, add the
repository variable `MOTEL_URL`, set to
`https://deploy.example.com/vault` (Settings → Secrets and variables
→ Actions → Variables, or `gh variable set MOTEL_URL -R your-org/vault
--body https://deploy.example.com/vault`). The build compiles for the
runner's architecture, which must be the box's: the default runner is
amd64, and for an arm64 box also add `MOTEL_RUNS_ON` set to
`ubuntu-24.04-arm`. Then push to `main`. The first build compiles
Vaultwarden: about 7 minutes on GitHub's amd64 runners for a public
repository and 5 to 8 on its arm64 ones (four cores, 16 GB). A private
repository's have two cores and 8 GB, of which the compile's last step
uses 6 GB: five and a half minutes on a machine held to that (measured
here, not on GitHub; amd64 may well take longer). Should it run out of
memory there, the build says so: set `MOTEL_RUNS_ON` to a larger
runner, if your GitHub plan has them, or build on your own machine
([Deploying without CI](#deploying-without-ci)). The workflow
keeps the result in its cache, so later builds skip the compile until
a change to the `Dockerfile`'s lines the binary is built from (the
Vaultwarden and Rust images' pins, the compile itself), or a week
without a build, when GitHub drops the cache. The workflow builds the
release, publishes it as a GitHub release of your repository, and has
the box fetch it with the deploy job's token, which only reads the
repository; the box checks the tarball's digest against the one the
build took. The step prints the app's status when it is live, or why
it was refused; a refused deploy leaves the old version serving, on
the database as the refused one left it (see [Upgrades and rolling
back](#upgrades-and-rolling-back)). What
a 401 or a 422 means is the same as for
[examples/node](https://github.com/smallhoursorg/motel/tree/main/examples/node#put-it-on-a-box).

## The first account

Sign-up is closed from the first deploy (`env SIGNUPS_ALLOWED false`
in `motel.caddy`), since that deploy puts the site on the internet
before you can do anything else, and only the admin page can invite
(`env INVITATIONS_ALLOWED false`). With no mail server, the first
account is made by invitation:

1. Open `https://vault.example.com/admin`. It asks for an admin token:
   give it the password you typed in step 1, not the `$argon2id$…`
   hash. It takes three tries from one address, right ones included,
   then one every five minutes; the others get "Too many requests, try
   again later."
2. **Users** → **Invite User**, with your email address. No mail is
   sent: the invitation is a note in the database that lets that
   address sign up.
3. Open `https://vault.example.com/#/signup` and create the account
   with the same address. The front page has no link to it, since
   sign-up is closed to every address the admin page has not invited.
   The server never receives your master password, only a hash your
   browser makes of it; forget it and the vault cannot be opened, by
   you or by the box.

With no mail server, an invitation is claimed by whoever signs up
first with that address: nothing is sent that only its owner could
read. So invite, then sign up at once, and log in to check the account
is yours; invite each further person when they are ready to do the
same. An invitation stays open until it is claimed: an invited address
that never signed up shows on the admin page's **Users** list, and
deleting it there deletes its invitation. `INVITATIONS_ALLOWED false`
is what keeps the admin page the only place that makes one: without
it, any account holder could, by inviting an address with no account
to an organization or as an emergency contact. With it, Vaultwarden
refuses those ("User does not exist", "Grantee user does not exist")
until the admin page has invited the address. With a mail server
(Vaultwarden's `SMTP_` settings) an invitation carries a token that is
mailed, and the line can go.

Then close the admin page: remove the secret (`git rm
<host>/secrets/vault/ADMIN_TOKEN.age`) and, if it was the app's last
secret, the `env_file` line, in one signed commit. Vaultwarden disables
the page when `ADMIN_TOKEN` is unset, unless a save on its settings
wrote the token into `config.json` (below): then delete that file too.
A running app keeps the environment it started with, so this takes
hold at its next launch: your next deploy, or **Run workflow** with
the running version as the rollback target to relaunch it as it is.
To keep the token but hide the page from the internet, put `respond
/admin* 404` in the site block, above `reverse_proxy`. Once it is
closed, the admin page is still the only way to invite someone: to
invite a new person later, put the secret and the `env_file` line back
and relaunch the same way, invite, and close it again.

**Change settings in the Caddyfile, not on the admin page.** A save on
the admin page's settings writes every setting the page shows, the
admin token among them, to `config.json` in the data folder, and from
then on what it holds overrides the environment: one saved change
there can open sign-up again whatever `SIGNUPS_ALLOWED` says, and an
`env` line you change afterwards has no effect. Vaultwarden
says so at start (`The following environment variables are being
overridden by the config.json file`, in `journalctl -t motel-vault`).
To go back to the Caddyfile's settings, delete
`/var/lib/liveswap/vault/shared/data/config.json` as root and relaunch
the app.

## The shim

Vaultwarden listens only on TCP, and motel hands each app a unix
socket and nothing else. [ip2unix](https://github.com/nixcloud/ip2unix),
a preload library, sits inside Vaultwarden's own process and turns
its bind on TCP port 8000 into a bind on that socket:

```
command {release_dir}/ip2unix -r in,port=8000,path={socket} {release_dir}/vaultwarden
```

So port 8000 is a number Vaultwarden is told, and nothing listens on
it: two releases during a deploy both say 8000 and never meet on it,
each on a socket of its own. They do share the data folder, database
included (see [Upgrades and rolling back](#upgrades-and-rolling-back)).
There is no second process and no cost per request that could be
measured.

What it does not do. A preload library reaches only a program that is
dynamically linked and opens its sockets through the C library. A
static binary (Vaultwarden's `-alpine` image has one), or a Go
program, is not reached at all: it listens on TCP port 8000 on the
box's loopback, where any other app on the box can connect to it. No
kernel rule stands behind the shim to refuse that bind. Two things
stand in for one:

- The build refuses such a release before it leaves the runner:
  `scripts/check-release.sh` runs it under the shim, on a bare Debian
  13, and fails unless it answers over the
  socket with nothing on the TCP port. It also fails when the binary
  needs a library or a glibc newer than Debian 13 gives it.
- On the box, such a release never creates the socket, so the health
  gate refuses it and the old version keeps serving, on whatever the
  refused one did to the database first. Until then it does listen on
  loopback: for the 30 seconds of `deadline` in `motel.caddy`, five
  minutes without that line. A release must also answer `/alive` for
  the 15 seconds of the gate's soak inside those 30, so one that takes
  longer than 15 seconds to start, a long database migration, say, is
  refused too, with the reason, after it migrated some or all of the
  database; raise `deadline` and deploy it again.

The shim has one author and releases years apart. Its pin is a full
commit hash in the `Dockerfile`, which the build checks its fetch
against. When Vaultwarden can listen on a unix socket itself, the shim
can go.

## Data and backups

Everything Vaultwarden keeps is in `/var/lib/liveswap/vault/shared/data`
on the box, which survives deploys: `db.sqlite3` (with its `-wal` and
`-shm`), `rsa_key.pem`, the key it signs logins with (lose it and every
client must log in again), `attachments/` and `sends/` when used,
`icon_cache/`, and `config.json` if the admin page saved one. The
vault's items are encrypted by each client before they reach the
server, but the database still holds who has an account, what they
share, and the password hashes the server checks.

The `backup` block in `motel.caddy` declares it for motel's backups:
a consistent copy of the database, taken while the app runs, and the
rest of the folder. It is only a declaration until backups are set up
on the box: [Backups](https://github.com/smallhoursorg/motel/blob/main/docs/backups.md)
is how, and how to restore.

## Upgrades and rolling back

A Vaultwarden release reaches the box as a change to the image's pin
in the `Dockerfile` (tag and digest, on one line), merged to `main`:
the workflow builds and deploys it like any push. Dependabot opens
that pull request in your repository (`.github/dependabot.yml`),
daily, with no waiting period, since a security release should not
wait. Read the release's notes before you merge. The build reads the
release from the image, compiles that tag's source, and takes the web
vault from the same image, so the one pin moves both. It compiles the
commit the image was built from (the image's `revision` label, read
from the registry) and fails if the tag now points elsewhere, and
`SOURCES.md` names that commit. Dependabot also bumps the Rust image
the build compiles with; a release that needs a newer Rust than the
pinned one fails to compile, naming the version. The project's own
settings make every warning an error; the build undoes that one
setting (`-W warnings`), so a Rust newer than the release was written
for compiles it when it only warns of something new. A lint the
project denies by name or by group, or forbids, or that Rust denies by
default, still fails the build, and the box keeps the release it runs.
Dependabot does not
watch ip2unix's commit: watch its releases on GitHub, and move
`IP2UNIX_COMMIT` by hand.

Vaultwarden changes its database's schema at start, before it
listens, when a release needs it, and patch releases do too (1.37.0
to 1.37.5 added two changes). Every release opens the same database,
in `shared/`, and during a deploy the old one is still serving while
the new one starts. So an upgrade that migrates leaves the older
binary serving on the newer schema, which Vaultwarden does not promise
to work (that was not tested here):

- from the new release's start through the health gate's soak and the
  drain, about 20 seconds with motel's defaults, when the deploy
  succeeds;
- until you act, when the deploy is refused after the new release
  migrated: a migration that outran `deadline`, say, or a start that
  failed after it. A refused upgrade has not necessarily left the
  database as it was. Deploy it again once its cause is fixed, or
  restore the backup below.

Rolling back does the same on purpose: it puts the older binary on the
database the newer one migrated. So a rollback is safe between two
releases with no migration between them (the same `migrations/sqlite`
in Vaultwarden's source at the two tags: they are compiled into the
binary), and the way back across one is a backup
taken before it: run one (`systemctl start motel-backup.service`, as
root) before you merge an upgrade, and restore it with the older
version if you must.

**Run workflow** rolls back as for any motel app: a version from the
releases page, which the box relaunches from its disk through the same
health gate.

## Deploying without CI

`scripts/bundle.sh` needs Docker and builds for the machine it runs
on, which must be the box's architecture. Its first build compiles
Vaultwarden: about five minutes, 6 GB of memory for the compile's
last step (give Docker 8 GB; with less it may fail there, after the
five minutes, and then says why), and about 2 GB of disk besides the
Rust image's 2.2 GB. It keeps the binary in `.cache/` for the next
build. Given a local tarball instead of a URL, `scripts/deploy.sh`
pushes it in the request body,
with a token from `moteld deploy-token` and a `deploy_trust local`
block on the box, as for
[examples/node](https://github.com/smallhoursorg/motel/tree/main/examples/node#deploying-without-ci):

```sh
scripts/bundle.sh
MOTEL_URL=https://deploy.example.com/vault \
MOTEL_TOKEN=$(moteld deploy-token --key deploy.key --audience deploy.example.com) \
VERSION=1.37.5-1 scripts/deploy.sh app.tar.gz
```

## Licences

The tarball holds three programs under the GNU licences: Vaultwarden
(AGPL-3.0), the web vault (GPL-3.0) and ip2unix (LGPL-3.0), with
yaml-cpp (MIT) linked into ip2unix. Vaultwarden and ip2unix are built
from unmodified source, and the web vault is taken unmodified from
Vaultwarden's image. The Vaultwarden binary also has compiled into it
SQLite (public domain) and the Rust crates its `Cargo.lock` names, each
under its own licence, mostly MIT or Apache-2.0; their notices are not
in the tarball, as they are not in Vaultwarden's own image. The
tarball carries the licence texts in `licenses/` and a
`SOURCES.md` that names each part's source at the version built, and
the workflow puts `SOURCES.md` in each release's notes.

The workflow publishes every build as a release of your repository.
In a private repository that release is yours alone, and nothing is
given to anyone. In a public one it is distribution of those programs
to anyone, and the licences then ask that the source be offered with
them; the links in `SOURCES.md` point at the upstream sources, which
may be enough for unmodified copies, but that is for you to judge,
not this README. Keep the repository private unless you have.

"Bitwarden" is a trademark of Bitwarden, Inc. Vaultwarden is an
independent project, not affiliated with it, and so is this example.
