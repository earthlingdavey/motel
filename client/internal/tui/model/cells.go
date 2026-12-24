package model

import (
	"strconv"
	"strings"
)

// The state × surface table: each state's words on each surface that
// says it, in maps keyed by the state. A state with no row fails `make
// lint` (exhaustive, on the literals marked so), and a test holds every
// literal here to the mark.

// linkCells is the title's right side, its freshness word: never colour
// alone.
//
//exhaustive:enforce
var linkCells = map[Link]func(BoxStatus) Line{
	LinkTouch: fixed(Warn, "TOUCH YOUR KEY to sign"),
	LinkSigning: func(b BoxStatus) Line {
		return Line{ownC("waiting "+Ago(b.Now.Sub(b.SigningAt))+" for the key to sign · "+b.ago(), Warn)}
	},
	LinkSignedOut: fixed(Bad, "SIGNED OUT: refused, or no motel box here · r asks again"),
	LinkNotSigned: fixed(Bad, "NOT SIGNED: r signs again"),
	LinkBadCert:   fixed(Bad, "STOPPED: the certificate did not verify · r tries again"),
	// 57 cells: every word here fits the smallest window, 60, the left
	// side giving way before it.
	LinkOtherKey: fixed(Bad, "STOPPED: answered about another key or box · r asks again"),
	LinkSlowed: func(b BoxStatus) Line {
		// The box's word, an hour if it says so: until when, counting down.
		return Line{ownC("slowed by the box (429) until "+hms(b.Now.Add(b.SlowIn))+" UTC · "+Ago(b.SlowIn)+" left", Warn)}
	},
	LinkUnheardSilent: silent,
	LinkSilent:        silent,
	LinkUnheard:       slow,
	LinkSlow:          slow,
	LinkWaiting: func(b BoxStatus) Line {
		return Line{ownC("waiting "+Ago(b.Waiting)+" for an answer · "+b.ago(), Warn)}
	},
	// 53 cells: the tiny mark beside it fits 60.
	LinkPaused:      fixed(Warn, "PAUSED (idle 10m), alerts still read: any key resumes"),
	LinkPausedBlind: fixed(Warn, "PAUSED (idle 10m): any key resumes"),
	LinkRetrying: func(b BoxStatus) Line {
		if b.MeFailedAfterR {
			return Line{ownC("asked again: whoami failed", Warn)}
		}
		return Line{own("asking again after the stop…")}
	},
	LinkBack:         func(b BoxStatus) Line { return Line{ownC("back · "+hms(b.BackAt), Good)} },
	LinkRefusedFirst: fixed(Bad, "REFUSED: no read answered yet"),
	LinkRefused:      func(b BoxStatus) Line { return Line{ownC("refused · last answer "+b.ago(), Warn)} },
	LinkAsking:       fixed(Plain, "asking…"),
	LinkLive:         func(b BoxStatus) Line { return Line{own("live · " + b.ago())} },
}

// answering is what a box is in the title's count of the boxes that
// answer, under all.
type answering int

const (
	answersNot answering = iota
	stillAsked
	answers
	// In a pause its words are drawn in place of the count.
	pausedRead
	pausedBlind
)

// linkAnswering is each Link's part in that count, but for what
// BoxStatus.answering reads beside the Link.
//
//exhaustive:enforce
var linkAnswering = map[Link]answering{
	LinkTouch:         stillAsked,
	LinkSigning:       stillAsked,
	LinkSignedOut:     answersNot,
	LinkNotSigned:     answersNot,
	LinkBadCert:       answersNot,
	LinkOtherKey:      answersNot,
	LinkSlowed:        answersNot,
	LinkUnheardSilent: answersNot,
	LinkSilent:        answersNot,
	LinkUnheard:       answersNot,
	LinkSlow:          answersNot,
	LinkWaiting:       answersNot,
	LinkPaused:        pausedRead,
	LinkPausedBlind:   pausedBlind,
	LinkRetrying:      stillAsked, // until whoami has failed after r
	LinkBack:          answers,
	LinkRefusedFirst:  answersNot,
	LinkRefused:       answers, // other reads were answered
	LinkAsking:        stillAsked,
	LinkLive:          answers,
}

