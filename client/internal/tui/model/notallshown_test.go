package model

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// specSilent is STATE of each Link of a box that does not answer, "" where
// it answers. LinkRetrying's is once whoami has failed after r, and
// LinkLive's and LinkBack's where the answers cannot be used.
//
//exhaustive:enforce
var specSilent = map[Link]string{
	LinkSignedOut: "signed out", LinkNotSigned: "not signed", LinkBadCert: "bad certificate", LinkOtherKey: "another key or box",
	LinkSlowed: "slowed (429)", LinkUnheardSilent: "no answer", LinkSilent: "no answer", LinkUnheard: "slow", LinkSlow: "slow",
	LinkWaiting: "waiting", LinkRefusedFirst: "refused", LinkRetrying: "whoami failed", LinkLive: "unusable answer", LinkBack: "unusable answer",
	LinkTouch: "", LinkSigning: "", LinkAsking: "", LinkPaused: "", LinkPausedBlind: "", LinkRefused: "",
}

// specLack is what the line says of a box in a state, with no row and with
// some, "" for nothing; link: with no row, one that does not answer is
// named by specSilent.
type specLack struct {
	link       bool
	none, some string
}

//exhaustive:enforce
var specLookLacks = map[Look]specLack{
	LookAsking:    {true, "not read yet", ""},
	LookNotKnown:  {true, "list failed", ""},
	LookNoSummary: {false, "", ""},
	LookOld:       {true, "had no app", ""},
	LookKnown:     {false, "", ""},
}

//exhaustive:enforce
var specAlertsLacks = map[Alerts]specLack{
	AlertsNothingToWatch: {false, "not watched", ""},
	AlertsAsking:         {true, "not all read yet", "in part"},
	AlertsNotKnown:       {true, "alerts not known", "in part"},
	AlertsNoMonitor:      {false, "no monitor", ""},
	AlertsQuiet:          {false, "", ""},
	AlertsQuietOld:       {true, "had no alert", ""},
	AlertsQuietMore:      {false, "in part", "in part"},
	AlertsQuietMoreOld:   {true, "in part", "in part"},
	AlertsFiring:         {false, "in part", ""},
	AlertsFiringOld:      {true, "in part", ""},
}

func (s specLack) words(silent string, rows int) string {
	switch {
	case rows > 0:
		return s.some
	case s.link && silent != "":
		return silent
	}
	return s.none
}

// lackLinks calls f for every Link, with whoami failed after r or not, with
// answers that cannot be used where the Link may have such, and with a last
// answer that is new, an hour old or none; silent is what the line says of
// the box's link, "" where it answers.
func lackLinks(f func(b BoxStatus, silent string)) {
	for l := LinkTouch; l <= LinkLive; l++ {
		live := l == LinkLive || l == LinkBack
		for _, failed := range []bool{false, true} {
			for _, unusable := range []bool{false, true} {
				if unusable && !live {
					continue
				}
				silent := specSilent[l]
				if l == LinkRetrying && !failed || live && !unusable {
					silent = ""
				}
				for _, last := range []time.Time{titleNow, titleNow.Add(-time.Hour), {}} {
					b := rowStatus(l, AlertsQuiet, false, false, MarkBroken)
					b.MeFailedAfterR, b.Unusable, b.Last = failed, unusable, last
					f(b, silent)
				}
			}
		}
	}
}

// lackLine is the line of prod, with the Lack l, beside dev, with none.
func lackLine(l Lack, b BoxStatus) Line {
	dev := rowStatus(LinkLive, AlertsQuiet, false, false, MarkBroken)
	return notAllShown([]Lack{LackNone, l}, hostsOf("dev", "prod"), []BoxStatus{dev, b}, 60, oneCell)
}

func checkLackLine(t *testing.T, what string, l Lack, b BoxStatus, want string) {
	t.Helper()
	got := lackLine(l, b)
	if want == "" {
		if got != nil {
			t.Errorf("%s: %q, want no line", what, got.Text())
		}
		return
	}
	if got.Text() != "not all shown: prod "+want {
		t.Errorf("%s: %q, want prod %s", what, got.Text(), want)
	}
	for _, s := range got {
		if s.C != Plain {
			t.Errorf("%s: %q is of class %d", what, s.T, s.C)
		}
	}
}

// TestAppsLack: what the line above the apps says of a box in every state.
func TestAppsLack(t *testing.T) {
	t.Parallel()
	lackLinks(func(b BoxStatus, silent string) {
		for look := LookAsking; look <= LookKnown; look++ {
			for _, rows := range []int{0, 1, 12} {
				for _, refused := range []bool{false, true} {
					b.Look = BoxLook{Look: look, Apps: rows, Worst: MarkNone}
					want := specLookLacks[look].words(silent, rows)
					if refused && want == "list failed" {
						want = "list refused"
					}
					what := fmt.Sprintf("link %d (whoami failed %v, unusable %v), look %d, %d rows, refused %v", b.Link, b.MeFailedAfterR, b.Unusable, look, rows, refused)
					checkLackLine(t, what, appsLack(b, rows, refused), b, want)
				}
			}
		}
	})
}

