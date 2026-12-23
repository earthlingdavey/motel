// Package model is the TUI with no library under it: what the screens
// read from a box, when they read it, and what they show, as views of
// termtext.Text. It reads the box only through Client, one method per
// motel command, and only through the reads in Actions, each of
// which names its command (TestActionsAreCommands). It imports neither
// the client package nor any transport, nor a terminal library: the one
// file that starts the TUI (cli/tui.go) gives it a Client over the
// client package's reads (TestTUIImports).
package model

import (
	"context"
	"time"

	"github.com/smallhoursorg/motel/liveswap/wire"
)

// Client is one method per command the TUI reads with: whoami, apps,
// status <app>, deploys <app> <version>, box status, backup status,
// monitor alerts --app <app>, monitor alerts, monitor rules --app
// <app>, monitor rules, metrics <app> --range, box metrics --range.
// Each returns the box's value and its body as received. An error is a
// *Failure, or the context's own when it ended.
type Client interface {
	WhoAmI(ctx context.Context) (Got[wire.WhoAmI], error)
	// Apps is the apps the box lists, each with its summary, or none
	// where the box sent none the client takes.
	Apps(ctx context.Context) (Got[wire.Apps], error)
	Status(ctx context.Context, app string) (Got[wire.Status], error)
	Deploy(ctx context.Context, app, version string) (Got[wire.DeployResult], error)
	BoxStatus(ctx context.Context) (Got[wire.BoxStatus], error)
	// Backups is what the box says of its backups: its own claim.
	Backups(ctx context.Context) (Got[wire.Backups], error)
	// Alerts is an app's alerts, as the box's Alertmanager holds them.
	Alerts(ctx context.Context, app string) (Got[wire.Alerts], error)
	// BoxAlerts is what the box's Alertmanager holds: every alert and
	// every silence.
	BoxAlerts(ctx context.Context) (Got[wire.BoxAlerts], error)
	// Rules is the rules the box alerts on that apply to an app, with
	// its numbers; BoxRules every rule, with every number.
	Rules(ctx context.Context, app string) (Got[wire.Rules], error)
	BoxRules(ctx context.Context) (Got[wire.Rules], error)
	// Series is an app's numbers over a window, one of SeriesRanges.
	Series(ctx context.Context, app, rng string) (Got[wire.Series], error)
	// BoxSeries is the box's own numbers over a window.
	BoxSeries(ctx context.Context, rng string) (Got[wire.Series], error)
	// Logs is an app's own lines: its newest (after ""), or those after
	// the cursor an earlier answer gave.
	Logs(ctx context.Context, app, after string) (Got[wire.Logs], error)
}

// Got is one answer: the value, the body as received, and when it
// came (stamped by the session on its clock).
type Got[T any] struct {
	V    T
	Body []byte
	At   time.Time
}

// Failure is a read that did not get its answer: what the client said
// of it, and what it means to the engine.
type Failure struct {
	Kind Fail
	// Message is the client's own sentence, with whatever the box sent
	// in it already made safe or quoted.
	Message string
	// RetryAfter is a 429's wait, or a FailBusy's; zero when the box gave
	// none.
	RetryAfter time.Duration
}

func (f *Failure) Error() string { return f.Message }

// Fail is a kind of failure.
type Fail int

// The kinds.
const (
	// FailNoAnswer: the box did not answer, or something in front of it
	// answered for it (a gateway's 5xx): that read backs off, and every
	// read once reads of two jobs got none (Engine.misses).
	FailNoAnswer Fail = iota
	// FailThis: this read alone (a 409, say); asked again in its turn.
	FailThis
	// FailForbidden and FailNotFound: a 403, a 404; not asked again
	// until the person asks (ctrl-r).
	FailForbidden
	FailNotFound
	// FailSlowed: a 429.
	FailSlowed
	// FailSignedOut: a refusal that stood. FailNotSigned: no token could be
	// signed. FailCertificate: a certificate that did not verify. Each
	// stops every read.
	FailSignedOut
	FailNotSigned
	FailCertificate
	// FailAboutAnother: whoami answered about another key than the one
	// that signed, or as another box than the one asked (the whoami
	// command's rule, AboutAnother). Nothing a box says is about this
	// key then: every read stops, as for a refusal, until r.
	FailAboutAnother
	// FailUnusable: the box answered, and the answer could not be used
	// (a value that did not read, a body over the cap, not moteld's
	// shape). Said on its row or screen; nothing else backs off, and the
	// box is not said to be silent.
	FailUnusable
	// FailNotSent: the client failed this read alone without sending
	// anything (an app or a version outside the client's grammar, a read
	// no command makes).
	// Nothing came from the box, so nothing is known of it: a run of no
	// answer goes on.
	FailNotSent
	// FailBusy: a logs read's 503 that says why in JSON and names a wait
	// of a minute or less (client.Logs): the box's four logs read slots
	// taken, by anyone, or moteld still starting after a restart, which
	// the client cannot tell apart. This read alone is asked again after
	// the wait, or at its own interval when that is longer. Nothing else
	// slows, as a 429 slows the session; and it is not counted as an
	// answer from the box (Done, Fetch), since a starting moteld's 503 to
	// any other read is no answer, and would otherwise end a run of no
	// answer at each logs read.
	FailBusy
)