// linkPrompt is the title's right side in a run of several while the
// key is asked for a box (Asked), whichever box is selected: the box
// by its prompt name, with no age, since it may not be the box shown.
// Nil where the key is not asked.
//
//exhaustive:enforce
var linkPrompt = map[Link]func(BoxStatus, string) Line{
	LinkTouch: func(_ BoxStatus, n string) Line { return Line{ownC("TOUCH YOUR KEY to sign for "+n, Warn)} },
	LinkSigning: func(b BoxStatus, n string) Line {
		return Line{ownC("waiting "+Ago(b.Now.Sub(b.SigningAt))+" for the key to sign for "+n, Warn)}
	},
	LinkSignedOut:     nil,
	LinkNotSigned:     nil,
	LinkBadCert:       nil,
	LinkOtherKey:      nil,
	LinkSlowed:        nil,
	LinkUnheardSilent: nil,
	LinkSilent:        nil,
	LinkUnheard:       nil,
	LinkSlow:          nil,
	LinkWaiting:       nil,
	LinkPaused:        nil,
	LinkPausedBlind:   nil,
	LinkRetrying:      nil,
	LinkBack:          nil,
	LinkRefusedFirst:  nil,
	LinkRefused:       nil,
	LinkAsking:        nil,
	LinkLive:          nil,
}

func fixed(c Class, s string) func(BoxStatus) Line {
	return func(BoxStatus) Line { return Line{ownC(s, c)} }
}

// silent is the word for a run of no answer: since when, when the box
// has answered before (one heard and never answered, a 429 or a 403
// first, says never), and when it is asked again.
func silent(b BoxStatus) Line {
	l := "STALE · " + b.ago()
	if !b.Last.IsZero() {
		l += ": no answer since " + hms(b.Last)
	}
	return Line{ownC(l+", retry in "+Ago(b.RetryIn), Bad)}
}

func slow(b BoxStatus) Line { return Line{ownC("slow · "+b.ago(), Warn)} }

func (b BoxStatus) ago() string {
	if b.Last.IsZero() {
		return "never"
	}
	return Ago(b.Now.Sub(b.Last)) + " ago"
}

// WhoCell is the title's who words for a Who state, as forms: Long, a
// value after it (Why, cut at its end), Short (nil where there is no
// shorter form), and for words that lead into the person (Lead) Bare,
// the form without the person, nil where the words say nothing alone.
type WhoCell struct {
	Long, Why, Short, Bare Line
	Lead                   bool
}

//exhaustive:enforce
var whoCells = map[Who]func(BoxStatus) WhoCell{
	WhoAsking: whoWords(Plain, "whoami requesting…"),
	WhoFailedFirst: func(b BoxStatus) WhoCell {
		// The box answers the other reads, but not whoami as the client
		// takes it (a release that is not N.N.N, say).
		return WhoCell{Long: Line{ownC("whoami unknown: ", Warn)}, Why: Line{{T: Capped(failureText(b.Me.Err), 2*LineMax)}}, Short: Line{ownC("whoami unknown", Warn)}}
	},
	WhoHeld: func(b BoxStatus) WhoCell {
		if b.Me.Stale() {
			return WhoCell{Long: Line{ownC("stale: ", Warn)}, Lead: true}
		}
		return WhoCell{Lead: true}
	},
	WhoHeldFailing: func(b BoxStatus) WhoCell {
		// It names whoami, so it is not read as the release's or the
		// person's after it. "failed" is true of each way it can: no
		// answer, a refusal, an answer the client cannot use. Who am I
		// says which.
		st := ""
		if b.Me.Stale() {
			st = ", stale"
		}
		long := "whoami failed; " + Ago(b.Now.Sub(b.Me.At)) + " old" + st + ": "
		return WhoCell{Long: Line{ownC(long, Warn)}, Short: Line{ownC("whoami failed"+st+": ", Warn)}, Bare: Line{ownC("whoami failed"+st, Warn)}, Lead: true}
	},
	// The command's rule: an answer about another key or box names no one
	// here, and nothing said before it is kept (forget).
	WhoOther: whoWords(Warn, "the box answered about another key or box"),
	WhoNone:  whoWords(Plain, "not signed in"),
}

