package model

import (
	"fmt"
	"testing"
	"time"
)

// askedStatus is a status at titleNow with link l, its token signed
// for d where it is being signed.
func askedStatus(l Link, d time.Duration) BoxStatus {
	return BoxStatus{Link: l, Now: titleNow, SigningAt: titleNow.Add(-d), Last: titleNow.Add(-3 * time.Second)}
}

// TestAskedNamesTheBox: spec 5.2 over every Link of the selected box,
// beside another box whose token is being signed, a touch or a
// signature waited for, for 1 s and for 59 s. The prompt is the
// selected box's when its own token is being signed, else the other
// box's; it names the box by its prompt name, 21 cells at most, says
// the wait in the waited-for form, and is Warn and 57 cells at most,
// which N9's pair waited for 59 s reaches. The title's right side is
// the prompt at 60, 80, 100 and 120, whichever box is selected, at each
// Link, its stop screen up or not. With several boxes asked for, the
// first in the row's order is named, with all selected (-1) too; with
// none, or with one box in the run, there is no prompt. Then 5.2's twelve titles, text and cells,
// laid by TitleFit and held by checkTitle.
func TestAskedNamesTheBox(t *testing.T) {
	t.Parallel()
	hosts := []string{"customer-portal-eu-staging.example.com", "dev.example.com", "prod.example.com"}
	names := []string{"customer-por…staging", "dev", "prod"}
	want := func(l Link, d time.Duration, name string) string {
		if l == LinkTouch {
			return "TOUCH YOUR KEY to sign for " + name
		}
		return "waiting " + Ago(d) + " for the key to sign for " + name
	}
	s := titleSession("dev.example.com", "v0.8.2", false)
	cases := 0
	for sel := range hosts {
		for l := LinkTouch; l <= LinkLive; l++ {
			for _, ol := range []Link{LinkTouch, LinkSigning} {
				for _, d := range []time.Duration{time.Second, 59 * time.Second} {
					other := (sel + 1) % len(hosts)
					sts := make([]BoxStatus, len(hosts))
					for i := range sts {
						sts[i] = askedStatus(LinkLive, 0)
					}
					sts[sel], sts[other] = askedStatus(l, d), askedStatus(ol, d)
					wantText := want(ol, d, names[other])
					if l == LinkTouch || l == LinkSigning {
						wantText = want(l, d, names[sel])
					}
					cases++
					name := fmt.Sprintf("box %d selected, %v; box %d %v for %v", sel, l, other, ol, d)
					got, ok := Asked(hosts, sts, sel)
					switch {
					case !ok || got.Text() != wantText:
						t.Errorf("%s: the prompt is %q (%v), want %q", name, got.Text(), ok, wantText)
					case len(got) != 1 || got[0].C != Warn:
						t.Errorf("%s: the prompt %q is not Warn alone", name, got.Text())
					}
					for _, stop := range []bool{false, true} {
						b := sts[sel]
						b.StopUp = stop
						for _, w := range []int{60, 80, 100, 120} {
							if _, right := s.TitleFit(b, got, w, oneCell); right.Text() != wantText {
								t.Errorf("%s, its stop up %v: the title's right side at %d is %q, want the prompt", name, stop, w, right.Text())
							}
						}
					}
				}
			}
		}
	}
	if cases != 240 {
		t.Errorf("%d cases, want 240", cases)
	}
	quiet := func() []BoxStatus {
		return []BoxStatus{askedStatus(LinkLive, 0), askedStatus(LinkLive, 0), askedStatus(LinkLive, 0)}
	}
	for _, c := range []struct {
		sel   int
		asked []int
		name  string
	}{
		{0, []int{1, 2}, "dev"},
		{2, []int{0, 1}, "customer-por…staging"},
		{1, []int{2, 0}, "customer-por…staging"},
		{-1, []int{1, 2}, "dev"},
		{-1, []int{0}, "customer-por…staging"},
		{-1, []int{2}, "prod"},
	} {
		sts := quiet()
		for _, i := range c.asked {
			sts[i] = askedStatus(LinkTouch, time.Second)
		}
		if got, _ := Asked(hosts, sts, c.sel); got.Text() != want(LinkTouch, 0, c.name) {
			t.Errorf("box %d selected, boxes %v asked for: the prompt is %q, want it to name %s", c.sel, c.asked, got.Text(), c.name)
		}
	}
	// The name is 21 cells at most: phase 0's pair N9 reads alike there,
	// section 6's known limit. Waited for 59 s, it is the prompt's widest,
	// 57 cells.
	n9 := []string{"acme-web-api-eu-eu-staging.example.com", "acme-web-api-eu-eu-eu-staging.example.com"}
	for i := range n9 {
		sts := []BoxStatus{askedStatus(LinkLive, 0), askedStatus(LinkLive, 0)}
		sts[i] = askedStatus(LinkSigning, 59*time.Second)
		if got, _ := Asked(n9, sts, 1-i); got.Text() != want(LinkSigning, 59*time.Second, "acme-web-api-…staging") || got.Width(oneCell) != 57 {
			t.Errorf("N9's box %d asked for: the prompt is %q, %d cells", i, got.Text(), got.Width(oneCell))
		}
	}
	for _, sel := range []int{-1, 0} {
		if got, ok := Asked(hosts, quiet(), sel); ok || got != nil {
			t.Errorf("no box asked for, stop %d: the prompt is %q", sel, got.Text())
		}
	}
	if got, ok := Asked(hosts[1:2], []BoxStatus{askedStatus(LinkTouch, time.Second)}, 0); ok || got != nil {
		t.Errorf("a run of one box: the prompt is %q", got.Text())
	}

	// 5.2's titles: dev.example.com selected, v0.8.2, alice a viewer of
	// the box; the key asked for another box.
	widths := []int{60, 80, 100, 120}
	for _, c := range []struct {
		name   string
		other  string
		link   Link
		alerts Alerts
		titles [4]string
	}{
		{"a touch for prod, nothing firing on dev", "prod.example.com", LinkTouch, AlertsQuiet, [4]string{
			"dev.exa…om │ alice@example.… TOUCH YOUR KEY to sign for prod",
			"dev.example.com │ alice@example.com · viewer of… TOUCH YOUR KEY to sign for prod",
			"motel · dev.example.com │ alice@example.com · viewer of the box      TOUCH YOUR KEY to sign for prod",
			"motel · dev.example.com · v0.8.2 │ alice@example.com · viewer of the box                 TOUCH YOUR KEY to sign for prod",
		}},
		{"12 s waited for prod, two critical alerts on dev", "prod.example.com", LinkSigning, AlertsFiring, [4]string{
			"✖ · alice@example.… waiting 12s for the key to sign for prod",
			"✖2 · dev.examp….com │ alice@example.com waiting 12s for the key to sign for prod",
			"✖ 2 · dev.example.com │ alice@example.com · viewer of the … waiting 12s for the key to sign for prod",
			"✖ 2 · motel · dev.example.com · v0.8.2 │ alice@example.com · viewer of the box  waiting 12s for the key to sign for prod",
		}},
		{"12 s waited for customer-portal-eu-staging", "customer-portal-eu-staging.example.com", LinkSigning, AlertsFiring, [4]string{
			"✖ 2 waiting 12s for the key to sign for customer-por…staging",
			"✖ 2 · alice@example.com waiting 12s for the key to sign for customer-por…staging",
			"✖ 2 · dev.example.com │ alice@example.com   waiting 12s for the key to sign for customer-por…staging",
			"✖ 2 · dev.example.com │ alice@example.com · viewer of the box   waiting 12s for the key to sign for customer-por…staging",
		}},
	} {
		b := titleStatus(LinkLive, WhoHeld, ReadFresh, c.alerts)
		prompt, ok := Asked([]string{"dev.example.com", c.other}, []BoxStatus{b, askedStatus(c.link, 12*time.Second)}, 0)
		if !ok {
			t.Fatalf("%s: no prompt", c.name)
		}
		for i, w := range widths {
			left, right := s.TitleFit(b, prompt, w, oneCell)
			if got := spreadTo(left, right, w); got != c.titles[i] || len([]rune(got)) != w {
				t.Errorf("%s at %d:\n got %q (%d cells)\nwant %q", c.name, w, got, len([]rune(got)), c.titles[i])
			}
			if msg := checkTitleBeside(s, b, prompt, w); msg != "" {
				t.Errorf("%s at %d: %s", c.name, w, msg)
			}
		}
	}
}