// TestAlertsLack: what the line above the alerts says of a box in every
// state.
func TestAlertsLack(t *testing.T) {
	t.Parallel()
	lackLinks(func(b BoxStatus, silent string) {
		for a := AlertsNothingToWatch; a <= AlertsFiring; a++ {
			for _, rows := range []int{0, 1, 12} {
				for _, more := range []bool{false, true} {
					for _, dropped := range []bool{false, true} {
						b.Alerts, b.Firing.More = a, more
						want := specAlertsLacks[a].words(silent, rows)
						if want == "" && (more || dropped) {
							want = "in part"
						}
						what := fmt.Sprintf("link %d (whoami failed %v, unusable %v), alerts %d, %d rows, more %v, dropped %v", b.Link, b.MeFailedAfterR, b.Unusable, a, rows, more, dropped)
						checkLackLine(t, what, alertsLack(b, rows, dropped), b, want)
					}
				}
			}
		}
	})
}

// TestLackSaysState: a box named for its link has the words of its STATE
// in the list of boxes, whether its stop screen is up or not.
func TestLackSaysState(t *testing.T) {
	t.Parallel()
	named := 0
	lackLinks(func(b BoxStatus, silent string) {
		if silent == "" {
			return
		}
		named++
		for _, b.StopUp = range []bool{false, true} {
			b.Look.Look = LookAsking
			state := NewBoxesView([]*Session{{Host: "prod.example.com"}}, []BoxStatus{b}, 120, oneCell).Rows[0].Cells[BoxColState].Text()
			if state != silent {
				t.Errorf("link %d: STATE is %q, want %q", b.Link, state, silent)
			}
			checkLackLine(t, fmt.Sprintf("link %d, stop screen %v", b.Link, b.StopUp), appsLack(b, 0, false), b, silent)
		}
	})
	// 11 Links that never answer, twice, LinkRetrying once whoami has
	// failed, and LinkLive and LinkBack with either; three ages of each.
	if named != (11*2+1+2*2)*3 {
		t.Errorf("%d statuses do not answer", named)
	}
}

// TestNotAllShown: the line as it is drawn.
func TestNotAllShown(t *testing.T) {
	t.Parallel()
	link := func(l Link) BoxStatus { return rowStatus(l, AlertsQuiet, false, false, MarkBroken) }
	unusable := link(LinkLive)
	unusable.Unusable = true
	asking := rowStatus(LinkLive, AlertsAsking, false, false, MarkBroken)
	failed := link(LinkLive)
	failed.Look = BoxLook{Look: LookNotKnown, Worst: MarkNone}
	quiet := link(LinkLive)

	nine := hostsOf("dev", "prod", "shop", "staging", "old", "legacy", "cert", "mirror", "www")
	nineLacks := []Lack{0, 0, 0, LackLink, LackLink, 0, LackLink, LackLink, LackLink}
	nineSts := []BoxStatus{quiet, quiet, quiet, link(LinkSignedOut), link(LinkSilent), quiet, link(LinkBadCert), link(LinkOtherKey), unusable}
	grants := hostsOf("dev", "www", "customer-portal-eu-production", "customer-portal-us-production")
	part, asked := slices.Repeat([]Lack{LackPart}, 4), slices.Repeat([]BoxStatus{asking}, 4)
	alike := hostsOf("customer-portal-eu-production", "customer-portal-us-production", "dev")
	refused, fail3 := []Lack{LackListRefused, LackListRefused, LackNone}, []BoxStatus{failed, failed, quiet}
	long := hostsOf("customer-portal-eu-production", "customer-portal-us-production", "customer-portal-eu-staging", "dev")
	other := slices.Repeat([]BoxStatus{link(LinkOtherKey)}, 4)

	for _, c := range []struct {
		name  string
		lacks []Lack
		hosts []string
		sts   []BoxStatus
		width int
		want  string
	}{
		{"none lacks", make([]Lack, 9), nine, nineSts, 60, ""},
		{"nine boxes", nineLacks, nine, nineSts, 60, "not all shown: staging signed out · old no answer · 3 more"},
		{"nine boxes", nineLacks, nine, nineSts, 120, "not all shown: staging signed out · old no answer · cert bad certificate · mirror another key or box · 1 more"},
		{"four in part", part, grants, asked, 60, "not all shown: dev in part · www in part · 2 more"},
		// Two names apart only when whole.
		{"alike", refused, alike, fail3, 102, "not all shown: customer-portal-eu-production list refused · customer-portal-us-production list refused"},
		{"alike", refused, alike, fail3, 101, "not all shown: customer-por…duction list refused · customer-por…duction list refused"},
		{"alike", refused, alike, fail3, 84, "not all shown: customer-por…duction list refused · customer-por…duction list refused"},
		{"alike", refused, alike, fail3, 83, "not all shown: customer-portal-eu-production list refused · 1 more"},
		{"alike", refused, alike, fail3, 65, "not all shown: customer-por…duction list refused · 1 more"},
		{"the first does not fit beside the count", slices.Repeat([]Lack{LackLink}, 4), long, other, 60, "not all shown: 4 boxes"},
		{"the first is alone", []Lack{LackLink, 0, 0, 0}, long, other, 60, "not all shown: customer-por…duction another key or box"},
		// Worst first: broken, firing, not known, asking; then the run's order.
		{"order", []Lack{LackNotAllRead, LackAlertsNotKnown, LackPart, LackLink, LackLink}, hostsOf("e", "d", "c", "b", "a"),
			[]BoxStatus{asking, rowStatus(LinkLive, AlertsNotKnown, false, false, MarkBroken), rowStatus(LinkLive, AlertsFiring, false, false, MarkBroken), link(LinkSilent), link(LinkSignedOut)}, 120,
			"not all shown: b no answer · a signed out · c in part · d alerts not known · e not all read yet"},
	} {
		if got := notAllShown(c.lacks, c.hosts, c.sts, c.width, oneCell).Text(); got != c.want {
			t.Errorf("%s, width %d:\n%q, want\n%q", c.name, c.width, got, c.want)
		}
	}
}