func whoWords(c Class, s string) func(BoxStatus) WhoCell {
	return func(BoxStatus) WhoCell { return WhoCell{Long: Line{ownC(s, c)}} }
}

type accessCell struct {
	// box: the box's tabs open (box, alerts, backups, rules).
	box bool
	// notice is why one of them does not open: tab and me are the tab
	// asked for and who am I's, as the tab row names them.
	notice func(tab, me string, w Who) Line
}

//exhaustive:enforce
var accessCells = map[Access]accessCell{
	AccessUnknown: {notice: func(_, _ string, w Who) Line {
		if w == WhoFailedFirst {
			return Line{ownC("not known whether you view the box: whoami failed", Warn)}
		}
		return Line{ownC("not known yet whether you view the box: whoami has not said", Warn)}
	}},
	AccessBox:  {box: true, notice: func(string, string, Who) Line { return nil }},
	AccessApps: {notice: viewerOnly},
	AccessNone: {notice: viewerOnly},
}

func viewerOnly(tab, me string, _ Who) Line {
	return Line{ownC(tab+" is for a viewer of the box; "+me+" lists your roles", Warn)}
}

// BoxTabs says whether a person with access a may view the box's tabs.
func BoxTabs(a Access) bool { return accessCells[a].box }

// noBoxRole says that whoami has answered and lists no role on the box.
func (a Access) noBoxRole() bool { return a == AccessApps || a == AccessNone }

// Notice is why a tab of the box's (tab, as the tab row names it) does
// not open for a person with access a; me names who am I's tab.
func Notice(a Access, w Who, tab, me string) Line { return accessCells[a].notice(tab, me, w) }

// alertsCells is the title's mark, which the tab row's alerts tab
// carries in its tiny form: the glyph of the worst alert counted and
// how many fire (`✖ 3 firing`, `✖ 3`, `✖3`, `✖`), how many of them are
// new in the long form, `?` (or `as of 10m ago`) when the count is old,
// and nothing when none fires. An old count of none says `0?`, and one
// the box sent with more held `0+`: nothing drawn would read as nothing
// firing.
//
//exhaustive:enforce
var alertsCells = map[Alerts]func(BoxStatus) MarkForms{
	AlertsNothingToWatch: func(BoxStatus) MarkForms { return MarkForms{} },
	AlertsAsking:         fixedMarks(Plain, "alerts…", "alerts…", "…", "…"),
	AlertsNotKnown:       fixedMarks(Warn, "alerts not known", "alerts ?", "?", "?"),
	AlertsNoMonitor:      func(BoxStatus) MarkForms { return MarkForms{Long: Line{ownC("no monitor", Dim)}} },
	AlertsQuietMoreOld: func(b BoxStatus) MarkForms {
		return marks(Plain, b.oldLong("0+ firing"), "0+?", "0+?", "?")
	},
	AlertsQuietMore: fixedMarks(Plain, "0+ firing", "0+", "0+", "?"),
	AlertsQuiet:     func(BoxStatus) MarkForms { return MarkForms{} },
	AlertsQuietOld: func(b BoxStatus) MarkForms {
		return marks(Plain, b.oldLong("0 firing"), "0?", "0?", "?")
	},
	AlertsFiringOld: firing,
	AlertsFiring:    firing,
}

