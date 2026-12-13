package wire

import "time"

// Health is GET /_motel/health's body: what moteld last read of the box
// it runs on, row by row (boxhealth/DESIGN-boxhealth.md). The reads run
// on moteld's own tick; a request is given what they last found, and
// never starts one. Experimental: its fields may change until a
// release's notes say otherwise.
type Health struct {
	// At is when the answer was made, which a row's age is reckoned
	// from.
	At time.Time `json:"at"`
	// Rows are in a fixed order, one per HealthRow ID below.
	Rows []HealthRow `json:"rows"`
}

// HealthRow is one fact about the box and the box's judgement of it.
type HealthRow struct {
	// ID names the row: one of the HealthID values below. A later box
	// may add a row; a client shows an ID it does not know by its word.
	ID string `json:"id" text:"moteld"`
	// State is HealthOK, HealthLook, HealthCouldNotTell or HealthFact.
	// A client reads a word it does not know as not knowing.
	State string `json:"state" text:"moteld"`
	// ReadAt is when the row was last read; absent before its first
	// read. A row older than its bound is sent as HealthCouldNotTell.
	ReadAt *time.Time `json:"read_at,omitempty"`
	// Says is what the read found, in one line: moteld's sentence,
	// holding other programs' words (a package's name, a unit's).
	Says string `json:"says" text:"passes"`
	// Do is, on a look or a could not tell, one command to run on the
	// box. The client shows it and runs nothing.
	Do string `json:"do,omitempty" text:"moteld"`
}

// The states of a row. A fact is told and not judged: neither ok nor
// look, and it carries no Do.
const (
	HealthOK           = "ok"
	HealthLook         = "look"
	HealthCouldNotTell = "could_not_tell"
	HealthFact         = "fact"
)

// The rows, in the order they are sent.
const (
	HealthSecurityUpdates = "security_updates"
	HealthReboot          = "reboot"
	HealthWindow          = "window"
	HealthMoteldRelease   = "moteld_release"
	HealthClock           = "clock"
	HealthFailedUnits     = "failed_units"
)

// HealthRows are the row IDs in their order.
var HealthRows = []string{HealthSecurityUpdates, HealthReboot, HealthWindow, HealthMoteldRelease, HealthClock, HealthFailedUnits}
