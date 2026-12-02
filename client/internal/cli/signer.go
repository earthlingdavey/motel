package cli

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/smallhoursorg/motel/client/internal/client"
	"github.com/smallhoursorg/motel/client/internal/signers"
	"github.com/smallhoursorg/motel/client/internal/termtext"
)

func (r *runner) signer() *cobra.Command {
	c := &cobra.Command{
		Use:   "signer",
		Short: "The box repository's signers (experimental)",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(*cobra.Command, []string) error {
			return &client.Failure{Exit: client.ExitUsage, Message: "signer needs a command: motel signer add"}
		},
	}
	c.AddCommand(r.signerAdd())
	return c
}

func (r *runner) signerAdd() *cobra.Command {
	var key, principal string
	c := &cobra.Command{
		Use:   "add",
		Short: "Add your ssh key to every box's signers, and sign this checkout's commits with it (experimental)",
		Long: "signer add, in the box repository, adds a signer line for your ssh key under\n" +
			"the `# signers` marker of every box's Caddyfile, and stages each Caddyfile that\n" +
			"had no other edits. A box applies a commit only if a key its running\n" +
			"Caddyfile lists signed it. Where a box has secrets, the repository's\n" +
			"bin/secrets adds the key to its readers too. Then this checkout's own git\n" +
			"config signs every commit with the key: gpg.format ssh, user.signingkey and\n" +
			"commit.gpgsign true. Nothing outside the repository changes, and nothing is\n" +
			"sent. A box that lists the key already is left as it is, so running it again\n" +
			"only sets up signing.\n\n" +
			"--key is the public half, the .pub file (default ~/.ssh/id_ed25519.pub): an\n" +
			"ssh-ed25519, sk-ssh-ed25519@openssh.com or ssh-rsa key. --principal is the\n" +
			"name the boxes report your commits under (default git's user.email).\n\n" +
			"It exits 0 when done, 2 when it refused before writing anything, and 1 when\n" +
			"something failed after it began to write, saying what is written.\n\n" + experimental,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if r.json {
				return &client.Failure{Exit: client.ExitUsage, Message: "signer add prints no JSON"}
			}
			err := signers.Add{
				Key: key, Principal: principal,
				Dir: r.env.Dir, Home: r.env.Home, Run: r.env.Run,
				Stdout: r.env.Stdout, Stderr: r.env.Stderr,
			}.Do(cmd.Context())
			var refused *signers.Refusal
			switch {
			case err == nil:
				return nil
			case cmd.Context().Err() != nil, errors.Is(err, context.Canceled):
				return errInterrupted
			case errors.As(err, &refused):
				return &client.Failure{Exit: client.ExitUsage, Message: refused.Message}
			}
			return &client.Failure{Exit: client.ExitFailed, Message: termtext.From(err.Error()).String()}
		},
	}
	c.Flags().StringVar(&key, "key", "", "your public key, the .pub file (default ~/.ssh/id_ed25519.pub)")
	c.Flags().StringVar(&principal, "principal", "", "the name the boxes report your commits under (default git's user.email)")
	return c
}
