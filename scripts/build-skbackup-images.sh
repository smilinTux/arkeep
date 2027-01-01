#!/usr/bin/env bash
# build-skbackup-images.sh: build the Arkeep server and agent images from a worktree,
# stamped with a version the way the upstream release stamps it.
#
# Releases (.goreleaser.yml) link every binary with
#   -X main.version={{.Version}} -X main.commit={{.Commit}} -X main.date={{.Date}}
# where Version is the tag without its "v", Commit the full sha and Date the
# build time in RFC 3339 UTC. server/Dockerfile and agent/Dockerfile take the
# same three values as the build args VERSION, COMMIT and BUILD_DATE and pass
# them to the same ldflags; without them a build says "dev". This script
# passes them, with the version <upstream tag>+sk<shortsha>, e.g.
# 0.13.2+sk11aa439 (semver build metadata).
#
# Usage:
#   build-skbackup-images.sh [options] <worktree>
#
# Options:
#   --registry <prefix>   also tag <prefix>/arkeep-server:sk-<short> and
#                         <prefix>/arkeep-agent:sk-<short>
#   --push                push the --registry tags (needs --registry)
#   --only server|agent   build one image only
#   --out <dir>           where the agent binary goes
#                         (default: ./bin/skbackup-<short>)
#   --allow-dirty         build a worktree with uncommitted changes (the
#                         version then gets a ".dirty" suffix)
#
# Images: skbackup:<short>-server and skbackup:<short>-agent (local tags),
# plus the --registry tags. The agent binary (linux/amd64, restic and rclone
# embedded, the one the agent image runs) is copied out of the agent image to
# <out>/arkeep-agent with a SHA256SUMS file, for the .deb repack.
#
# GITHUB_TOKEN, if set, is passed to the agent build as the github_token
# secret (the restic download goes through the GitHub API), as CI does.
set -euo pipefail

registry=""
push=0
only=""
out=""
allow_dirty=0
worktree=""

die() { echo "build-skbackup-images: $*" >&2; exit 1; }

while [ $# -gt 0 ]; do
	case "$1" in
	--registry) registry="${2:?--registry needs a value}"; shift 2 ;;
	--push) push=1; shift ;;
	--only) only="${2:?--only needs server or agent}"; shift 2 ;;
	--out) out="${2:?--out needs a directory}"; shift 2 ;;
	--allow-dirty) allow_dirty=1; shift ;;
	-h|--help) sed -n '2,32p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
	-*) die "unknown option $1" ;;
	*) [ -z "$worktree" ] || die "one worktree only"; worktree="$1"; shift ;;
	esac
done

[ -n "$worktree" ] || die "usage: build-skbackup-images.sh [options] <worktree> (see --help)"
[ -d "$worktree" ] || die "no such directory: $worktree"
worktree="$(cd "$worktree" && pwd -P)"
case "$only" in ""|server|agent) ;; *) die "--only takes server or agent" ;; esac
[ "$push" = 0 ] || [ -n "$registry" ] || die "--push needs --registry"

git -C "$worktree" rev-parse --git-dir >/dev/null 2>&1 || die "$worktree is not a git worktree"
[ -f "$worktree/server/Dockerfile" ] && [ -f "$worktree/agent/Dockerfile" ] || die "$worktree is not an Arkeep checkout"

commit="$(git -C "$worktree" rev-parse HEAD)"
short="$(git -C "$worktree" rev-parse --short=7 HEAD)"
# The nearest release tag (vX.Y.Z, no pre-releases) the commit is built on.
tag="$(git -C "$worktree" describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' --exclude '*-*' HEAD 2>/dev/null)" ||
	die "no release tag (vX.Y.Z) reachable from HEAD: fetch the upstream tags (git fetch upstream --tags)"
version="${tag#v}+sk${short}"

if [ -n "$(git -C "$worktree" status --porcelain --untracked-files=no)" ]; then
	[ "$allow_dirty" = 1 ] || die "$worktree has uncommitted changes: commit them, or pass --allow-dirty"
	version="${version}.dirty"
fi
build_date="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
out="${out:-$worktree/bin/skbackup-${short}}"

echo "build-skbackup-images: $worktree"
echo "  version $version, commit $commit, date $build_date"

# build <image> <dockerfile> <local tag> [extra docker build args...]
build() {
	local image="$1" dockerfile="$2" local_tag="$3"
	shift 3
	local tags=(-t "$local_tag")
	[ -z "$registry" ] || tags+=(-t "${registry%/}/${image}:sk-${short}")
	DOCKER_BUILDKIT=1 docker build \
		-f "$worktree/$dockerfile" \
		--build-arg "VERSION=$version" \
		--build-arg "COMMIT=$commit" \
		--build-arg "BUILD_DATE=$build_date" \
		--label "org.opencontainers.image.title=$image" \
		--label "org.opencontainers.image.version=$version" \
		--label "org.opencontainers.image.revision=$commit" \
		--label "org.opencontainers.image.created=$build_date" \
		--label "org.opencontainers.image.source=https://github.com/smilinTux/arkeep" \
		--label "org.opencontainers.image.licenses=Apache-2.0" \
		"${tags[@]}" "$@" "$worktree"
	# The binary must report the version it was given.
	local reported
	reported="$(docker run --rm --entrypoint "/usr/local/bin/$image" "$local_tag" version)"
	echo "  $local_tag: $reported"
	case "$reported" in *" $version "*) ;; *) die "$local_tag reports \"$reported\", not $version" ;; esac
	if [ "$push" = 1 ]; then
		docker push "${registry%/}/${image}:sk-${short}"
	fi
}

if [ "$only" != agent ]; then
	build arkeep-server server/Dockerfile "skbackup:${short}-server"
fi

if [ "$only" != server ]; then
	secret=()
	[ -z "${GITHUB_TOKEN:-}" ] || secret=(--secret id=github_token,env=GITHUB_TOKEN)
	build arkeep-agent agent/Dockerfile "skbackup:${short}-agent" "${secret[@]}"

	mkdir -p "$out"
	cid="$(docker create "skbackup:${short}-agent")"
	trap 'docker rm -f "$cid" >/dev/null 2>&1 || true' EXIT
	docker cp "$cid:/usr/local/bin/arkeep-agent" "$out/arkeep-agent"
	docker rm -f "$cid" >/dev/null
	trap - EXIT
	chmod 0755 "$out/arkeep-agent"
	(cd "$out" && sha256sum arkeep-agent > SHA256SUMS)
	echo "  agent binary: $out/arkeep-agent ($("$out/arkeep-agent" version))"
fi

echo "build-skbackup-images: done, version $version"
