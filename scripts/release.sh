#!/usr/bin/env bash
set -euo pipefail

bump="${1:-patch}"
if [[ $# -gt 1 || ! "$bump" =~ ^(patch|minor|major)$ ]]; then
    echo 'Usage: bash scripts/release.sh [patch|minor|major]' >&2
    exit 2
fi

if [[ "$(git config user.name)" != 'Kyxie' || "$(git config user.email)" != 'kyriexie@outlook.com' ]]; then
    echo 'Set the repository Git identity to Kyxie <kyriexie@outlook.com> before releasing.' >&2
    exit 1
fi

if [[ -n "$(git status --porcelain)" ]]; then
    echo 'Commit or remove working tree changes before releasing.' >&2
    exit 1
fi

branch="$(git symbolic-ref --quiet --short HEAD)" || {
    echo 'Release from a branch with a commit.' >&2
    exit 1
}
git rev-parse --verify HEAD >/dev/null

git fetch --quiet origin --tags
remote_ref="$(git ls-remote --heads origin "refs/heads/$branch")"
remote_head="${remote_ref%%$'\t'*}"
if [[ -n "$remote_head" ]] && ! git merge-base --is-ancestor "$remote_head" HEAD; then
    echo "Local $branch is behind or diverged from origin/$branch. Pull first." >&2
    exit 1
fi

latest="$(git tag --list 'v*.*.*' --sort=-version:refname | awk '/^v[0-9]+\.[0-9]+\.[0-9]+$/ && !found {print; found=1}')"
latest="${latest:-v0.0.0}"
IFS=. read -r major minor patch <<< "${latest#v}"

case "$bump" in
    patch) patch=$((10#$patch + 1)) ;;
    minor) minor=$((10#$minor + 1)); patch=0 ;;
    major) major=$((10#$major + 1)); minor=0; patch=0 ;;
esac

tag="v$major.$minor.$patch"
git tag "$tag"
if ! git push --atomic origin "HEAD:refs/heads/$branch" "refs/tags/$tag"; then
    git tag --delete "$tag" >/dev/null
    echo 'Release push failed. The local release tag was removed.' >&2
    exit 1
fi

echo "$tag"
