// motel, the laptop client: reads a box over HTTPS with a token the
// person's own ssh key signs. Its own module so that it links no
// Caddy: it takes the box's wire types from liveswap/wire, which
// imports only the standard library, and the tests that run it against
// the real handlers live in the liveswap and box modules.
module github.com/smallhoursorg/motel/client

// The Go toolchain is pinned by the golang image in docker-compose.yml —
// no toolchain directive needed here.
go 1.27.1

// Built only from this repo, like the product module: wire is a
// package of the liveswap module next door, and the templates `motel
// template` writes are the examples' own modules.
replace (
	github.com/smallhoursorg/motel/examples/box => ../examples/box
	github.com/smallhoursorg/motel/examples/node => ../examples/node
	github.com/smallhoursorg/motel/liveswap => ../liveswap
)

require (
	github.com/gdamore/tcell/v2 v2.13.10
	github.com/rivo/tview v0.42.0
	github.com/rivo/uniseg v0.4.7
	github.com/smallhoursorg/motel/examples/box v0.0.0-00010101000000-000000000000
	github.com/smallhoursorg/motel/examples/node v0.0.0-00010101000000-000000000000
	github.com/smallhoursorg/motel/liveswap v0.0.0-00010101000000-000000000000
	github.com/spf13/cobra v1.10.2
	golang.org/x/crypto v0.62.0
	golang.org/x/term v0.49.0
)

require (
	filippo.io/edwards25519 v1.2.0 // indirect
	github.com/gdamore/encoding v1.0.1 // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/spf13/pflag v1.1.0 // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/telemetry v0.0.0-20261209163622-71384a4e5764 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/tools v0.54.0 // indirect
	golang.org/x/vuln v1.11.0 // indirect
)

// govulncheck is a tool dependency (never compiled into the product,
// invisible to importers) so that Dependabot bumps it like any require:
// the Makefile invokes `go tool govulncheck` with no version literal.
tool golang.org/x/vuln/cmd/govulncheck
