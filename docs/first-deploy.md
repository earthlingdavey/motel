# Your first deploy

From a fresh server to an app you deploy by pushing to `main`, in four
steps. At the end you have motel serving one app over HTTPS, the
box's config in a repository of its own that the box applies when you
push a signed commit, a GitHub Actions workflow that deploys every
push of the app with no stored secret, and the shape you copy for
every app after it.

Two repositories feed the box, and the box trusts them differently:

| Repository | What a push there changes | The box applies it when |
|---|---|---|
| The box's | The config: which apps run, who may deploy each, their permission flags and secrets | a key on the box's own list signed the commit; those keys stay on the signers' laptops |
| Each app's | That app's code | the app's workflow proves, with a token GitHub mints, that the push came from that repository's `main` |

So a stolen GitHub login or a compromised workflow can ship a new
version of an app, but cannot change the config with anything a signer
did not sign. GitHub's merge button
cannot land a change to the config either: a reviewed pull request is
landed from a signer's laptop ([the rules](../examples/box/README.md#the-rules)).

You work as root on the box only to install software and, once, to
tell the box which repository its config comes from (step 3);
everything else happens on your laptop and on GitHub.
[After the first deploy](after-first-deploy.md) covers what comes
next — changing the config, secrets — and
[Hardening the box](hardening.md) is recommended, none of it needed to
get here. Deploying from a CI that is not GitHub Actions, or from a
laptop with a key, is [Deploying from outside GitHub](outside-github.md),
once this page's box exists.

What the laptop needs, on this page and the ones after it:

- git 2.34 or later (it signs commits with an SSH key), `make`, `ssh`
  and `curl`, and the SSH key the box is created with.
