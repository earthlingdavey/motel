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

# Vaultwarden's own Debian image, for two things: the web vault built
# for its release, and which release that is. The binary is compiled
# below from that release's source, so this one line moves both: a bump
# of it builds the new tag. The same image is
# docker.io/vaultwarden/server, at the same digest.
FROM ghcr.io/dani-garcia/vaultwarden:1.37.5@sha256:4fe17f415f90087377d37c755e0ea3cf189dcc6794e49cdd2a9adbb4937d9e1f AS vaultwarden

# The release the image holds, as its own binary says.
FROM vaultwarden AS version
RUN DATA_FOLDER=/tmp/version /vaultwarden --version \
	| sed -n 's/^Vaultwarden \([0-9][0-9.]*\)$/\1/p' >/version \
	&& [ -s /version ]

# Vaultwarden from source, at the tag of the image's release, which
# must be the commit the image was built from: VAULTWARDEN_REVISION,
# the image's org.opencontainers.image.revision label, which
# scripts/bundle.sh reads from the registry, as a Dockerfile cannot. So
# a tag moved upstream fails the build, where the digest above holds
# the image. Only the SQLite backend (SQLite itself compiled in): the
# box then needs no library a bare Debian 13 lacks, where the image's
# binary links the MySQL and PostgreSQL clients too. --locked builds the crates the
# release's Cargo.lock names, fetched from crates.io, and runs their
# build scripts here. The toolchain is this image's, not the one the
# source's rust-toolchain.toml names, which rustup would download;
# cargo refuses a toolchain older than the source's rust-version. The
# project's Cargo.toml denies every warning; -W warnings undoes that
# one setting, so a lint a newer Rust adds, which warns by default,
# warns. A lint the project denies by name or by group (unused,
# future_incompatible and others), forbids (unsafe_code), or rustc
# denies by default (arithmetic_overflow) still fails the build.
# The project's own release profile (fat LTO, one codegen unit): about
# five minutes on seven cores or on two, and its last step, the link
# of Vaultwarden's own crate, holds 6 GB [measured, 2026-12-11: 4 min
# 44 s on this example's build with seven arm64 cores; 5 min 30 s and
# a largest process of 6.08 GB with two cores and 8 GB]. A kill for
# memory there shows only as cargo's "signal: 9", so a failure says
# so. /out is made after the compile, whose build scripts run as
# root here and could otherwise write to it, and only its three
# files leave this stage.
FROM rust:1.99.1-trixie@sha256:8a4e90c7946b74626488b1446f712c0fe0ed1a596cbd3d871684bc9c5433ae07 AS build
ARG VAULTWARDEN_REVISION
COPY --from=version /version /version
WORKDIR /src
RUN set -e; v=$(cat /version); \
	[ -n "$VAULTWARDEN_REVISION" ] || { echo "no VAULTWARDEN_REVISION: build with scripts/bundle.sh, which reads it from the image" >&2; exit 1; }; \
	git init -q .; \
	git fetch -q --depth 1 https://github.com/dani-garcia/vaultwarden "refs/tags/$v:refs/tags/$v"; \
	git checkout -q "refs/tags/$v"; \
	commit=$(git rev-parse HEAD); \
	[ "$commit" = "$VAULTWARDEN_REVISION" ] || { echo "tag $v is commit $commit, but the image was built from $VAULTWARDEN_REVISION" >&2; exit 1; }; \
	rustc=$(RUSTUP_TOOLCHAIN=$RUST_VERSION rustc --version); \
	RUSTUP_TOOLCHAIN=$RUST_VERSION RUSTFLAGS='-W warnings' cargo build --locked --release --features sqlite \
		|| { echo "cargo build failed. If a process above was killed (signal: 9, SIGKILL), it ran out of memory: the last step needs about 6 GB. On your own machine, give Docker 8 GB (Docker Desktop: Settings, Resources); in CI, use a runner with more memory, or build on your own machine (the README says how)." >&2; exit 1; }; \
	rm -rf /out; mkdir /out; \
	cp target/release/vaultwarden /out/vaultwarden; \
	echo "$commit" >/out/commit; \
	echo "$rustc" >/out/rustc; \
	rm -rf target "$CARGO_HOME/registry" "$CARGO_HOME/git"

# The binary, the commit it was built from and the compiler. bundle.sh
# keeps this stage's output between builds, keyed on every line above
# (comments and blank lines aside), and gives it back to the build in
# this stage's place, so a build that changes nothing above skips the
# compile.
FROM scratch AS binary
COPY --from=build /out/vaultwarden /out/commit /out/rustc /

# Debian 13, the release a motel box runs: the shim is compiled here,
# and the check below runs the release here.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS debian

