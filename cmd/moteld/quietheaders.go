package main

import (
	"io"
	"net/http"
	"strings"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

func init() {
	caddy.RegisterModule(quietHeaders{})
}

// quietHeaders takes out of a response's headers what the software
// under moteld adds there under its own name: the Via entry Caddy's
// reverse_proxy appends (`1.1 Caddy`), and a Cache-Status whose cache is
// Souin's default name. Caddy's Server header is gone at its source
// (quiet.go). What the operator's Caddyfile or an app sets stands: a
// Via from upstream, an app's own Cache-Status, and a cache the
// operator names with Souin's `cache_name`, which is how its verdicts
// are seen.
//
// The Caddyfile adapter puts it first in every server's routes and
// error routes (quiet.go), so it wraps every handler that could add
// them; a config written as JSON adds it itself:
//
//	{"handle": [{"handler": "quiet_headers"}]}
//
// It changes headers only as they are written, so a handler inside it
// (observe, which reads Cache-Status) still sees them.
type quietHeaders struct{}

// CaddyModule returns the Caddy module information.
func (quietHeaders) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "http.handlers.quiet_headers",
		New: func() caddy.Module { return new(quietHeaders) },
	}
}

// ServeHTTP passes the request on with the writer wrapped. A response
// whose headers nothing wrote by the return is still to be written,
// from the same header map: by net/http for a handler that returned
// nil, or by the server's error handling for one that failed, which
// with no handle_errors routes writes it without passing this handler
// again.
func (quietHeaders) ServeHTTP(w http.ResponseWriter, r *http.Request, next caddyhttp.Handler) error {
	qw := &quietWriter{ResponseWriterWrapper: &caddyhttp.ResponseWriterWrapper{ResponseWriter: w}}
	defer func() {
		if !qw.wroteHeader {
			quiet(w.Header())
		}
	}()
	return next.ServeHTTP(qw, r)
}

// quietWriter quiets the header map when the response's headers are
// committed: by WriteHeader, or by a Write, ReadFrom or flush that
// commits them as a 200.
type quietWriter struct {
	*caddyhttp.ResponseWriterWrapper
	wroteHeader bool
}

// WriteHeader quiets the headers of the final response. An interim 1xx
// carries the header map as it stands too (reverse_proxy's 103 Early
// Hints do), so it is quieted for that write and the map put back for
// the handlers that read it later; 101 is the final response of an
// upgrade.
func (w *quietWriter) WriteHeader(status int) {
	if w.wroteHeader {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	if status >= 100 && status < 200 && status != http.StatusSwitchingProtocols {
		h := w.Header()
		was := quiet(h)
		w.ResponseWriter.WriteHeader(status)
		for k, v := range was {
			h[k] = v
		}
		return
	}
	w.commit()
	w.ResponseWriter.WriteHeader(status)
}

func (w *quietWriter) commit() {
	if !w.wroteHeader {
		w.wroteHeader = true
		quiet(w.Header())
	}
}

func (w *quietWriter) Write(b []byte) (int, error) {
	w.commit()
	return w.ResponseWriter.Write(b)
}

// ReadFrom keeps the underlying writer's fast path (sendfile), which
// ResponseWriterWrapper's own ReadFrom takes without passing Write.
func (w *quietWriter) ReadFrom(r io.Reader) (int64, error) {
	w.commit()
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(r)
	}
	return io.Copy(w.ResponseWriter, r)
}

// FlushError commits the headers a flush before any write sends;
// http.ResponseController tries it before Unwrap.
func (w *quietWriter) FlushError() error {
	w.commit()
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// quiet takes the software's own entries out of h, and returns the
// values it changed as they were. It writes to h only what it changes:
// a map write when Souin has given up a request can meet one from the
// upstream call it left running, which stops the process
// (DESIGN-moteld.md, Accepted residuals).
func quiet(h http.Header) http.Header {
	var was http.Header
	for _, f := range [...]struct {
		name string
		keep func(string) string
	}{
		{"Via", keepVia},
		{"Cache-Status", keepCacheStatus},
		// Souin keeps a stored response's facts in these while it
		// handles one (souin pkg/rfc/cache_status.go), and deletes them
		// before it sends, but for the 504 of its deadline.
		{"X-Souin-Stored-Ttl", dropAll},
		{"X-Souin-Stored-Length", dropAll},
		{"X-Souin-Stored-Expiry", dropAll},
	} {
		vs, ok := h[f.name]
		if !ok {
			continue
		}
		var out []string
		changed := false
		for _, v := range vs {
			k := f.keep(v)
			changed = changed || k != v
			if k != "" {
				out = append(out, k)
			}
		}
		if !changed {
			continue
		}
		if was == nil {
			was = http.Header{}
		}
		was[f.name] = vs
		if len(out) == 0 {
			delete(h, f.name)
		} else {
			h[f.name] = out
		}
	}
	return was
}

// keepVia is a Via value without Caddy's own entry. reverse_proxy
// appends that as a value of its own, never joined to another,
// `<major>.<minor> Caddy` with the protocol's name and a slash ahead of
// it when that is not HTTP (reverseproxy.go, finalizeResponse); an
// upstream's entry of the same words is not told from it.
func keepVia(v string) string {
	received, ok := strings.CutSuffix(v, " Caddy")
	if !ok {
		return v
	}
	if i := strings.LastIndexByte(received, '/'); i >= 0 {
		if i == 0 || !isToken(received[:i]) {
			return v
		}
		received = received[i+1:]
	}
	major, minor, ok := strings.Cut(received, ".")
	if !ok || !isDigits(major) || !isDigits(minor) {
		return v
	}
	return ""
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isToken is whether s is an RFC 9110 token, as a protocol name is.
func isToken(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return s != ""
}

// souinDefaultName is the cache name Souin writes in Cache-Status when
// none is configured (souin context/cache.go, defaultCacheName).
const souinDefaultName = "Souin"

// keepCacheStatus is "" for a Cache-Status value under Souin's default
// name, and the value itself otherwise. Souin Sets its entry as the
// whole value, so only the value's first name is read. Its key is
// unquoted and holds the request's path and query, so a `, Souin`
// further into a value may be a client's own words, in the entry of a
// cache the operator named or of an app.
func keepCacheStatus(v string) string {
	rest, ok := strings.CutPrefix(strings.TrimLeft(v, " \t"), souinDefaultName)
	if ok && (rest == "" || strings.IndexByte("; \t,", rest[0]) >= 0) {
		return ""
	}
	return v
}

// Interface guards.
var (
	_ caddyhttp.MiddlewareHandler = (*quietHeaders)(nil)
	_ http.ResponseWriter         = (*quietWriter)(nil)
	_ io.ReaderFrom               = (*quietWriter)(nil)
)

func dropAll(string) string { return "" }
