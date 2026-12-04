#!/bin/sh
# Builds motel's website and deploys it to its server: the one way both
# deploy paths take (site/README.md says which goes where).
#
#   sh .github/scripts/site-deploy.sh dev       .github/workflows/site-dev.yml
#   sh .github/scripts/site-deploy.sh release   release.yml's site job
#
#   MOTEL_URL     the site's webhook on its server, https://<deploy host>/site
#   SITE_ARCH     the server's architecture, amd64 or arm64
#   GITHUB_SHA, GITHUB_REF_NAME, GITHUB_REPOSITORY, and for release
#   GH_TOKEN: as Actions sets them, and the job's own token
#
# dev builds main unstamped, as version <the commit's first 12
# characters>; release builds the tag stamped, as version <the tag>. The
# tarball (make site-tarball) is pushed in the request by the examples'
# own deploy script, which mints the job's OIDC token: no GitHub release
# is made (a box's `releases/latest` must stay motel's), and no download
# host is involved.
#
# release leaves the site alone for a prerelease, and for a tag older
# than a published release, as release.yml's templates job does its
# mirrors: a fix to an older line puts no older page up. A newer tag
# whose release never went out (its CI failed) holds nothing back,
# since only published releases count.
set -eu

case ${1:-} in
dev)
	rel=
	version=$(printf '%.12s' "${GITHUB_SHA:?}")
	;;
release)
	tag=${GITHUB_REF_NAME:?}
	case $tag in
	*-*) echo "site-deploy: $tag is a prerelease; the site is left as it is"; exit 0 ;;
	esac
	# On a line of its own, so that gh failing stops the script instead
	# of reading as no releases.
	published=$(gh api --paginate "repos/${GITHUB_REPOSITORY:?}/releases" \
		--jq '.[] | select((.draft or .prerelease) | not) | .tag_name')
	newest=$(printf '%s\n%s\n' "$published" "$tag" | grep -v -e - -e '^$' | sort -V | tail -n 1)
	if [ "$newest" != "$tag" ]; then
		echo "site-deploy: release $newest is newer than $tag; the site is left as it is"
		exit 0
	fi
	rel=$tag
	version=$tag
	;;
*)
	echo "usage: site-deploy.sh dev|release" >&2
	exit 1
	;;
esac

make site-tarball SITE_ARCH="${SITE_ARCH:-}" SITE_RELEASE="$rel"
VERSION=$version sh examples/node/scripts/deploy.sh build/site.tar.gz
