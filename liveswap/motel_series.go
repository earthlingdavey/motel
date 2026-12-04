package liveswap

import (
	"net/http"

	"github.com/smallhoursorg/motel/liveswap/access"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// appSeries is GET /_motel/apps/<app>/series[?range=]: the metrics
// store's panels of the handle's app over the window the query named
// (wire.SeriesRanges, the hour by default), each at the window's fixed
// step. The source is asked for that app alone, by the handle's name,
// and builds every query itself: nothing of the request's reaches the
// store but the window, one of a closed set. "store":"off" with no
// source (no metrics line). Nothing in it is the app's text: the
// store's figures and moteld's words, which no filter meets.
func (h *Handler) appSeries(w http.ResponseWriter, r *http.Request, app appHandle, q appQuery) error {
	window := seriesWindow(q)
	body := wire.Series{Store: wire.StoreOff, Window: window, Panels: []wire.Panel{}}
	if src := h.app.seriesSource; src != nil {
		body = src.AppSeries(r.Context(), app.ma.name, window)
	}
	// The store's numbers, the box's clock and words of closed sets:
	// nothing of the app's text.
	return respondSeries(w, body)
}

// boxSeries is GET /_motel/series[?range=], for a viewer of the box:
// the box's own panels over the window the query named, as an app's
// are (every app's numbers together, moteld's own, the disks'). The
// source is asked through the box's handle alone, with nothing of the
// request's but the window. Every app's numbers are in it: a viewer of
// the box's alone, as the box's rules are.
func (h *Handler) boxSeries(w http.ResponseWriter, r *http.Request, p *Person, q appQuery) error {
	box, err := h.allowBox(p.Principal, access.BoxSeries)
	if err != nil {
		// serveMotel asked Decide about the row's action already: the two
		// falling apart.
		return RespondJSON(w, http.StatusForbidden, ForbiddenBody(err))
	}
	window := seriesWindow(q)
	body := wire.Series{Store: wire.StoreOff, Window: window, Panels: []wire.Panel{}}
	if box.series != nil {
		body = box.series.BoxSeries(r.Context(), window)
	}
	return respondSeries(w, body)
}

// seriesWindow is the window a series row's query named, as the set
// spells it: parseKeys took one of it.
func seriesWindow(q appQuery) string {
	for _, rng := range wire.SeriesRanges {
		if rng == q["range"] {
			return rng
		}
	}
	return wire.SeriesRanges[0]
}

// respondSeries writes a series body, its panels a list even when the
// source gave none.
func respondSeries(w http.ResponseWriter, body wire.Series) error {
	if body.Panels == nil {
		body.Panels = []wire.Panel{}
	}
	return RespondJSON(w, http.StatusOK, body)
}