func fixedMarks(c Class, long, short, tiny, glyph string) func(BoxStatus) MarkForms {
	return func(BoxStatus) MarkForms { return marks(c, long, short, tiny, glyph) }
}

func firing(b BoxStatus) MarkForms {
	f := b.Firing
	c := f.Worst.Class()
	if b.Loud {
		c = loud(c)
	}
	n := strconv.Itoa(f.N)
	if f.More {
		n += "+"
	}
	g := f.Worst.Glyph()
	long, short, tiny, glyph := g+" "+n+" firing", g+" "+n, g+n, g
	if f.New > 0 {
		long += ", " + strconv.Itoa(f.New) + " new"
	}
	if b.Alerts == AlertsFiringOld {
		long, short, tiny, glyph = b.oldLong(long), short+"?", tiny+"?", glyph+"?"
	}
	return marks(c, long, short, tiny, glyph)
}

// oldLong is the long form of an old count: with its age, or with ? after
// the number where the count is every box's, which has no time (Total).
func (b BoxStatus) oldLong(long string) string {
	if b.Firing.At.IsZero() {
		return strings.Replace(long, " firing", "? firing", 1)
	}
	return long + " as of " + Ago(b.Now.Sub(b.Firing.At)) + " ago"
}

// Mark is the title's mark.
func (b BoxStatus) Mark() MarkForms { return alertsCells[b.Alerts](b) }

// RowToken is an apps row's words by its status read. Word and Mark
// stand in for the app's own, from its answer, where Word is set; Why
// says the strip gives the read's failure (cannot tell). Token follows
// STATE's word and leads the strip reason, after the answer's age; a
// stale row says it in AGE too, and is dimmed. Aged says AGE gives the
// answer's age.
type RowToken struct {
	Word      string
	Mark      Mark
	Token     string
	Why, Aged bool
}

// rowTokens is each status read's row where the list holds nothing newer:
// with no answer held the app cannot be told; one held after a read that
// gave no usable one keeps its words, with failed until the next answer.
//
//exhaustive:enforce
var rowTokens = map[Read]RowToken{
	ReadNotFound:      unknownRow(""),
	ReadRefused:       {Word: "no access", Mark: MarkNothing, Aged: true},
	ReadFailedStale:   unknownRow("stale"),
	ReadFailedFirst:   unknownRow(""),
	ReadAsking:        {Word: "asking…", Mark: MarkNone},
	ReadStaleDeclined: {Token: "stale", Aged: true},
	ReadDeclined:      {Token: "failed", Aged: true},
	ReadStaleFailing:  {Token: "stale", Aged: true},
	ReadFailing:       {Token: "failed", Aged: true},
	ReadStale:         {Token: "stale", Aged: true},
	ReadFresh:         {Aged: true},
}

func unknownRow(token string) RowToken {
	return RowToken{Word: "unknown", Mark: MarkUnknown, Token: token, Why: true, Aged: true}
}

// linkRow is the reason a Link gives a box's RowMark, RowQuiet for none.
// LinkRetrying is reached only while the stop screen is up, which Row
// reads first.
//
//exhaustive:enforce
var linkRow = map[Link]RowMark{
	LinkTouch:         RowQuiet,
	LinkSigning:       RowQuiet,
	LinkSignedOut:     RowBroken,
	LinkNotSigned:     RowBroken,
	LinkBadCert:       RowBroken,
	LinkOtherKey:      RowBroken,
	LinkSlowed:        RowLinkUnsure,
	LinkUnheardSilent: RowBroken,
	LinkSilent:        RowBroken,
	LinkUnheard:       RowLinkUnsure,
	LinkSlow:          RowLinkUnsure,
	LinkWaiting:       RowLinkUnsure,
	LinkPaused:        RowQuiet,
	LinkPausedBlind:   RowLinkUnsure,
	LinkRetrying:      RowBroken,
	LinkBack:          RowQuiet,
	LinkRefusedFirst:  RowBroken,
	LinkRefused:       RowLinkUnsure,
	LinkAsking:        RowAsking,
	LinkLive:          RowQuiet,
}

