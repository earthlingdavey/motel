package main

import (
	"github.com/caddyserver/caddy/v2"
	"go.uber.org/zap"

	"github.com/smallhoursorg/motel/boxhealth"
	"github.com/smallhoursorg/motel/liveswap"
)

// boxHealth is liveswap's source of GET /_motel/health: the box's own
// reader, with liveswap's reach into the apps' manager, which only it
// holds. liveswap starts it with its app, so validate never reads the
// host.
func boxHealth() *boxhealth.Reader {
	r := boxhealth.New(caddy.CustomVersion)
	r.SetAppsFailed(liveswap.FailedAppUnits)
	r.SetLogger(func() *zap.Logger { return caddy.Log().Named("boxhealth") })
	return r
}
