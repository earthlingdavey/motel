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
		Short: "Make a fresh Debian 13 box a motel box, and write its config repository here (experimental)",
		Long: "setup does docs/first-deploy.md's steps 2 and 3 up to the push, with your own\n" +
			"ssh and git: it reads the box as root, asks the app's address, the deploy host,\n" +
			"your GitHub account and the key that signs, checks that both names point at the\n" +
			"box, installs moteld of motel's own release, writes the box repository into\n" +
			"./motel-boxes with your names and one signed commit, and runs moteld init with\n" +
			"it. Each command is shown before it runs; installing moteld and init wait for\n" +
			"Enter. It stores nothing: run again, it reads what the box and ./motel-boxes\n" +
			"hold and skips what is done. --dry-run shows every command, and runs only those\n" +
			"that read. It writes ./motel-boxes and that checkout's git config, and nothing\n" +
			"else here.\n\n" +
			"It exits 0 when the box runs the commit in ./motel-boxes (with --dry-run, once\n" +
			"all is shown), 1 when a command failed or you stopped it (run it again to go\n" +
			"on), 2 when a check, a name or signer add before its first write refused (usage\n" +
			"included), and 130 when interrupted.\n\n" + experimental,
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
				Sleep: r.env.Sleep,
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