// specLackWords is the words of a Lack drawn at random; LackLink's are of
// a box signed out.
//
//exhaustive:enforce
var specLackWords = map[Lack]string{
	LackNone: "", LackLink: "signed out", LackNotRead: "not read yet", LackNotAllRead: "not all read yet",
	LackListRefused: "list refused", LackListFailed: "list failed", LackHadNoApp: "had no app",
	LackNotWatched: "not watched", LackNoMonitor: "no monitor", LackAlertsNotKnown: "alerts not known",
	LackHadNoAlert: "had no alert", LackPart: "in part",
}

// TestNotAllShownFits: 2 to 10 boxes at each width. The line fits. It
// names, whole items alone, the most boxes that fit with names cut to 20
// cells, and counts the rest. The names are whole where as many fit so,
// else those that read alike are longer (ShownNames, which has tests of
// its own) where as many fit so, else all are cut to 20.
func TestNotAllShownFits(t *testing.T) {
	t.Parallel()
	const seed = 31
	rng := rand.New(rand.NewPCG(seed, 1))
	labels := []string{"dev", "prod", "staging", "customer-portal-eu-production", "customer-portal-us-production", "customer-portal-eu-staging",
		"customer-portal-us-staging", strings.Repeat("m", 40), "a" + strings.Repeat("m", 61) + "a", "a" + strings.Repeat("m", 61) + "b", "invoice-renderer-worker-europe-primary"}
	// cut is a name in 20 cells: 12 of its start and 7 of its end.
	cut := func(s string) string {
		if len(s) <= 20 {
			return s
		}
		return s[:12] + "…" + s[len(s)-7:]
	}
	kinds := map[string]int{}
	for i := range 900 {
		n := 2 + i%9
		names := slices.Clone(labels)
		rng.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
		names = names[:n]
		// Every box is as bad, so the line's order is the run's.
		sts := slices.Repeat([]BoxStatus{rowStatus(LinkSignedOut, AlertsQuiet, false, false, MarkBroken)}, n)
		lacks := make([]Lack, n)
		var words, lacking []string
		for i := range lacks {
			if lacks[i] = Lack(rng.IntN(int(LackPart) + 1)); lacks[i] != LackNone {
				lacking, words = append(lacking, names[i]), append(words, specLackWords[lacks[i]])
			}
		}
		// line is the first k named by shown, and the rest counted.
		line := func(k int, shown func(string) string) string {
			var items []string
			for i := range k {
				items = append(items, shown(lacking[i])+" "+words[i])
			}
			if k < len(lacking) {
				items = append(items, strconv.Itoa(len(lacking)-k)+" more")
			}
			return "not all shown: " + strings.Join(items, " · ")
		}
		longer := ShownNames(names, 63)
		for _, w := range titleWidths {
			fits := func(l string) bool { return utf8.RuneCountInString(l) <= w }
			most := len(lacking)
			for most > 0 && !fits(line(most, cut)) {
				most--
			}
			kind, want := "cut", line(most, cut)
			whole, apart := line(most, func(s string) string { return s }), line(most, func(s string) string { return longer[s] })
			switch {
			case len(lacking) == 0:
				kind, want = "none", ""
			case most == 0:
				kind, want = "counted", fmt.Sprintf("not all shown: %d boxes", len(lacking))
			case fits(whole):
				kind, want = "whole", whole
			case fits(apart) && apart != want:
				kind, want = "apart", apart
			}
			kinds[kind]++
			if got := notAllShown(lacks, hostsOf(names...), sts, w, oneCell).Text(); got != want || !fits(got) {
				t.Fatalf("seed %d, case %d, width %d, %s:\n%q, want\n%q", seed, i, w, kind, got, want)
			}
		}
	}
	for _, kind := range []string{"none", "counted", "whole", "apart", "cut"} {
		if kinds[kind] == 0 {
			t.Errorf("no line was %s: %v", kind, kinds)
		}
	}
}
