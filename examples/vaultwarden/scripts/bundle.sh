#!/bin/sh
# Builds app.tar.gz: Vaultwarden, its web vault and the ip2unix shim at
# the archive root, from the pins in Dockerfile, which also checks the
# release before this script packs it. Needs Docker. The build is for
# this machine's architecture, which must be the box's (an arm64 box
# needs an arm64 build), as the image's binary is that architecture's.
set -eu
cd "$(dirname "$0")/.."
rm -rf dist app.tar.gz
docker build --target release --output type=local,dest=dist .
tar -czf app.tar.gz -C dist .
echo "built app.tar.gz ($(wc -c < app.tar.gz | tr -d ' ') bytes, $(uname -m))"
