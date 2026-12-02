package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/smallhoursorg/motel/client/internal/client"
	"github.com/smallhoursorg/motel/client/internal/template"
	"github.com/smallhoursorg/motel/client/internal/termtext"
)

const templateExperimental = "Every command is experimental: its arguments, output and exit codes can change\n" +
	"in any release until a release's notes say otherwise. The human output is\n" +
	"never a contract. --json prints {\"template\":...,\"dir\":...} once it is written,\n" +
	"and {\"error\":...} holding motel's own sentence, the one stderr prints, when not.\n\n" +
	"Exit codes: 0 written; 1 a write failed, and the directory holds part of it;\n" +
	"2 nothing written (usage, a directory not empty, a first write that failed)."

// TemplateWritten is `motel template … --json`.
type TemplateWritten struct {
	Template string `json:"template"`
	// Dir is the directory as it was typed.
	Dir string `json:"dir"`
}

func (r *runner) template() *cobra.Command {
	c := &cobra.Command{
		Use:   "template",
		Short: "Write the start of a box repository or of a Node app (experimental)",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(*cobra.Command, []string) error {
			return &client.Failure{Exit: client.ExitUsage, Message: "template needs one: motel template box <dir>, or motel template node <dir>"}
		},
	}
	c.AddCommand(
		r.templateOf("box", "the start of a box repository", "examples/box"),
		r.templateOf("node", "the start of a Node app", "examples/node"),
	)
	return c
}

func (r *runner) templateOf(name, what, example string) *cobra.Command {
	return &cobra.Command{
		Use:   name + " <dir>",
		Short: "Write " + what + " into <dir> (experimental)",
		Long: "template " + name + " writes " + what + " into <dir>, which it makes when it does\n" +
			"not exist and which must be empty when it does: " + example + " of motel's\n" +
			"repository at this release, every file byte for byte, executable where git\n" +
			"has it so. It writes nothing else, and sends nothing.\n\n" + templateExperimental,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(_ *cobra.Command, args []string) error {
			dir := args[0]
			if dir == "" {
				return &client.Failure{Exit: client.ExitUsage, Message: "<dir> is empty: name a directory, . for this one"}
			}
			at := dir
			if !filepath.IsAbs(at) {
				at = filepath.Join(r.env.Dir, at)
			}
			shown := termtext.From(dir).String()
			files, err := template.Write(name, at)
			if errors.Is(err, template.ErrNotEmpty) {
				return &client.Failure{Exit: client.ExitUsage, Message: shown + " is not empty: name a new directory, or an empty one"}
			}
			if err != nil {
				msg := "writing the " + name + " template into " + shown + ": " + termtext.From(err.Error()).String()
				if entries, _ := os.ReadDir(at); len(entries) > 0 {
					return &client.Failure{Exit: client.ExitFailed, Message: msg + "; it holds part of the template now: empty it, and run this again"}
				}
				return &client.Failure{Exit: client.ExitUsage, Message: msg}
			}
			// Written, so exit 0 whether or not stdout takes the line.
			if r.json {
				b, _ := json.Marshal(TemplateWritten{Template: name, Dir: dir})
				_ = r.emit(b)
				return nil
			}
			_, _ = fmt.Fprintf(r.env.Stdout, "Wrote the %s template of motel %s into %s: %d files.\n", name, r.env.Version, shown, len(files))
			return nil
		},
	}
}
