#!/bin/sh
# The guards of a release, run by .github/workflows/release.yml.
#
#   scripts/release.sh check   checks the merge commit at HEAD, and prints tag=<version>
#   scripts/release.sh notes   prints the version's section of CHANGELOG.md
#
# check needs the whole history, with the tags and origin/main. The version is the constant Version of
# version.go.
set -eu
cd "${RELEASE_DIR:-$(dirname "$0")/..}"

fail() {
	echo "release: $1" >&2
	exit 1
}

version=$(sed -n 's/^[[:space:]]*Version = "\(.*\)"$/\1/p' version.go)
echo "$version" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' ||
	fail "Version of version.go is \"$version\", want vMAJOR.MINOR.PATCH"

notes() {
	awk -v heading="## $version" '
		/^## / { on = ($0 == heading); next }
		on && (seen || NF) { seen = 1; print }
	' CHANGELOG.md
}

check() {
	# Go takes a version from v2 on only under a module path that ends in it.
	major=${version%%.*}
	module=$(sed -n 's/^module //p' go.mod)
	case $major in
	v0 | v1) ;;
	*) [ "${module##*/}" = "$major" ] || fail "$version needs the module path to end in /$major, and it is $module" ;;
	esac

	[ -n "$(notes)" ] || fail "CHANGELOG.md has no section \"## $version\" with the changes"

	# What is released is what main holds: nothing is written on release itself, and nothing is squashed.
	from=$(git rev-parse --verify --quiet 'HEAD^2' || git rev-parse HEAD)
	git merge-base --is-ancestor "$from" origin/main ||
		fail "the release does not come from main: merge main into release with a merge commit, not a squash or a rebase"
	[ "$(git rev-parse 'HEAD^{tree}')" = "$(git rev-parse "$from^{tree}")" ] ||
		fail "release holds changes that main lacks: bring them to main first"

	if at=$(git rev-parse --verify --quiet "refs/tags/$version^{commit}"); then
		[ "$at" = "$(git rev-parse HEAD)" ] || fail "$version is released already: raise Version in version.go on main"
	else
		newest=$({ git tag -l 'v[0-9]*'; echo "$version"; } | sort -V | tail -n 1)
		[ "$newest" = "$version" ] || fail "$version is older than $newest, which is released"
	fi
	echo "tag=$version"
}

case "${1:-}" in
check) check ;;
notes) notes ;;
*)
	echo "usage: $0 check|notes" >&2
	exit 2
	;;
esac