- The [GitHub CLI](https://cli.github.com/) (`gh`), logged in to
  github.com with `gh auth login --hostname github.com`, and `GH_HOST`
  unset, so that its commands, these pages' among them, reach
  github.com: `motel setup` drives it. By hand it is optional:
  where a step shows a `gh` command, GitHub's web pages do the same,
  and the step says where.
- `age`, once the box has secrets ([Secrets](secrets.md)).
- To run the box repository's `bin/check` yourself, Linux, with the
  release's `moteld` on `PATH`, from the tarball on its releases page:
  there is no macOS build. From a Mac, the repository's
  workflow runs it on every push and pull request.
- The laptop client, `motel`, to write the box template and add your
  key as a signer (step 3; the template repository serves as well for
  the first) and to read the box over HTTPS ([Giving a person
  access](people.md)): for an M-series Mac and for Linux, and on
  Windows in WSL2. No release up to v0.8.0 carries it, and none up to
  v0.8.1 has `motel template` or `motel signer add`;
  [client/README.md](../client/README.md#getting-it) says how to get
  it.
- A GitHub account or organization to own the box's and the app's
  repositories. A managed user account (an enterprise login ending in
  `_<shortcode>`) cannot own them: GitHub gives such accounts' own
  repositories [no GitHub-hosted runners](https://docs.github.com/en/enterprise-cloud@latest/admin/managing-iam/understanding-iam-for-enterprises/abilities-and-restrictions-of-managed-user-accounts). Use your
  personal account, or an organization you can create repositories in.

Names used throughout — replace them with yours as you go:

| Name | What it is |
|---|---|
| `example.com` | The app's address |
| `deploy.example.com` | The deploy webhook's address, on the same box: the app's deploys and the box's config both arrive there |
| `box.example.com` | The box's own name, for SSH: any name that resolves to it, `example.com` included, or its address |
| `your-org` | Your GitHub organization, or your username if the repositories are in your own account |
| `your-org/motel-example` | The GitHub repository the app deploys from |
| `your-org/motel-boxes` | The private GitHub repository that holds the box's config |
| `example` | The app's name on the box |

## In one command: `motel setup`

Step 1 is yours, at the provider and at the DNS provider. Then, from a
laptop with the client and `gh` logged in, one command does steps 2
to 4 (experimental):

```sh
motel setup root@<the box's address>
```

It asks four things: the app's address, the deploy host
(`deploy.<the app's address>`), the GitHub account or organization
for both repositories (gh's own by default, unless it is an account
an enterprise manages, which must answer an organization), and the
ssh key that signs the box's config. It checks the laptop (git, ssh, gh and its
token's scopes), reads the box over ssh as root, and checks that both
names point at the box, all before it changes anything. Then it runs
the commands of steps 2 to 4 below with your names in them, each shown
before it runs. It asks for Enter before it installs moteld, before it
makes both repositories on GitHub (so that a repository it cannot make
stops it before the box trusts that name), before `moteld init`,
before the box repository's push, and before the app's variables and
its push (with, on an arm64 box, `libatomic1` installed as root). It ends when
the app answers on HTTPS.

It writes `./motel-boxes` and `./motel-example` in the directory it runs in, and
stores nothing else, a token least of all: if it stops, run it again
from the same directory, and it goes on from what it finds there, on
the box and on GitHub. `--dry-run` shows every command and runs only
those that read.

gh's token needs the scope `repo`, to make two private repositories,
set their Actions variables and read their runs; and `workflow` when
git pushes over HTTPS with gh's token, as both repositories hold
`.github/workflows` files (`gh auth login` adds it when you let it set
up git; an ssh push needs no scope). setup checks them before anything
is made, and prints the `gh auth refresh` line that adds one that is
missing. A fine-grained token has no scopes to read: setup says so,
and goes on.

The rest of this page is what it runs, and the way by hand.

## 1. A box, two names, open ports

You need a real virtual machine, not a container. Providers call the
kind you want **KVM**; at Hetzner, say, the cheapest KVM tier is enough
for a few small apps. Offers described as LXC or "container VPS" will
not work: each app runs in its own sandbox, which those hosts cannot
provide, and motel refuses to run your apps without it. If you are
unsure what you have, step 2 checks for the common cases within a
minute. At the provider:

1. Create a server with **Debian 13** as the image and your SSH public
   key. Architecture is your choice; note it, since the release `.deb`
   and the Node example's executable are per-architecture.
2. **TCP 80 and 443** must be reachable from the internet, and
   **UDP 443** too for HTTP/3. If the provider has a firewall, allow
   all three from anywhere; on one where each rule names a protocol,
   such as Hetzner Cloud's, that is a rule for each. Allow 22 too
   ([Hardening the box](hardening.md) narrows it to your own address),
   and deny the rest: motel listens on no other port, but an app may
   open one of its own, and the provider's firewall is what keeps it
   shut. On a provider with none, only a firewall on the box itself
   would, which these pages do not set up.
   Leaving UDP 443 closed is a fine choice: everything works, and
   browsers fall back to HTTP/2 over TCP without saying so. The end of
   step 3 checks it.
3. Point two DNS names at the server's address: `example.com` and
   `deploy.example.com`. motel gets certificates for both itself,
   once the names resolve and the ports are open.

## 2. Install motel

`motel setup` runs this step's install block, with the client's own
release as `v`.

Logged in as root, take the latest of the
[releases](https://github.com/smallhoursorg/motel/releases):

```sh
v=$(curl -fsSL -o /dev/null -w '%{url_effective}' \
  https://github.com/smallhoursorg/motel/releases/latest)
v=${v##*/v}                         # the latest release's tag, without the v
```

Then fetch its `.deb` for the box's architecture, check it, and install
it:

```sh
arch=$(dpkg --print-architecture)   # amd64 or arm64
deb=moteld_$(echo "$v" | tr - .)_${arch}.deb
base=https://github.com/smallhoursorg/motel/releases/download/v$v
mkdir -p /var/local/motel && cd /var/local/motel &&
  curl -fsSLO "$base/$deb" && curl -fsSLO "$base/checksums.txt" &&
  sha256sum -c --ignore-missing checksums.txt &&
  apt-get update && apt install -y "./$deb" &&
  systemctl enable --now moteld
```

<details>
<summary><b>To install a release candidate</b></summary>

Set `v` to the tag the maintainer announced, without its `v`, in place
of the latest release's, then run the install block above as it
stands: it names a release candidate's `.deb`, which has a dot where
its tag has a hyphen (`moteld_X.Y.Z.rcN_arm64.deb` under `vX.Y.Z-rcN`).

```sh
v='<tag>'                           # the announced tag, without the v
```

The box's repository (step 3) then needs its Actions variable
`MOTEL_VERSION` set to the same `<tag>`, before its first push (step 3
shows the line): its workflow
checks with the latest stable release unless told otherwise, and a
release candidate is never that. (With more than one box, a
`MOTEL_VERSION` file beside this box's Caddyfile pins this box
alone: the template's README, "A box on another release".)

</details>

(The directory is where the `.deb` stays, so the way back from a later
upgrade is on the box already; `/tmp` would not survive a reboot.
`apt-get update` comes first because a new image may hold no package
lists, and apt then cannot fetch the packages moteld needs.
`enable --now` prints only `Created symlink …`; that is success.)

On a release older than Debian 13, `apt install` stops with
`moteld : Depends: systemd (>= 257)`, and nothing after it runs.
Each app's sandbox is built on systemd 257, so the fix is a Debian 13
image, not a setting. That is the first half
of the step 1 check.

Check it:

```sh
systemctl status moteld          # active (running); press q to exit
curl -s localhost                  # "moteld is running. To serve your apps: moteld init …"
systemd-detect-virt --container    # none
```

If it is not running, `journalctl -u moteld -n 50 --no-pager` says
why.

The block's last line, `systemd-detect-virt`, is the other half of the
step 1 check, the part apt cannot see. `none` means no container. A
name such as `lxc` or `openvz` means a container, the kind of host
step 1 warns about: most cannot give the sandbox, and step 3 is where
motel finds out for sure.

(The deploy side, liveswap, is not running yet: the starter config
leaves it commented out. It starts, and says so in the journal, in
step 3, when the box's own config replaces the starter. That start is
where the sandbox is first tried for real.)

## 3. The box's config, in git

The box's config is one file, `/etc/motel/Caddyfile`, and it is
where the box's policy lives: which repository may deploy each app,
each Deno app's permission flags, and who may change the file itself.
You write it in a private repository of its own, separate from the
app's, and it reaches the box one way only: you push a signed commit
to that repository's `main`, its workflow sends the commit to the box,
and the box applies the file only if a key on its own list signed the
commit. Nothing on the box is edited by hand.

**Make the repository.** The laptop client writes the box template, as
of its release, into a new directory `motel-boxes`, hidden `.github/`
included, which becomes the repository:

```sh
motel template box motel-boxes
cd motel-boxes
git init -b main
```

Without the client, the same files come from motel's own repository
at the release's tag (`v0.9.0`, say), hidden `.github/` included; then
`cd motel-boxes` and `git init -b main` as above. The next step, adding your
key as a signer, needs the client all the same:
[Getting it](../client/README.md#getting-it) says how to build it from
that clone where no release carries it.

```sh
git clone --depth 1 --branch <tag> https://github.com/smallhoursorg/motel && cp -a motel/examples/box motel-boxes && rm -f motel-boxes/embed.go motel-boxes/go.mod
```

Or make it from the
template repository,
[motel-example-box](https://github.com/smallhoursorg/motel-example-box):
press **Use this template** → **Create a new repository**, make it
private, and clone it. With the GitHub CLI that is one line:

```sh
gh repo create your-org/motel-boxes --template smallhoursorg/motel-example-box --private --clone
cd motel-boxes
```

A repository made from the template runs its workflow as soon as it
exists, and that run is red: the template lists no signer, and a file
without one is refused. Nothing reached any box. It is on GitHub
already, so it needs no `gh repo create` below.

Or copy the template's files yourself, into a new private repository
anywhere — another GitHub account or organisation, or a host that is
not GitHub: the template's **Code** → **Download ZIP**, unpacked into
an empty directory, then `git init -b main` and `git remote add origin
<the new repository's address>` there. Keep the hidden `.github/`
directory: it holds the workflow that sends the config to the box, and
a repository without it starts no run when pushed and reports no
error. The ZIP and `git archive` keep it; Finder hides it, `cp dir/*`
skips it, and GitHub's upload page leaves it out. The workflow that
sends the config to the box is GitHub Actions; on another host,
[Deploying from outside GitHub](outside-github.md#4-the-boxs-config-from-another-runner)
says what a CI job of your own needs, and the rest of this page reads
as if the repository is on GitHub.

**Add your key as the first signer**, with the laptop client
([Getting it](../client/README.md#getting-it)):

```sh
motel signer add
```

```
signer: added alice@example.com (ssh-ed25519) to deploy.example.com/Caddyfile
signer: commits from this checkout are signed with /home/alice/.ssh/id_ed25519
```

It adds a `signer` line to the `box` block for `~/.ssh/id_ed25519.pub`
(`--key path/to/key.pub` names another), named for your git email,
and makes this checkout — this one only — sign every commit with that
key. If it also says the file is not staged, ignore that today, since
the commit below takes the file as it stands. The box README's
[Set it up](../examples/box/README.md#set-it-up) says why a key that
only signs is better than the one you push to GitHub with, and how to
use a hardware key.

The Verified badge GitHub can show on these commits is optional, as
the box does not read it: the box README's
[Set it up](../examples/box/README.md#set-it-up) says how to add it.

**Make the file yours.** `deploy.example.com/Caddyfile` is the box's
whole config: who may change it, the app it will run and who may
deploy that app, the app's site, and the deploy host. The app is
motel's example Node app, named `example`. A box runs only the apps
its config names, so the app is named here, before anything deploys
it; its repository is made below, before the box trusts it, and
step 4 deploys it. The file's comments
say what each line does. Replace `example.com`, `deploy.example.com`
and `your-org` (your organization, or your username) — the last one
five times: the `box` block's `claim repository your-org/motel-boxes` and
`claim workflow_ref your-org/motel-boxes/.github/workflows/apply.yml@refs/heads/main`
name this repository and its workflow (the box takes config from that
workflow alone, so a placeholder left there refuses the first push),
`artifact_allowlist` pins the organization or account, and the app's
`deploy_trust` its repository and its workflow, in the same two
lines. The app's `deploy_trust` names the box by its `audience`, the
deploy host, so that line changes with the host: a token the app's
run mints for this box is refused by any other. This lists the eight
lines, comments aside, and prints nothing once all eight are changed:

```sh
grep -En '^([^#]*[^#A-Za-z0-9-])?(your-org|example\.com)([^A-Za-z0-9.-]|$)' */Caddyfile
```

What is new beside the app is at the top and the bottom:

```caddyfile
{
	admin unix//run/motel/admin.sock

	box {
		deploy_trust github {
			audience motel
			claim repository your-org/motel-boxes
			claim ref refs/heads/main
			claim workflow_ref your-org/motel-boxes/.github/workflows/apply.yml@refs/heads/main
		}
		# signers
		signer alice@example.com ssh-ed25519 AAAAC3Nz…
	}

	liveswap {
		# … the app, from examples/node/motel.caddy, and who may deploy it
	}
}

# … example.com's site

deploy.example.com {
	liveswap_webhook
	box_webhook
}
```

`box_webhook` is where the workflow sends the box its config. The
workflow asks motel which site carries it, so there is no address
to copy anywhere.

<details>
<summary><b>If you would rather deploy the Deno example</b></summary>

The Deno example runs `deno run` with a Deno installed on the box, and
the runtime's permission flags live in this Caddyfile — where a
compromised build cannot widen them. That is what it buys over the
single executable; the cost is one runtime to install. Two changes to
the above:

1. Install Deno under `/usr/local`, as root on the box. The app's
   sandbox contains `/usr` and nothing else of the host's software, so
   a Deno anywhere else would not exist for it. Use the version in the
   example's `.deno-version`, which is what its workflow builds with:

   ```sh
   v=v$(cat .deno-version)               # from a checkout; on the box, type what the file says
   f=deno-$(uname -m)-unknown-linux-gnu.zip
   curl -fsSLO "https://github.com/denoland/deno/releases/download/$v/$f"
   curl -fsSLO "https://github.com/denoland/deno/releases/download/$v/$f.sha256sum"
   sha256sum -c "$f.sha256sum" &&
     apt install -y unzip && unzip -o "$f" deno -d /usr/local/bin
   ```

2. In the `app example` block, replace the four lines from the Node
   example with the ones in
   [examples/deno/motel.caddy](../examples/deno/motel.caddy):

   ```caddyfile
   command deno run --cached-only \
   	--allow-net=unix:{socket} \
   	--allow-read={shared_dir},{socket} \
   	--allow-write={socket} \
   	--allow-env=SOCKET,APP_VERSION,DATA_DIR \
   	main.ts
   pre_start deno run --cached-only \
   	--allow-read={shared_dir} \
   	--allow-write={shared_dir} \
   	--allow-env=DATA_DIR \
   	migrate.ts
   env DENO_DIR {release_dir}/.deno
   env DENO_NO_UPDATE_CHECK 1
   env APP_VERSION {version}
   env DATA_DIR {shared_dir}
   ```

When you reach the app's files and repositories below, make the app's
repository from
[motel-example-deno](https://github.com/smallhoursorg/motel-example-deno) instead — the same **Use this
template** — and leave out the `MOTEL_RUNS_ON` variable step 4 asks
an arm64 box for: the tarball has no native code, so any runner
builds it.

</details>

Name the directory for the deploy host, the site that carries
`box_webhook` — the box records `<host>/Caddyfile` as its file — and
keep the name in `host` for the commands below, yours in place of
`deploy.yourdomain.com`:

```sh
host=deploy.yourdomain.com
mv deploy.example.com $host
```

Then commit. The commit is signed, and it is the one the box starts
from:

```sh
git add -A && git commit -m "$host: the box's config"
```

**The app's files, and both repositories.** The box's file names two
repositories, its own and the app's, as the only ones it takes config
and deploys from. Both are made now, before the box is told to trust
them: a name someone else holds shows up here, while nothing trusts
it yet.

The app is motel's example Node app, `examples/node` of the client's
release, which the client writes out as it did the box template. It
deploys with no file edited. From the directory that holds `motel-boxes`,
not inside it:

```sh
motel template node motel-example
cd motel-example
git init -b main
```

Without the client: `cp -a motel/examples/node motel-example && rm -f
motel-example/embed.go motel-example/go.mod`, from the clone made above (or a
`git clone` as there), then `cd motel-example` and `git init -b main`.
Commit it, as it is:

```sh
git add -A && git commit -m "motel's example Node app"
```

Then both repositories on GitHub: new, private and empty, each with
its checkout as its source, yours in place of `your-account` (the
account or organization `your-org` became in the Caddyfile). In
`motel-boxes`:

```sh
gh repo create your-account/motel-boxes --private --source . --remote origin
```

and in `motel-example`:

```sh
gh repo create your-account/motel-example --private --source . --remote origin
```

Or, in place of writing `motel-example` and the `gh repo create
your-account/motel-example` above (the box's is still made), make the
app's repository from the template repository
[motel-example-node](https://github.com/smallhoursorg/motel-example-node),
the same files as of the latest stable release, and clone it as
`motel-example` beside `motel-boxes`: **Use this template** → **Create a new
repository**, named `your-account/motel-example`, or with the GitHub CLI,
from the directory that holds `motel-boxes`:

```sh
gh repo create your-account/motel-example --template smallhoursorg/motel-example-node --private --clone
```

That repository runs the deploy workflow as soon as it is created, and
the run stops red at its first step: it does not know your box yet.
Nothing was published. Once step 4 has set its variables and, on
arm64, `libatomic1`, re-run it: Actions → the failed run → **Re-run
jobs**, which picks up the variables.

Private is fine for the app: the box fetches the release asset by its
API URL with the workflow's own token, and the `artifact_allowlist` in
the box's Caddyfile admits it. Without gh: make them on github.com,
private and with no README, then `git remote add origin <its
address>` in each. Pushing over HTTPS with gh's token needs its
`workflow` scope (`gh auth refresh -s workflow`), as both pushes hold
a `.github/workflows` file.

With a release candidate on the box (step 2), set its tag as the box
repository's `MOTEL_VERSION` before its push, `0.9.0-rc1` here:

```sh
gh variable set MOTEL_VERSION -R your-account/motel-boxes --body 0.9.0-rc1
```

**Tell the box which repository it belongs to.** From `motel-boxes`, copy
the box's directory to it, as the commit has it, and run `moteld init`
there as root with that commit. The first two lines check the commit: that
it has `$host/Caddyfile`, and then the placeholder check above. While
one is left it prints its line and sends nothing, so change it,
commit, and run the four lines again.

```sh
git cat-file -e HEAD:${host%/}/Caddyfile &&
  ! git show HEAD:${host%/}/Caddyfile | grep -En '^([^#]*[^#A-Za-z0-9-])?(your-org|example\.com)([^A-Za-z0-9.-]|$)' &&
  git archive HEAD $host | ssh root@box.example.com tar -xf - &&
  ssh root@box.example.com "cd $host && moteld init $(git rev-parse HEAD)"
```

```
init: box_webhook on deploy.example.com; 1 app (example); 1 signer (alice@example.com)
init: this box's file is deploy.example.com/Caddyfile in the repository
init: installed /etc/motel/Caddyfile
init: this box applies commits descending from 4f1c2a9
init: reloaded. From here, this box takes config only as signed commits sent by your repository's workflow.
init: secrets for this box encrypt to age1…; moteld box key prints it again
```

It refuses, writing nothing, a file with no `box` block, no signer or
no site carrying `box_webhook` — any of them would leave the box
unreachable by its own channel — and a directory not named for that
site. Otherwise it installs the file over the starter config and
reloads moteld. A file that does not load is put back, the starter
keeps serving, and `init` says so; `journalctl -u moteld -n 50
--no-pager` on the box says why. Fix it, commit, and run the four
lines again. The reload is also liveswap's first start, which tries the
sandbox: on a host that cannot give one, the journal names what is
missing, and the fix is the host's, not the file's
([liveswap/README.md](../liveswap/README.md#sandbox) has what a host
has to provide).

**Push.** First wait until the deploy host answers over HTTPS: the box
gets its certificates some seconds after `init`'s reload, and the
workflow's first request to the box is sent once, not tried again.
`curl -i https://deploy.yourdomain.com/example` answers 401 once it
has them (the list below says what a correct box answers). Push:

```sh
git push -u origin main
```

The workflow checks the file with the latest motel release, and
sends the commit to the box, which checks the run's token and that the file is
the one in that commit, and answers that it already runs it:

```
apply: deploy.example.com/Caddyfile → https://deploy.example.com/: the box runs 4f1c2a9; sending 4f1c2a9 (1 commit), push 7d3e…
apply: deploy.example.com at 4f1c2a9: the box already runs this Caddyfile
```

No run for this push on the repository's **Actions** tab? First check
that the repository has `.github/workflows/apply.yml`: a copy that
missed the hidden directory has none, so copy it in from the template,
commit, and push. If the file is there, Actions is turned off: the
repository's Settings → Actions → General, or its organization's,
turns it on.

From here on, a change to the box's config is a signed commit pushed
to `main`: [After the first deploy](after-first-deploy.md#1-change-the-config)
has how. With nothing deployed yet, a correct box looks like this:

- `https://example.com` answers 503 with `example is not running:
  nothing has been deployed yet, …`, in a browser or with `curl -i`,
  once the certificate is issued, which takes a few seconds after
  `init`'s reload with 80 and 443 open.
- `https://deploy.example.com/example` answers 401 with
  `{"error":"invalid or missing deploy token …"}`, in a browser or with
  `curl -i`. That is the webhook working: a deploy carries a token, and
  nothing without one gets further than this.
- If UDP 443 is open (step 1) and the Caddyfile leaves HTTP/3 on (it
  is on unless a `protocols` line in the `servers` option, a `bind` or
  `default_bind` leaves out `h3`; the one in `tls` is TLS versions),
  this, run from outside the box, prints the same status as the first
  item, over HTTP/3:

  ```sh
  curl --http3-only --max-time 10 -sS -o /dev/null -w '%{http_code}\n' https://example.com/
  ```

  An error instead, such as a timeout (`curl: (28)`) or `Connection
  refused` (`curl: (7)`), means no HTTP/3 answer came back. Check the
  UDP 443 rule at the provider's firewall first; on the box,
  `ss -ulnp 'sport = :443'` shows whether moteld listens on UDP 443.
  The check needs a curl built with HTTP/3, which `curl -V` lists as
  `HTTP3` under `Features`; without one, skip it.
- `journalctl -u moteld | grep 'liveswap started'`, on the box, gains
  a line with `"apps":1,"app_names":["example"]`.
- The workflow run is green.

## 4. The app

In `motel-example`, before its first push, tell its repository the box, in
its Actions variables (on GitHub: the repository's Settings → Secrets
and variables → Actions → Variables):

- `MOTEL_URL`, the app's webhook on the box. A run without it stops at
  its first step, saying so, and publishes nothing. It must be
  `https://`: the deploy request carries the run's token, so the
  deploy step refuses any other scheme before it mints one.
- On an arm64 box, `MOTEL_RUNS_ON`, the runner the build runs on. The
  workflow builds on an amd64 runner otherwise, and the executable is
  the runner's own Node binary, so this has to match the box; a
  mismatch is refused at deploy time with a message naming the right
  value.

```sh
gh variable set MOTEL_URL -R your-account/motel-example --body https://deploy.yourdomain.com/example
```

```sh
gh variable set MOTEL_RUNS_ON -R your-account/motel-example --body ubuntu-24.04-arm
```

**On an arm64 box, one more command as root.** The Node example's
executable is a copy of Node, and Node's arm64 build links one library
a stock Debian 13 does not ship; without it the app fails to start
with exit status 127. amd64 needs nothing, and nor does the Deno
example.

```sh
ssh root@box.example.com apt install -y libatomic1
```

Then push. The push deploys it, as every later push will:

```sh
git push -u origin main
```

The workflow builds the executables, publishes them as a GitHub
release tagged with the commit's first 12 characters, mints an OIDC
token, and asks the box to deploy. The box fetches the release, runs
the migration, starts the new version on its own socket, health checks
it for fifteen seconds, and moves traffic over. The request returns
when that is done, so the deploy step takes about half a minute.

What a first deploy that worked looks like:

- The deploy step's output ends with the app's status JSON, holding
  `"current_version":"<the commit's first 12 characters>"`.
- `curl https://example.com/` answers `hello from <that version>
  (schema v1)`; the 503 from step 3 is gone.
- On the box, `journalctl -t motel-example` shows the app's own
  output — the migration's line, then whatever `server.js` prints.

If the deploy step is red, its output says which stage refused it and
why — a token the box would not accept, a URL outside the allowlist, a
health check that never passed. A 401 means the box's `deploy_trust`
for this app does not accept the run: most often the `claim
repository`, `claim ref` or `claim workflow_ref` names another
repository, branch or workflow file, or the audience differs: the
job asks for the host of `MOTEL_URL`, `deploy.example.com`, so a
block with another `audience` needs the same name as
`MOTEL_AUDIENCE` in the job's `env:`, beside `MOTEL_URL`, so the
rollback step gets it too (a repository variable alone does not
reach the script). A `box` block's is `motel`, which `bin/apply`
asks for; another goes in the `env:` at the top of `apply.yml`.
It also means an app the box does not know — a
typo in `MOTEL_URL` — since an unknown app answers the same 401
unless a global `deploy_trust` accepts the token. The step prints the
values the run minted its token with, so you can hold them against
the app block; the box's answer deliberately says no more, and
`journalctl -u moteld` on the box names the app that was asked for
and the check that refused it — within the box's budget for failed
authentications: ten a minute from one address and a hundred a minute
in all; past either, the answer is the same 401 and the failure is
not written to the journal until the minute passes. The same 401
also covers the box failing to consult the token's issuer (an outage
at github.com): the journal names that once a minute whatever the
budget, and the first valid token once the issuer is back is admitted
even from an address the retries throttled. For a migration that
failed or an app that exited on start, the same output carries the
app's side under
`detail`: the exit status, what the health endpoint answered, and the
last lines the app wrote (40 by default; `deploy_log_lines` in the
app block changes that, `0` keeps them on the box). The full journal
is `journalctl -t motel-example` on the box. Nothing was serving
before, so nothing changed.

A re-run of every job in the same workflow run rebuilds the tarball
and replaces the release's asset with it, and the box refuses it with
a 422: versions are immutable on the box, that commit's version is
already there, and the rebuilt bytes are not the ones it runs (the
box relaunches a running version only for the very same artifact). A
re-run of the deploy job alone sends the run's last build again,
which the box relaunches only if that build is the one it runs. Push
a new commit to deploy again, or **Run workflow** with the running
version as the rollback target to relaunch it as it is.

## What you have

An app at `example.com` that deploys on every push to its `main`, and
a box whose config changes on every signed push to `your-org/motel-boxes`'
`main` — with no SSH key, password or token stored anywhere in CI.
Rollback is a button:
Actions → deploy → **Run workflow**, with the version to go back to. A
version is the first 12 characters of a commit on `main`, as the
releases page lists them; the box keeps the five it deployed most
recently (a rollback counts), so those are the ones it can relaunch. Leave "Use workflow from" on `main`: the
workflow runs from there whichever version it relaunches. The
example's README says [more](../examples/node/README.md#rolling-back).
The next app is a commit to the box's repository — another `app`
block and site in its Caddyfile, signed and pushed, once its
repository is made, as in step 3 — then step 4 again, with its own
`MOTEL_URL`.

[After the first deploy](after-first-deploy.md) is next: changing the
config and adding secrets. [Hardening the box](hardening.md) is for
when you are ready to. Each takes less time than this did.
