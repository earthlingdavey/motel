package deploytrust

import (
	"net/http"
	"strings"

	"go.uber.org/zap"
)

// Refusal is the preamble's verdict on a refused request, for the
// caller to answer (Write) with Go's own not-found (NotFound): the same
// bytes whatever the reason and however often the address has failed,
// so a caller learns neither which apps exist, nor what a source pins,
// nor what the throttle's budgets say, nor that motel answers here.
// Nothing in it comes from the request or from the reason; the reason
// went to the journal, if the budgets let it.
type Refusal struct{}

// Write answers the refused request with NotFound. It returns nil: a
// write that fails has no one left to tell.
func (*Refusal) Write(w http.ResponseWriter, r *http.Request) error {
	NotFound(w, r)
	return nil
}

// NotFound writes the one answer either webhook gives a caller it has
// not verified, whatever the reason, the path and the method: Go's own
// not-found, as http.NotFound writes it, which any Go server or proxy
// with no route sends, so nothing in it is motel's for a scanner to
// match. Its headers are set here and nowhere else: the Cache-Control
// the webhook set before (NoStore) is taken off, since a server with
// no route sends none. A verified caller's 404s are JSON, which is how
// a client tells the two apart.
func NotFound(w http.ResponseWriter, r *http.Request) {
	w.Header().Del("Cache-Control")
	http.NotFound(w, r)
}

// bearerToken extracts the deploy JWT from `Authorization: Bearer
// <jwt>`. Bearer is the only accepted transport: Caddy redacts the
// Authorization header from access logs automatically (the retired
// X-Liveswap-Secret custom header did not, which leaked it).
func bearerToken(r *http.Request) string {
	const prefix = "Bearer "
	if auth := r.Header.Get("Authorization"); len(auth) > len(prefix) &&
		strings.EqualFold(auth[:len(prefix)], prefix) {
		return auth[len(prefix):]
	}
	return ""
}

// scopeField appends the caller's one journal field for the preamble's
// lines — liveswap's app name; whatever the box webhook names its
// request by — when there is one. The value is bounded as a refusal is
// (boundRefusal: one line of at most MaxRefusalLen bytes) whatever the
// caller put in it: the limiter bounds how many lines a caller can
// write, not how long each is, so the length is bounded here, at the
// mechanism, rather than asked of each caller. The key is the caller's
// own constant.
func scopeField(fields []zap.Field, key, value string) []zap.Field {
	if key == "" {
		return fields
	}
	return append(fields, zap.String(key, boundRefusal(value)))
}

// Authenticate is the preamble every webhook request passes before
// anything else is revealed, and the one place a deploy token is
// judged: the bearer against verifiers (authorize), then what a
// refusal costs this limiter and the journal. An accepted token is who
// it is (Identity), and the address's failures are forgotten. A
// refused one is answered by the caller with the Refusal returned —
// Go's not-found, whatever the reason and whatever the budgets say. A
// request with no bearer token is refused before anything else, and
// neither charged nor logged: a client always sends one.
// logger is the caller's; scopeKey and
// scopeValue are the one field its lines carry besides the address
// and the reason — liveswap names the app — bounded where a line is
// written (scopeField); an empty key is no field. liveswap's webhook
// and the box's both call this on the limiter Shared returns, so one
// address has one budget whichever webhook a flood aims at.
func (l *Limiter) Authenticate(r *http.Request, verifiers []Verifier, logger *zap.Logger, scopeKey, scopeValue string) (Identity, *Refusal) {
	token := bearerToken(r)
	if token == "" {
		// No bearer token: a scanner's request, not a client's. Refused at
		// once, uncharged and unlogged, so probes cost neither the
		// journal nor a real client's budget.
		return Identity{}, &Refusal{}
	}
	who, down, refused := authorize(r.Context(), verifiers, token)
	key := clientKey(r)
	// A source the box could not consult is named here once per window
	// per source, whatever the budgets and whether or not another
	// source then accepted the token; a refusal is still charged below
	// like any other — see unavailable for why both.
	for _, u := range down {
		if l.outage(u.label, scopeKey) {
			fields := scopeField([]zap.Field{zap.String("source", u.label)}, scopeKey, scopeValue)
			logger.Warn("webhook auth could not consult a trust source",
				append(fields, zap.String("remote", key), zap.String("reason", boundRefusal(u.Error())))...)
		}
	}
	if refused != nil {
		return Identity{}, l.refuse(key, logger, scopeKey, scopeValue, refused.Error())
	}
	l.clear(key)
	return who, nil
}

// Refuse is the preamble's refusal of a request some other check
// refused: a person's token (liveswap's AdmitPerson). It costs the
// address and the journal exactly what a refused deploy token costs,
// and is answered with the same not-found. refused is the journal's
// reason; fields, the key and the person when the refusing check knew
// them, go on the line beside it, and nowhere else.
func (l *Limiter) Refuse(r *http.Request, logger *zap.Logger, scopeKey, scopeValue, refused string, fields ...zap.Field) *Refusal {
	return l.refuse(clientKey(r), logger, scopeKey, scopeValue, refused, fields...)
}

// Admit is the preamble's acceptance of a request some other check
// verified: the address's failures are forgotten, as for a deploy
// token Authenticate accepts.
func (l *Limiter) Admit(r *http.Request) { l.clear(clientKey(r)) }

func (l *Limiter) refuse(key string, logger *zap.Logger, scopeKey, scopeValue, refused string, fields ...zap.Field) *Refusal {
	// What a failure costs in the journal is the limiter's call (see
	// Limiter): the count of lines, and — the scope and the refusal
	// being request input, both logged bounded — the size of each. The
	// refusal is for this journal only: the response stays the same
	// not-found for every reason and every verdict, so a caller learns
	// neither which apps exist, nor what a source pins, nor whether its
	// failures are still being logged.
	v := l.fail(key)
	if v.log {
		line := append(scopeField(nil, scopeKey, scopeValue), zap.String("remote", key), zap.String("refused", refused))
		logger.Warn("webhook auth failed", append(line, fields...)...)
	}
	if v.trippedKey {
		logger.Warn("webhook auth failures from this address throttled: further ones are not logged",
			zap.String("remote", key), zap.Int("failures", FailBudget), zap.Duration("window", FailWindow))
	}
	if v.trippedGlobal {
		logger.Warn("webhook auth failures throttled process-wide: further ones are not logged",
			zap.Int("failures", FailGlobalBudget), zap.Duration("window", FailWindow))
	}
	return &Refusal{}
}
