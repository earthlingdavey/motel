// Package node is this directory as the client carries it: `motel
// template node <dir>` writes Files out. Neither this file nor go.mod is
// part of an app's repository: Files does not hold them, and
// .github/scripts/publish-template.sh leaves them out of the template
// repository.
package node

import "embed"

// Files is every file of the template. A file at the top that a
// pattern below does not name is missed, as is a new script left out
// of Executable: examples/templates_test.go and the client's template
// tests compare them with git.
//
//go:embed all:.github .gitignore AGENTS.md README.md migrate.js motel.caddy package.json all:scripts server.js
var Files embed.FS

// Executable is the files git keeps executable: an embedded file has no
// mode of its own.
var Executable = []string{
	"scripts/bundle.sh",
	"scripts/deploy.sh",
}
