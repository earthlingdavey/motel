package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// cacheHandler is Souin's handler as a route names it in the JSON.
const cacheHandler = "cache"

// webhookHandlers are the handlers whose answers are each one caller's
// (liveswap.NoStore).
var webhookHandlers = []string{"liveswap_webhook", "box_webhook"}

// checkCache refuses a `cache` handler in a site that holds a webhook:
// the answer to one caller's token, stored there, is given to the next
// caller, who may hold none, and Souin's mode bypass stores it whatever
// its headers say. A site is a top-level route of a server, as the
// Caddyfile adapter makes one; the handlers are read at any depth of
// its routes, subroutes and the named routes it invokes, so a `cache`
// in a `route` or `handle`, from a snippet, or put first by a global
// `order` is found alike. A top-level route that is not terminal (the
// adapter's, for the one site of a listener with no host) wraps every
// route after it, so its `cache` counts in each of them. The routes a
// server runs for an error (`handle_errors`) are read the same way,
// apart from its other routes.
// The global `cache` options alone place no handler, and a `cache` in
// an app's site is the feature. A config that is not JSON is Caddy's
// to refuse.
func checkCache(cfg []byte) error {
	var c struct {
		Apps struct {
			HTTP struct {
				Servers map[string]struct {
					Listen      []string                   `json:"listen"`
					Routes      []json.RawMessage          `json:"routes"`
					NamedRoutes map[string]json.RawMessage `json:"named_routes"`
					Errors      struct {
						Routes []json.RawMessage `json:"routes"`
					} `json:"errors"`
				} `json:"servers"`
			} `json:"http"`
		} `json:"apps"`
	}
	if json.Unmarshal(cfg, &c) != nil {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(c.Apps.HTTP.Servers)) {
		s := c.Apps.HTTP.Servers[name]
		for _, routes := range [][]json.RawMessage{s.Routes, s.Errors.Routes} {
			cacheBefore := false
			for _, raw := range routes {
				var site struct {
					Match []struct {
						Host []string `json:"host"`
					} `json:"match"`
					Terminal bool `json:"terminal"`
				}
				_ = json.Unmarshal(raw, &site)
				found := map[string]bool{}
				invoked := map[string]bool{}
				var walk func(raw json.RawMessage)
				walk = func(raw json.RawMessage) {
					var v any
					if json.Unmarshal(raw, &v) != nil {
						return
					}
					handlers(v, func(handler string, h map[string]any) {
						found[handler] = true
						if n, ok := h["name"].(string); ok && handler == "invoke" && !invoked[n] {
							invoked[n] = true
							walk(s.NamedRoutes[n])
						}
					})
				}
				walk(raw)
				var hooks []string
				for _, w := range webhookHandlers {
					if found[w] {
						hooks = append(hooks, w)
					}
				}
				if !site.Terminal && found[cacheHandler] {
					cacheBefore = true
				}
				if len(hooks) == 0 || !found[cacheHandler] && !cacheBefore {
					continue
				}
				var hosts []string
				for _, m := range site.Match {
					hosts = append(hosts, m.Host...)
				}
				// A push's refusal keeps the last 300 bytes of a line
				// (box's proof.BoundTail): the site goes last, and short.
				where := "on " + strings.Join(s.Listen, ", ")
				switch len(hosts) {
				case 0:
				case 1:
					where = hosts[0]
				case 2:
					where = hosts[0] + " and 1 other host"
				default:
					where = fmt.Sprintf("%s and %d other hosts", hosts[0], len(hosts)-1)
				}
				return fmt.Errorf("`cache` stands beside %s, whose answers are each for one caller: a cache there can store one and give it to the next caller, even one with no token; take `cache` out of the site %s (an app's site keeps it)", strings.Join(hooks, " and "), where)
			}
		}
	}
	return nil
}

// handlers calls f for each handler in v, a route's JSON, at any depth,
// with its name.
func handlers(v any, f func(handler string, h map[string]any)) {
	switch x := v.(type) {
	case map[string]any:
		if name, ok := x["handler"].(string); ok {
			f(name, x)
		}
		for _, e := range x {
			handlers(e, f)
		}
	case []any:
		for _, e := range x {
			handlers(e, f)
		}
	}
}