// alertsRow is the reason an Alerts state gives a box's RowMark,
// RowQuiet for none: only a fresh count of none.
//
//exhaustive:enforce
var alertsRow = map[Alerts]RowMark{
	AlertsNothingToWatch: RowUnwatched,
	AlertsAsking:         RowAsking,
	AlertsNotKnown:       RowCountUnsure,
	AlertsNoMonitor:      RowUnwatched,
	AlertsQuietMoreOld:   RowCountUnsure,
	AlertsQuietMore:      RowCountUnsure,
	AlertsQuiet:          RowQuiet,
	AlertsQuietOld:       RowCountUnsure,
	AlertsFiringOld:      RowFiring,
	AlertsFiring:         RowFiring,
}

// rowCells is each RowMark's cell on the row, drawn when nothing is
// new. Where the alerts give the mark the cell is the title's mark in
// its glyph form, so the row and the title say the same. `·` is the
// row's own: the title draws nothing there, and on the row nothing drawn
// means none fires and no app needs a look (marked).
//
//exhaustive:enforce
var rowCells = map[RowMark]func(BoxStatus) Line{
	RowBroken:      fixed(Bad, "✖"),
	RowFiring:      glyph,
	RowLinkUnsure:  fixed(Warn, "?"),
	RowCountUnsure: glyph,
	RowAsking:      fixed(Plain, "…"),
	RowUnwatched:   fixed(Dim, "·"),
	RowQuiet:       func(BoxStatus) Line { return nil },
}

func glyph(b BoxStatus) Line { return b.Mark().Glyph }

// RowWords is every BoxNeed's words in help, in BoxNeed's order.
func RowWords() string {
	var w []string
	for n := NeedBroken; n <= NeedNone; n++ {
		w = append(w, needCells[n].help)
	}
	return strings.Join(w, "; ")
}

// rowNeed is the BoxNeed each RowMark gives.
//
//exhaustive:enforce
var rowNeed = map[RowMark]BoxNeed{
	RowBroken:      NeedBroken,
	RowFiring:      NeedWarning, // or by the worst alert (marked)
	RowLinkUnsure:  NeedUnsure,
	RowCountUnsure: NeedUnsure,
	RowAsking:      NeedAsking,
	RowUnwatched:   NeedUnwatched,
	RowQuiet:       NeedNone,
}

// countLook is the kind of the boxes that need the person.
const countLook = "need a look"

// needCells is each BoxNeed's cell where the apps list gives it (where
// the RowMark does, the cell is rowCells'; nil where only that can), the
// kind the list's summary counts the box as, "" for none, and the mark's
// words in help.
//
//exhaustive:enforce
var needCells = map[BoxNeed]struct {
	cell        func(BoxStatus) Line
	count, help string
}{
	NeedBroken:    {nil, countLook, "✖ stopped, refusing every read, or not answering"},
	NeedCritical:  {appMark, countLook, "✖ a critical alert fires, or an app has ✖ on its apps tab"},
	NeedWarning:   {appMark, countLook, "▲ a warning fires, or an app has ▲ there, and ? after ✖ or ▲ when the count or the list it is from is old"},
	NeedUnsure:    {rowCells[RowLinkUnsure], "not known", "? slow, slowed, waited for or refusing a read, paused with no fresh read, alerts not known, or their count old or not whole, or the list of apps not known, old, or without what each app needs, as from a box older than v0.8.0"},
	NeedMoving:    {appMark, countLook, "⟳ a deploy is on its way"},
	NeedAsking:    {rowCells[RowAsking], "asking", "… still asking"},
	NeedUnwatched: {nil, "not watched", "· no alerts are watched"},
	NeedNone:      {nil, "", "no mark: no alert fires and no app needs a look, by fresh reads"},
}

