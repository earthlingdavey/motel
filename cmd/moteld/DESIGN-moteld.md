# DESIGN — moteld

This document describes the present: what is built, why, and what it
promises. History lives in git (`git log -- cmd/moteld/DESIGN-moteld.md`);
the "History" section at the end holds only dated one-liners.

`cmd/moteld` is the product's main package: Caddy's standard modules
with motel's compiled in (main.go), the checks `moteld validate` adds
to Caddy's, and the headers that name no software. Each module it
links has its design beside its own code (the README lists them); this
document holds what belongs to `cmd/moteld` alone.

## Headers that name no software

A response from a box names neither Caddy nor Souin. How, and why it
takes two `go:linkname`s into Caddy, is quiet.go's opening comment;
what `quiet_headers` takes out and what it leaves is quietheaders.go's
comment on `quietHeaders`. What an operator sees, and what a box still
gives away, is docs/hardening.md, "Headers that name no software".

`moteld adapt` shows it: the adapter puts a `quiet_headers` handler
first in every server's routes and error routes. A config that does not
pass the adapter sends no `Server` either, but keeps the other two
unless it puts `{"handler": "quiet_headers"}` first in its routes and
error routes itself: a JSON config, and the one Caddy's `moteld
reverse-proxy` command builds.

What a Caddy or Souin bump must keep, which no pin watches: a bump
that removes either linkname's target stops moteld at its start, and
every test of `cmd/moteld` with it, so it cannot merge. A bump that
keeps the names but moves what they do (`Server` set some other way,
the `Via` entry reverse_proxy appends spelled otherwise, Souin's
default cache name changed) is caught by the tests that read real
responses (quietheaders_caddy_test.go).

## Accepted residuals

Of the two linknames and `quiet_headers`, scored by the repository's
triage rule (`.claude/skills/triage/SKILL.md`): severity × occurrence ×
detection, then the fix's size and risk.

| Failure | Where | S | O | D | Product | Fix | Why accepted |
|---|---|---|---|---|---|---|---|
| A bump that keeps a linkname's target but changes its type still builds, and the check does not name it: moteld panics as it starts, inside quiet.go's `init` (for a `string`, `makeslice: cap out of range` while the message is formatted, Go 1.27.5). | `init`, quiet.go | 2 | 3 | 1 | 6 | size 1, risk 2 (leave the value out of the message: covers a `string`, not every type); a check of the type needs Caddy's own code | Rule 2 holds: it ends red, its stack trace in quiet.go, and every test of `cmd/moteld` fails, so the bump cannot merge. Under rule 3 the product is under 20 and neither fix is size 1, risk 1. |
| When Souin gives up on a request, at its backend deadline (a 504) or on the client's cancel, its upstream call goes on in a goroutine of its own. reverse_proxy in that goroutine may still be writing the header map it took before, while `quiet_headers` deletes from the same map: as the 504 is committed, or when the handler returns with nothing written. Go then stops moteld (`fatal error: concurrent map writes`), and systemd starts it again (`Restart=on-failure`). The race was already there: Souin's own `Set` of the 504's `Cache-Status`, net/http's copy of the map as it writes the headers, and the access log's read of it all happen in the same window. `quiet_headers` writes to the map only what it takes out (`TestQuietWritesOnlyWhatItChanges`): there, the 504's `Cache-Status` under Souin's default name, and a `Via` entry of Caddy's or Souin's stored-response headers the upstream call left; a response with none of them is only read. | `quiet`, from `commit` and from `ServeHTTP`'s return | 3 | 3 | 1 | 9 | size 2, risk 3 (skip the strip once the request's context is done: net/http also cancels it when a client half-closes, and still sends the response, so such a client would get the names back); no fix in moteld removes the race, which needs Souin to stop writing a map it has given up | Rule 2 holds: the crash is named in the journal, and moteld comes back by itself. Under rule 3 the product is under 20, and neither fix is size 1, risk 1. |

## History

- 2026-12-12: headers that name no software (#721), with the table
  above, then in the README.
- 2026-12-15: this document; the table moves here from the README.
- 2026-12-20: the README's account of the headers moves to
  docs/hardening.md, and how a config that skips the adapter differs, here.
