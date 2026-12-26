#!/bin/bash
# The last step of .github/workflows/desktop-release.yml, which only a person starts. It checks the
# packages that the build job made and attested, puts them on a draft and publishes it. Any failed
# check stops before anything is public. Needs: DIR with both archives, VERSION, and a gh token.
set -euo pipefail
dir=${1:?directory with the archives}
version=${2:?x.y.z version}
sha=${3:?full commit SHA}
repo=${GITHUB_REPOSITORY:?}
workflow=.github/workflows/desktop-release.yml
tag=v$version
notes=$PWD/docs/releases/$tag.md
fail() { printf 'publish: %s\n' "$*" >&2; exit 1; }
[[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || fail "bad version $version"
[[ $sha =~ ^[0-9a-f]{40}$ ]] || fail 'bad commit'
[[ -s $notes ]] || fail "write docs/releases/$tag.md first"
# Drafts count as well: a second run must not add another release beside one that failed half way.
tags=$(gh api "repos/$repo/releases?per_page=100" --jq '.[].tag_name')
if grep -Fxq "$tag" <<< "$tags"; then fail "$tag already has a release or a draft"; fi
refs=$(gh api "repos/$repo/git/matching-refs/tags/$tag" --jq '.[].ref')
if grep -Fxq "refs/tags/$tag" <<< "$refs"; then fail "the tag $tag exists"; fi
latest=$(grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' <<< "$tags" | sort -V | tail -1 || true)
[[ -z $latest || $(printf '%s\n%s\n' "$latest" "$tag" | sort -V | tail -1) == "$tag" ]] || fail "$tag is older than $latest"

sdk=()
if [[ -f .github/sol-channel.json ]]; then
  [[ $(git rev-parse HEAD) == "$sha" && $(jq -er .version app.json) == "$version" ]] || fail 'wrong SDK checkout'
  sdk=(raytube-sol-linux-amd64.tar raytube-sol-linux-arm64.tar sol-channel.bin)
fi
cd "$dir"
files=(raytube-linux-amd64.tar.gz raytube-linux-arm64.tar.gz)
files+=("${sdk[@]}")
[[ $(ls -A | LC_ALL=C sort) == "$(printf '%s\n' "${files[@]}" | LC_ALL=C sort)" ]] || fail 'unexpected files from the build'
sha256sum "${files[@]}" > SHA256SUMS
amd64=$(sha256sum "${files[0]}" | cut -d' ' -f1)
# One attestation covers all candidate assets. install.sh and raytube update read it from the release.
gh api "repos/$repo/attestations/sha256:$amd64" --jq '.attestations[].bundle' > raytube-linux.sigstore.json
[[ -s raytube-linux.sigstore.json ]] || fail 'no attestation'
for f in "${files[@]}"; do
  gh attestation verify "$f" --repo "$repo" --source-digest "$sha" --deny-self-hosted-runners \
    --bundle raytube-linux.sigstore.json --cert-identity "https://github.com/$repo/$workflow@refs/heads/master" \
    || fail "$f is not the attested build"
  [[ $f == *.tar.gz ]] || continue
  [[ $(tar -tzf "$f" | sort) == "$(printf 'app.json\nicon.svg\nraytube')" ]] || fail "unexpected files in $f"
  tar -xOf "$f" app.json | jq -e --arg v "$version" '.id == "raytube" and .version == $v and .exec == "raytube"' > /dev/null \
    || fail "$f has the wrong app.json"
done
run=$(mktemp -d)
trap 'rm -rf "$run"' EXIT
tar -xzf "${files[0]}" -C "$run" raytube
[[ $("$run/raytube" version --json) == "{\"version\":\"$version\"}" ]] || fail 'the binary reports another version'

assets=("${files[@]}" SHA256SUMS raytube-linux.sigstore.json)
gh release create "$tag" "${assets[@]}" --repo "$repo" --target "$sha" --title "RayTube $tag" --notes-file "$notes" --draft
[[ $(gh release view "$tag" --repo "$repo" --json assets --jq '.assets | length') == "${#assets[@]}" ]] || fail 'the draft is missing files'
if (( ${#sdk[@]} )); then
  # Check the actual uploaded bytes, not just the count. The REST API
  # supplies digest even when the runner's gh release view omits it.
  gh api --paginate "repos/$repo/releases?per_page=100" | jq -s . > "$run/drafts"
  jq -e --arg tag "$tag" --arg sha "$sha" --argjson n "${#assets[@]}" '
    [.[][] | select(.tag_name==$tag)] | select(length==1) | .[0] |
    select(.draft==true and .target_commitish==$sha and (.assets|length)==$n) |
    .assets' "$run/drafts" > "$run/assets" || fail 'unexpected draft identity'
  for f in "${assets[@]}"; do
    digest=sha256:$(sha256sum "$f" | cut -d' ' -f1)
    jq -e --arg name "$f" --arg hash "$digest" 'any(.[]; .name==$name and .state=="uploaded" and .digest==$hash)' "$run/assets" >/dev/null \
      || fail "missing or changed draft asset $f"
  done
fi
gh release edit "$tag" --repo "$repo" --draft=false --latest