// appMark is the worst app's mark, with ? when the list is old.
func appMark(b BoxStatus) Line {
	g := b.Look.Worst.Glyph()
	if b.Look.Old {
		g += "?"
	}
	return Line{ownC(g, b.Look.Worst.Class())}
}

// linkWords is STATE in the list of boxes, in the class of the title's
// words for that Link (BoxStatus.state).
//
//exhaustive:enforce
var linkWords = map[Link]string{
	LinkTouch:         "touch your key",
	LinkSigning:       "waiting for key",
	LinkSignedOut:     "signed out",
	LinkNotSigned:     "not signed",
	LinkBadCert:       "bad certificate",
	LinkOtherKey:      "another key or box",
	LinkSlowed:        "slowed (429)",
	LinkUnheardSilent: "no answer",
	LinkSilent:        "no answer",
	LinkUnheard:       "slow",
	LinkSlow:          "slow",
	LinkWaiting:       "waiting",
	LinkPaused:        "paused",
	LinkPausedBlind:   "paused",
	LinkRetrying:      "asking again",
	LinkBack:          "back",
	LinkRefusedFirst:  "refused",
	LinkRefused:       "refused",
	LinkAsking:        "asking…",
	LinkLive:          "live",
}

// lookCells is each Look's BoxNeed, whatever its apps' marks, and APPS
// and LOOK in the list of boxes.
//
//exhaustive:enforce
var lookCells = map[Look]struct {
	need  BoxNeed
	cells func(BoxLook) (apps, look Line)
}{
	LookAsking:    {NeedAsking, func(BoxLook) (Line, Line) { return Line{own("…")}, Line{own("…")} }},
	LookNotKnown:  {NeedUnsure, func(BoxLook) (Line, Line) { return Line{ownC("?", Warn)}, Line{ownC("?", Warn)} }},
	LookNoSummary: {NeedUnsure, func(l BoxLook) (Line, Line) { return l.count(l.Apps), Line{ownC("?", Warn)} }},
	LookOld:       {NeedUnsure, lookCounts},
	LookKnown:     {NeedNone, lookCounts},
}

func lookCounts(l BoxLook) (apps, look Line) { return l.count(l.Apps), l.count(l.Need) }

func (l BoxLook) count(n int) Line {
	if l.Old {
		return Line{own(strconv.Itoa(n) + "?")}
	}
	return Line{own(strconv.Itoa(n))}
}

// alertsWords is ALERTS in the list of boxes: the title mark's tiny
// form, and a word where the title draws none.
//
//exhaustive:enforce
var alertsWords = map[Alerts]func(BoxStatus) Line{
	AlertsNothingToWatch: fixed(Dim, "not watched"),
	AlertsAsking:         tiny,
	AlertsNotKnown:       tiny,
	AlertsNoMonitor:      func(b BoxStatus) Line { return b.Mark().Long },
	AlertsQuietMoreOld:   tiny,
	AlertsQuietMore:      tiny,
	AlertsQuiet:          fixed(Plain, "0"),
	AlertsQuietOld:       tiny,
	AlertsFiringOld:      tiny,
	AlertsFiring:         tiny,
}

func tiny(b BoxStatus) Line { return b.Mark().Tiny }

// youCells is YOU in the list of boxes: its words, which the roles
// follow where an answer is held (WhoHeld, WhoHeldFailing).
//
//exhaustive:enforce
var youCells = map[Who]func(BoxStatus) Line{
	WhoAsking:      fixed(Plain, "…"),
	WhoFailedFirst: fixed(Warn, "whoami failed"),
	WhoHeld: func(b BoxStatus) Line {
		if b.MeOld {
			return Line{ownC("stale: ", Warn)}
		}
		return nil
	},
	WhoHeldFailing: fixed(Warn, "whoami failed: "),
	WhoOther:       fixed(Warn, "not known"),
	WhoNone:        fixed(Plain, "not known"),
}
