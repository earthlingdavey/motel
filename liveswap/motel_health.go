package liveswap

import (
	"net/http"
	"sync"

	"github.com/smallhoursorg/motel/liveswap/access"
	"github.com/smallhoursorg/motel/liveswap/wire"
)

// HealthSource answers GET /_motel/health: what the box's own reader
// last found (boxhealth, which moteld links and installs with
// SetHealthSource). Health returns stored state and starts no read.
// Start begins the reader's tick; liveswap calls it once a process,
// at the first Start of its app, so `moteld validate` and every other
// command that only provisions never reads the host.
type HealthSource interface {
	Health() wire.Health
	Start()
}

// SetHealthSource installs the process's source of GET /_motel/health,
// before the first config loads. With none, the route answers 404
// saying this server does not read the box's health.
func SetHealthSource(s HealthSource) {
	theHealth.mu.Lock()
	defer theHealth.mu.Unlock()
	theHealth.src = s
}

// noHealthSource is the 404 of a server no source was installed in:
// liveswap built into another Caddy than moteld.
const noHealthSource = "this server does not read the box's health: it is not moteld"

var theHealth struct {
	mu      sync.Mutex
	src     HealthSource
	started bool
}

// startHealth starts the installed source's reader, once a process.
func startHealth() {
	theHealth.mu.Lock()
	defer theHealth.mu.Unlock()
	if theHealth.src == nil || theHealth.started {
		return
	}
	theHealth.started = true
	theHealth.src.Start()
}

// healthSource is the source a box handle reads.
func healthSource() HealthSource {
	theHealth.mu.Lock()
	defer theHealth.mu.Unlock()
	return theHealth.src
}

// health is GET /_motel/health, for a person with a health grant: the
// box's reading of itself, row by row, as the reader last stored it,
// with HTTP 200 whatever the rows say. It tells a reader where the box
// is weak (docs/people.md), so no other grant reads it.
//
// Its answers are marked private and no-store for a cache in front of
// the webhook: Souin stores an answer to a request with a token when
// its configuration makes the answer public (default_cache_control) or
// keys on Authorization, and gives it to the next asker, token or none.
// Its "bypass" modes store even these.
func (h *Handler) health(w http.ResponseWriter, _ *http.Request, p *Person, _ appQuery) error {
	w.Header().Set("Cache-Control", "private, no-store")
	box, err := h.allowBox(p.Principal, access.BoxHealth)
	if err != nil {
		return RespondJSON(w, http.StatusForbidden, ForbiddenBody(err))
	}
	if box.health == nil {
		return RespondJSON(w, http.StatusNotFound, wire.Error{Error: noHealthSource})
	}
	return RespondJSON(w, http.StatusOK, box.health.Health())
}
