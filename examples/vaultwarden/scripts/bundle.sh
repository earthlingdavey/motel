#!/bin/sh
# Builds app.tar.gz: Vaultwarden, its web vault and the ip2unix shim at
# the archive root, from the pins in Dockerfile, which also checks the
# release before this script packs it. Needs Docker. The build is for
# the platform Docker builds for, which must be the box's (an arm64 box
# needs an arm64 build): build on a machine of the box's architecture,
# as the Rust compile under emulation would take far longer.
#
# Vaultwarden's compile, minutes where the rest takes seconds, is kept
# in .cache/: the Dockerfile's `binary` stage, with the key it was
# built for, every Dockerfile line before the Debian stage that is not
# blank or a comment (a parser directive, `# syntax=` say, counts), and
# the platform. A build whose key matches gives that stage back to
# docker build in its place; any other compiles and replaces it. The
# workflow keeps .cache/ between runs under the key `--key` prints.
set -eu
cd "$(dirname "$0")/.."
sum() {
	if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi
}
platform=${DOCKER_DEFAULT_PLATFORM:-$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')}
key=$( (awk '/^FROM debian:/ { exit }
	/^[[:space:]]*$/ || (/^#/ && !/^#[[:space:]]*[A-Za-z]+[[:space:]]*=/) { next }
	{ print }' Dockerfile; echo "$platform") | sum | cut -c1-32)
case $key in
*[!0-9a-f]* | '') key= ;;
esac
if [ ${#key} -ne 32 ]; then
	echo "cannot make the cache key: no sha256sum or shasum, or no docker" >&2
	exit 1
fi
if [ "${1:-}" = --key ]; then
	echo "$key"
	exit 0
fi
rm -rf dist app.tar.gz
if [ "$(cat .cache/key 2>/dev/null)" != "$key" ] || [ ! -s .cache/binary/vaultwarden ]; then
	rm -rf .cache
	start=$(date +%s)
	# The commit the image was built from, which the compile must be at
	# (the Dockerfile's build stage says why).
	image=$(sed -n 's/^FROM \([^ ]*\) AS vaultwarden$/\1/p' Dockerfile)
	revision=$(docker buildx imagetools inspect "$image" \
		--format "{{with index .Image \"$platform\"}}{{index .Config.Labels \"org.opencontainers.image.revision\"}}{{end}}")
	if [ -z "$revision" ]; then
		echo "$image has no org.opencontainers.image.revision label for $platform: no commit to compile" >&2
		exit 1
	fi
	docker build --build-arg VAULTWARDEN_REVISION="$revision" --target binary --output type=local,dest=.cache/binary .
	echo "$key" >.cache/key
	echo "compiled vaultwarden in $(($(date +%s) - start)) s"
else
	echo "vaultwarden from .cache/, key $key"
fi
docker build --build-context binary=.cache/binary --target release --output type=local,dest=dist .
tar -czf app.tar.gz -C dist .
echo "built app.tar.gz ($(wc -c < app.tar.gz | tr -d ' ') bytes, $platform)"
