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
	// Newest is the client's line on the newest release, said after
	// the moteld release row (or the last row, without one); "" says
	// nothing.
	Newest string
}

// HealthRow is one row: its head the client's words (a row or state
// the client does not know quoted, as not known), the box's sentence
// and what to do on labelled lines of their own.
type HealthRow struct {
	Name, State, Read string
	Says, Do          termtext.Text
	// Release marks the moteld release row, which the newest release's
	// line follows.
	Release bool
}

// HealthClaim is said last: the rows are what the box read of itself.
const HealthClaim = "This is the box's own claim, only as honest as the box."

// WriteHealth writes the box's health: a head line, then each row, its
// head the client's words and the box's text on labelled lines,
// capped, then whose claim it is.
func WriteHealth(w io.Writer, h Health) error {
	p := &printer{w: w}
	p.line("%s says of itself (at %s UTC):", h.Host, h.At.UTC().Format("2006-01-02 15:04:05"))
	after := len(h.Rows) - 1
	for i, r := range h.Rows {
		if r.Release {
			after = i
		}
	}
	for i, r := range h.Rows {
		p.line("%-17s %-15s %s", r.Name, r.State, r.Read)
		p.line("    says  %s", capped(r.Says))
		if !r.Do.Empty() {
			p.line("    do    %s", capped(r.Do))
		}
		if i == after && h.Newest != "" {
			p.line("    %s", h.Newest)
		}
	}
	if len(h.Rows) == 0 && h.Newest != "" {
		p.line("    %s", h.Newest)
	}
	p.line("%s", HealthClaim)
	return p.err
}
