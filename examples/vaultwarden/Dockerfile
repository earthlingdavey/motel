# The release directory the box runs, built from pinned parts and
# checked before it leaves this machine. scripts/bundle.sh runs
# `docker build --target release --output …` and tars what comes out;
# nothing from this build is pushed anywhere, and the box never runs a
# container.
#
# Every pin is in this file, each image by the digest of its
# multi-architecture index, so one line serves an amd64 and an arm64
# build and Dependabot's docker ecosystem can bump tag and digest
# together (.github/dependabot.yml).

# The shim's source, a full commit hash that its fetch is checked
# against; Dependabot does not watch it (the README says how to).
ARG IP2UNIX_COMMIT=264f9d08f23d76728f0deeca6dbd391744b9f0c5

# Vaultwarden's own Debian image: its binary, and the web vault built
# for that release, so one pin covers both. Not the -alpine image: its
# binary is static, and the shim below cannot reach a static program.
# The same image is docker.io/vaultwarden/server, at the same digest.
FROM ghcr.io/dani-garcia/vaultwarden:1.37.5@sha256:4fe17f415f90087377d37c755e0ea3cf189dcc6794e49cdd2a9adbb4937d9e1f AS vaultwarden

# Debian 13, the release a motel box runs: the shim is compiled here,
# and the check below runs the release here.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS debian

# ip2unix (LGPL-3.0-only), a preload shim: it turns Vaultwarden's bind
# on its TCP port into a bind on the unix socket motel hands the app.
# Not packaged by Debian, so built here. yaml-cpp, which it reads
# rule files with, is linked in statically: the rules come from -r,
# and the box needs no library for a format the app never uses. The
# two files are taken from the build tree, where the launcher finds its
# library next to itself ($ORIGIN), so the app block needs no
# LD_LIBRARY_PATH.
FROM debian AS shim
ARG IP2UNIX_COMMIT
RUN apt-get update \
	&& DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
		ca-certificates git g++ meson ninja-build pkg-config python3 libyaml-cpp-dev \
	&& rm -rf /var/lib/apt/lists/*
WORKDIR /src
RUN git init -q . \
	&& git fetch -q --depth 1 https://github.com/nixcloud/ip2unix "$IP2UNIX_COMMIT" \
	&& git checkout -q FETCH_HEAD \
	&& [ "$(git rev-parse HEAD)" = "$IP2UNIX_COMMIT" ] \
	&& meson setup build --buildtype release -Dprefer_static=true >/dev/null \
	&& ninja -C build >/dev/null \
	&& mkdir /out \
	&& cp build/ip2unix build/libip2unix.so /out/ \
	&& cp /usr/share/doc/libyaml-cpp-dev/copyright /out/yaml-cpp \
	&& ! readelf -d /out/libip2unix.so /out/ip2unix | grep -q 'libyaml' \
	&& readelf -d /out/ip2unix | grep -q 'RUNPATH.*\[\$ORIGIN/\]'

# The release, assembled and checked on a Debian 13 that holds only
# what the README tells the operator to install: libmariadb3 and
# libpq5, as the binary links all three database clients, though it is
# run with SQLite. scripts/check-release.sh says what it refuses: an
# image that moves to a static build or a newer glibc, or a shim that
# no longer takes hold, fails here, not on the box.
FROM debian AS check
RUN apt-get update \
	&& DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends libmariadb3 libpq5 \
	&& rm -rf /var/lib/apt/lists/*
COPY --from=vaultwarden /vaultwarden /release/vaultwarden
COPY --from=vaultwarden /web-vault /release/web-vault
COPY --from=shim /out/ip2unix /out/libip2unix.so /release/
COPY --from=shim /out/yaml-cpp /release/licenses/yaml-cpp
# Source maps left out: 85 MB of the web vault's 162, which no browser
# fetches unless its developer tools ask.
RUN find /release/web-vault -name '*.map' -delete
# The licence texts, from Debian's common-licenses and yaml-cpp's
# Debian copyright file, and SOURCES.md: which part is under which, and
# its source at the version built, read from the parts themselves so
# that a bump of a pin cannot leave it behind. The web vault's version
# is vw-version.json's, its build's own tag (v2025.12.1+build.3, say),
# not version.json's, the Bitwarden client it was built from. The
# release job of the workflow puts SOURCES.md in the release's notes.
ARG IP2UNIX_COMMIT
RUN set -e; mkdir -p /release/licenses; \
	for l in AGPL-3.0 GPL-3 LGPL-3; do cp "/usr/share/common-licenses/$l" "/release/licenses/$l"; done; \
	vw=$(DATA_FOLDER=/tmp/version /release/vaultwarden --version | sed -n 's/^Vaultwarden \([0-9][0-9.]*\)$/\1/p'); \
	web=$(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' /release/web-vault/vw-version.json); \
	[ -n "$vw" ] && [ -n "$web" ] || { echo "cannot read the versions: vaultwarden '$vw', web vault '$web'" >&2; exit 1; }; \
	printf '%s\n' \
		"# What this release holds, and where its source is" \
		"" \
		"| Part | Licence | Source |" \
		"|---|---|---|" \
		"| \`vaultwarden\`, Vaultwarden $vw | AGPL-3.0 (\`licenses/AGPL-3.0\`) | https://github.com/dani-garcia/vaultwarden/tree/$vw |" \
		"| \`web-vault/\`, the web vault $web, Vaultwarden's build of Bitwarden's web client | GPL-3.0 (\`licenses/GPL-3\`) | https://github.com/dani-garcia/bw_web_builds/tree/v$web |" \
		"| \`ip2unix\`, \`libip2unix.so\`, ip2unix at $IP2UNIX_COMMIT | LGPL-3.0 (\`licenses/LGPL-3\`, with \`licenses/GPL-3\`) | https://github.com/nixcloud/ip2unix/tree/$IP2UNIX_COMMIT |" \
		"" \
		"Unmodified, taken from ghcr.io/dani-garcia/vaultwarden:$vw (the binary and the web vault) and built from source (ip2unix, with Debian's yaml-cpp linked in statically: https://github.com/jbeder/yaml-cpp, MIT, \`licenses/yaml-cpp\`)." \
		> /release/SOURCES.md
COPY scripts/check-release.sh /check-release.sh
RUN sh /check-release.sh /release

FROM scratch AS release
COPY --from=check /release/ /
