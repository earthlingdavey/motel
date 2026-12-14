package cli

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/smallhoursorg/motel/client/internal/render"
	"github.com/smallhoursorg/motel/client/internal/termtext"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

func (r *runner) boxHealth() *cobra.Command {
	var t target
	c := &cobra.Command{
		Use:   "health",
		Short: "What moteld last read of the box's own health, row by row (experimental)",
		Long: "box health reads GET /_motel/health, for a person with the health role: what\n" +
			"moteld last read of the box it runs on, a row for each read (security updates, a\n" +
			"reboot waiting, when updates install, the moteld release running and installed,\n" +
			"the clock, failed units), each ok, look or could not tell, or told and not\n" +
			"judged (the window; security updates where moteld cannot prove an ok), with\n" +
			"when it was read and, beside a look, a command to run on the box. It exits 0\n" +
			"whatever the rows say. It is asked with your own key only: with MOTEL_TOKEN\n" +
			"set, name the key with --key.\n\n" + experimental,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := r.client(cmd.Context(), &t, nil, "", "box health")
			if err != nil {
				return err
			}
			h, ans, err := c.Health(cmd.Context())
			if err != nil {
				return fail(err)
			}
			if r.json {
				return r.emit(ans.Body)
			}
			return render.WriteHealth(r.env.Stdout, healthView(h, c.Box.Host))
		},
	}
	t.flags(c)
	return c
}

// healthNames are the client's names of the rows it knows.
var healthNames = map[string]string{
	wire.HealthSecurityUpdates: "security updates",
	wire.HealthReboot:          "reboot",
	wire.HealthWindow:          "window",
	wire.HealthMoteldRelease:   "moteld release",
	wire.HealthClock:           "clock",
	wire.HealthFailedUnits:     "failed units",
}

// healthStates are the client's words for the states it knows.
var healthStates = map[string]string{
	wire.HealthOK:           "ok",
	wire.HealthLook:         "look",
	wire.HealthCouldNotTell: "could not tell",
	wire.HealthFact:         "fact",
}

// healthView names the host asked for. A row's head is the client's
// words; an id or a state the client does not know (a later box's,
// held to a word's grammar) is quoted and said as not known, never as
// ok. The box's sentences are its text, labelled and capped where they
// are printed.
func healthView(h wire.Health, asked string) render.Health {
	v := render.Health{Host: tx(asked), At: h.At}
	for _, row := range h.Rows {
		name, known := healthNames[row.ID]
		if !known {
			name = termtext.Quote(row.ID).String()
		}
		state, known := healthStates[row.State]
		if !known {
			state = "not known: " + termtext.Quote(row.State).String()
		}
		read := "not read yet"
		if row.ReadAt != nil {
			read = "read " + row.ReadAt.UTC().Format(time.DateOnly+" 15:04") + " UTC"
		}
		v.Rows = append(v.Rows, render.HealthRow{Name: name, State: state, Read: read, Says: tx(row.Says), Do: tx(row.Do)})
	}
	return v
}