# ip2unix (LGPL-3.0-only), a preload shim: it turns Vaultwarden's bind
# on its TCP port into a bind on the unix socket motel hands the app.
# Not packaged by Debian, so built here, from a full commit hash that
# its fetch is checked against; Dependabot does not watch it (the
# README says how to). yaml-cpp, which it reads rule files with, is
# linked in statically: the rules come from -r, and the box needs no
# library for a format the app never uses. The two files are taken
# from the build tree, where the launcher finds its library next to
# itself ($ORIGIN), so the app block needs no LD_LIBRARY_PATH.
FROM debian AS shim
ARG IP2UNIX_COMMIT=264f9d08f23d76728f0deeca6dbd391744b9f0c5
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
	&& echo "$IP2UNIX_COMMIT" >/out/commit \
	&& ! readelf -d /out/libip2unix.so /out/ip2unix | grep -q 'libyaml' \
	&& readelf -d /out/ip2unix | grep -q 'RUNPATH.*\[\$ORIGIN/\]'

# The release, assembled and checked on a bare Debian 13, as a box has
# it. scripts/check-release.sh says what it refuses: a binary that
# needs a library the box lacks or a newer glibc, or a shim that no
# longer takes hold, fails here, not on the box.
FROM debian AS check
COPY --from=binary /vaultwarden /release/vaultwarden
COPY --from=binary /commit /rustc /built/
COPY --from=version /version /built/image-version
COPY --from=vaultwarden /web-vault /release/web-vault
COPY --from=shim /out/ip2unix /out/libip2unix.so /release/
COPY --from=shim /out/yaml-cpp /release/licenses/yaml-cpp
COPY --from=shim /out/commit /built/ip2unix-commit
# Source maps left out: 85 MB of the web vault's 162, which no browser
# fetches unless its developer tools ask.
RUN find /release/web-vault -name '*.map' -delete
# The binary must say it is the release whose web vault it serves. Its
# version comes from the tag it was built at, so this holds a binary
# from .cache/ to the image, not the source to it: the build stage's
# commit check does that.
# Then the licence texts, from Debian's common-licenses and yaml-cpp's
# Debian copyright file, and SOURCES.md: which part is under which, and
# its source at the version built, read from the parts themselves so
# that a bump of a pin cannot leave it behind. The web vault's version
# is vw-version.json's, its build's own tag (v2025.12.1+build.3, say),
# not version.json's, the Bitwarden client it was built from. The
# release job of the workflow puts SOURCES.md in the release's notes.
RUN set -e; mkdir -p /release/licenses; \
	for l in AGPL-3.0 GPL-3 LGPL-3; do cp "/usr/share/common-licenses/$l" "/release/licenses/$l"; done; \
	image=$(cat /built/image-version); \
	vw=$(DATA_FOLDER=/tmp/version /release/vaultwarden --version | sed -n 's/^Vaultwarden \([0-9][0-9.]*\)$/\1/p'); \
	[ "$vw" = "$image" ] || { echo "the binary built is Vaultwarden '$vw', but the image's web vault is for $image" >&2; exit 1; }; \
	commit=$(cat /built/commit); rustc=$(cat /built/rustc); ip2unix=$(cat /built/ip2unix-commit); \
	web=$(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' /release/web-vault/vw-version.json); \
	[ -n "$web" ] || { echo "cannot read the web vault's version" >&2; exit 1; }; \
	printf '%s\n' \
		"# What this release holds, and where its source is" \
		"" \
		"| Part | Licence | Source |" \
		"|---|---|---|" \
		"| \`vaultwarden\`, Vaultwarden $vw | AGPL-3.0 (\`licenses/AGPL-3.0\`) | https://github.com/dani-garcia/vaultwarden/tree/$commit |" \
		"| \`web-vault/\`, the web vault $web, Vaultwarden's build of Bitwarden's web client | GPL-3.0 (\`licenses/GPL-3\`) | https://github.com/dani-garcia/bw_web_builds/tree/v$web |" \
		"| \`ip2unix\`, \`libip2unix.so\`, ip2unix at $ip2unix | LGPL-3.0 (\`licenses/LGPL-3\`, with \`licenses/GPL-3\`) | https://github.com/nixcloud/ip2unix/tree/$ip2unix |" \
		"" \
		"\`vaultwarden\` is built from unmodified source, tag $vw at commit $commit, with \`cargo build --locked --release --features sqlite\` and \`RUSTFLAGS='-W warnings'\` ($rustc): the SQLite backend only, SQLite compiled in, and the crates its Cargo.lock names. The web vault is taken unmodified from ghcr.io/dani-garcia/vaultwarden:$vw. ip2unix is built from unmodified source, with Debian's yaml-cpp linked in statically (https://github.com/jbeder/yaml-cpp, MIT, \`licenses/yaml-cpp\`)." \
		> /release/SOURCES.md
COPY scripts/check-release.sh /check-release.sh
RUN sh /check-release.sh /release

FROM scratch AS release
COPY --from=check /release/ /
