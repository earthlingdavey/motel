# Contributing

Thank you for using motel, and for wanting to help. Bug reports,
questions and ideas are all welcome. They start in
[Discussions](https://github.com/smallhoursorg/motel/discussions),
not in issues or pull requests:

- **Something broke, or you are stuck** — post in
  [Q&A](https://github.com/smallhoursorg/motel/discussions/new?category=q-a).
  The form asks for your version, host and journal.
- **An idea** — post in
  [Ideas](https://github.com/smallhoursorg/motel/discussions/new?category=ideas).
- **A security problem** — never in public. Follow
  [SECURITY.md](SECURITY.md).

Questions are answered when time allows. There is no support, paid or
free.

Issues are the maintainer's work queue. When a discussion turns into
something concrete to fix or build, the maintainer opens the issue and
links it.

## Pull requests

motel is maintained by one person, and it runs as a system service
in front of every site on the box, so even a one-line change needs
careful testing. Pull requests are therefore limited to collaborators,
and the maintainer writes the code. If you have a fix, describe it in
a discussion — what goes wrong, where, and how you would fix it —
rather than posting a diff.

## Dependency policy

Dependabot opens grouped PRs per ecosystem with a 7-day cooldown
(security updates bypass it), checking Go modules daily and the rest
weekly; patch/minor bumps auto-merge
once the full CI graph is green. Two escape hatches, both declared in
[`.github/pin-watch.yml`](.github/pin-watch.yml) and enforced by the
weekly `pin-watch` workflow:

- **Pins.** Every pin must have a `watches` entry declaring the
  machine-checkable condition under which it is lifted (e.g. "caddy's
  latest release requires cel-go ≥ 0.29"): an `ignore` in
  `dependabot.yml`, or a require go.mod holds itself ahead of the last
  tag, which the entry then names as its `min_version`. The workflow
  opens an issue when a condition is met, and flags any ignore↔watch
  drift and any go.mod↔watch drift — a pin can never rot silently.
  A `review-by` entry holds something else kept on purpose, a lint
  exception say, until a date, and opens an issue from that date on.
- **Alert triage.** `alert_dismissals` entries auto-dismiss Dependabot
  alerts by GHSA id, and `code_scanning_dismissals` entries do the same
  for CodeQL alerts by rule + file (with an `expect` cap so a new flow
  in the same file is never silently swallowed) — each with a reviewed
  reason and evidence comment (280 characters, what GitHub keeps; a
  longer one is refused, not posted cut), so triage decisions are
  versioned instead of buried in the UI. Unlisted alerts stay open and
  notify as normal. An entry whose alerts have all been fixed is
  flagged as stale, and an alert open again in a go.mod and package
  that had been fixed is a reintroduction, named rather than
  dismissed. An `alert_dismissals` entry may also
  name the advisory's Go vulndb ID (`govulncheck:`); `make vulncheck`
  then lets that one ID through, and fails once nothing calls it any
  more. This needs the
  `DEPENDABOT_ALERTS_TOKEN` Actions secret — a fine-grained PAT with
  **Dependabot alerts: read-write** on this repository only — because
  the Actions `GITHUB_TOKEN` cannot access the alerts API.
