package cli

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/smallhoursorg/motel/client/internal/client"
	"github.com/smallhoursorg/motel/client/internal/setup"
	"github.com/smallhoursorg/motel/client/internal/termtext"
)

func (r *runner) setup() *cobra.Command {
	var dryRun bool
	c := &cobra.Command{
		Use:   "setup root@<address>",
		Short: "Make a fresh Debian 13 box a motel box, put its config repository on GitHub, and deploy an app to it (experimental)",
		Long: "setup does docs/first-deploy.md's steps 2 to 4 with your own ssh, git and gh:\n" +
			"it checks gh's token has the scopes it needs (repo, and workflow when git\n" +
			"pushes over HTTPS), reads the box as root, asks the app's address, the deploy\n" +
			"host, the GitHub account or organization and the key that signs, checks that\n" +
			"both names point at the box, installs moteld of motel's own release, writes the\n" +
			"box repository into ./motel-boxes with your names and one signed commit, and\n" +
			"the Node example into ./motel-example. It makes <owner>/motel-boxes and\n" +
			"<owner>/motel-example on GitHub, private, before it runs moteld init, so the box\n" +
			"trusts only repositories that exist; waits for the deploy host to answer over\n" +
			"HTTPS, pushes ./motel-boxes and follows the run; then sets the app repository's\n" +
			"variables, installs libatomic1 on an arm64 box, pushes ./motel-example, and\n" +
			"waits for the app to answer. Each command is shown before it runs; installing\n" +
			"moteld, making the two repositories, init, the box's push, and the app's push\n" +
			"wait for Enter. It stores nothing: run again, it reads what the box, the two\n" +
			"checkouts and GitHub hold and skips what is done. --dry-run shows every\n" +
			"command, and runs only those that read. It writes ./motel-boxes and\n" +
			"./motel-example and their git config, and nothing else here.\n" +
			"\n" +
			"It exits 0 when the app answers (with --dry-run, once all is shown), or when\n" +
			"./motel-boxes or the box has moved past the commit setup sent, saying so,\n" +
			"which leaves the push and the app (step 3's app files and repositories, then\n" +
			"step 4) to you; 1 when a command failed or you stopped it (run it again to go\n" +
			"on), 2 when a check, a name or signer add before its first write refused\n" +
			"(usage included), and 130 when interrupted.\n" +
			"\n" + experimental,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if r.json {
				return &client.Failure{Exit: client.ExitUsage, Message: "setup prints no JSON"}
			}
			lookup := r.env.LookupHost
			if lookup == nil {
				lookup = net.DefaultResolver.LookupHost
			}
			err := (&setup.Setup{
				Target: args[0], DryRun: dryRun, Version: r.env.Version,
				Dir: r.env.Dir, Home: r.env.Home, Run: r.env.Run,
				Stdin: r.env.Stdin, Stdout: r.env.Stdout, Stderr: r.env.Stderr,
				LookupHost: lookup,
				HTTP: &http.Client{
					Transport: r.env.Transport,
					Timeout:   10 * time.Second,
					CheckRedirect: func(*http.Request, []*http.Request) error {
						return http.ErrUseLastResponse
					},
				},
				Sleep: r.env.Sleep, Getenv: r.env.Getenv,
			}).Do(cmd.Context())
			var refused *setup.Refused
			var stopped *setup.Stopped
			switch {
			case err == nil:
				return nil
			case cmd.Context().Err() != nil, errors.Is(err, context.Canceled):
				return errInterrupted
			case errors.As(err, &refused):
				return &client.Failure{Exit: client.ExitUsage, Message: refused.Message}
			case errors.As(err, &stopped):
				return &client.Failure{Exit: client.ExitFailed, Message: stopped.Message}
			}
			return &client.Failure{Exit: client.ExitFailed, Message: termtext.From(err.Error()).String()}
		},
	}
	c.Flags().BoolVar(&dryRun, "dry-run", false, "show every command; run only those that read")
	return c
}
