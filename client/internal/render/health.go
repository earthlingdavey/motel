package render

import (
	"io"
	"time"

	"github.com/smallhoursorg/motel/client/internal/termtext"
)

// Health is GET /_motel/health's body, as a person reads it.
type Health struct {
	// Host is the box asked; At is when it answered.
	Host termtext.Text
	At   time.Time
	Rows []HealthRow
}

// HealthRow is one row: its head the client's words (a row or state
// the client does not know quoted, as not known), the box's sentence
// and what to do on labelled lines of their own.
type HealthRow struct {
	Name, State, Read string
	Says, Do          termtext.Text
}

// HealthClaim is said last: the rows are what the box read of itself.
const HealthClaim = "This is the box's own claim, only as honest as the box."

// WriteHealth writes the box's health: a head line, then each row, its
// head the client's words and the box's text on labelled lines,
// capped, then whose claim it is.
func WriteHealth(w io.Writer, h Health) error {
	p := &printer{w: w}
	p.line("%s says of itself (at %s UTC):", h.Host, h.At.UTC().Format("2006-01-02 15:04:05"))
	for _, r := range h.Rows {
		p.line("%-17s %-15s %s", r.Name, r.State, r.Read)
		p.line("    says  %s", capped(r.Says))
		if !r.Do.Empty() {
			p.line("    do    %s", capped(r.Do))
		}
	}
	p.line("%s", HealthClaim)
	return p.err
}

// WriteRelease writes the client's line on the latest release, cut at
// LineMax as a box's value is; "" writes nothing.
func WriteRelease(w io.Writer, line string) error {
	if line == "" {
		return nil
	}
	p := &printer{w: w}
	p.line("%s", capped(termtext.From(line)))
	return p.err
}
