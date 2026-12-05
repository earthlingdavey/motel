#!/bin/sh
# Builds motel's website for one server and packs it as the release
# tarball a motel app deploys: the binary `site`, alone, at the
# archive's root. `make site-tarball` runs it in the dev container,
# from the repository root, which is where it writes build/site.tar.gz:
#
#   SITE_ARCH      the server's architecture, amd64 or arm64
#   SITE_RELEASE   a release's tag (vN.N.N): the page is stamped as that
#                  release's (site/README.md). Empty for a build of main
#
# One commit, architecture and tag give the same bytes wherever and
# whenever they are built: a version's bytes are the server's for good,
# other bytes under it are refused (422), and a re-run of a deploy job
# builds again. So Go records no VCS state (whether the checkout is
# dirty, which a container's own writes can change) and no paths, and
# builds outside the workspace; and the tar's order, owner, mode and
# time are fixed, gzipped with no name or time. It builds twice, the
# second time with an empty build cache and another umask, and fails if
# the two differ, before anything is pushed anywhere.
set -eu

# A run that fails leaves no tarball of an earlier one to push.
rm -f build/site.tar.gz
arch=${SITE_ARCH:-}
rel=${SITE_RELEASE:-}
case $arch in
amd64|arm64) ;;
*) printf "site-tarball: SITE_ARCH is '%s', not amd64 or arm64\n" "$arch" >&2; exit 1 ;;
esac
# The binary refuses any other stamp at start, which on a server is a
# failed deploy; refused here, it is a failed build.
tag=
case $rel in
# A newline is outside the class: grep would read two lines.
*[!v0-9.]*) ;;
*) printf '%s\n' "$rel" | grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+' && tag=$rel ;;
esac
if [ -n "$rel" ] && [ -z "$tag" ]; then
	printf "site-tarball: SITE_RELEASE is '%s', not a release tag (vN.N.N)\n" "$rel" >&2
	exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

pack() { # <dir> <tarball>
	mkdir "$1"
	GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=$arch GOFLAGS=-buildvcs=false \
		go build -C site -trimpath -ldflags "-s -w${rel:+ -X main.release=$rel}" -o "$1/site" .
	# Not a pipe, whose status would be gzip's alone.
	tar --format=ustar --numeric-owner --owner=0 --group=0 --mode=0755 --mtime=@0 \
		-C "$1" -cf "$1.tar" site
	gzip -9 -n <"$1.tar" >"$2"
}
pack "$work/a" "$work/a.tar.gz"
(
	umask 077
	export GOCACHE="$work/cache"
	pack "$work/b" "$work/b.tar.gz"
)
cmp -s "$work/a.tar.gz" "$work/b.tar.gz" || {
	echo "site-tarball: two builds of this checkout differ, so a re-run's deploy would be refused; nothing written" >&2
	exit 1
}
cp "$work/a.tar.gz" build/site.tar.gz
# The container is root; the host's user reads it, and removes it.
chmod a+rw build/site.tar.gz
echo "build/site.tar.gz: $(sha256sum <build/site.tar.gz | cut -d' ' -f1) (linux/$arch${rel:+, $rel})"
