#!/usr/bin/env bash
# CI receives only a signed record. Reproduce its subjects from the checked
# out commit and validate continuity before anything enters the release draft.
set -euo pipefail
umask 077
fail() { echo "sol-draft: $*" >&2; exit 1; }
out=${1:?expected desktop artifact directory}
repo=apv022/Raytube
config=.github/sol-channel.json
[[ ${GITHUB_REPOSITORY:-} == "$repo" && ${GITHUB_SHA:-} == "$(git rev-parse HEAD)" ]] || fail 'wrong repository or checkout'
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
# Look through every published release, even if Latest was moved or a newer
# entry lost an asset. Never fall back to an unverified or reset lineage.
gh api --paginate "repos/$repo/releases?per_page=100" | jq -s . >"$tmp/pages"
history=$(jq -ec 'select(type=="array" and length>0 and all(.[];type=="array") and
    all(.[][]; (.draft|type)=="boolean" and (.prerelease|type)=="boolean" and
         (.tag_name|type)=="string" and (.assets|type)=="array")) |
  [ .[][] | select(.draft==false and .prerelease==false) |
    {tag:.tag_name, sdk:any(.assets[]; .name=="sol-channel.bin" or (.name|startswith("raytube-sol-")))} ]' "$tmp/pages")
has_sdk=$(jq -r 'any(.[];.sdk)' <<<"$history")
if [[ ! -e $config ]]; then
  [[ $has_sdk == false && -z ${SOL_RECORD:-} ]] || fail 'missing reviewed publisher enrollment'
  exit 0
fi
pin=$(jq -er '.publisher' "$config")
prev=$(jq -er '.previous' "$config")
[[ $pin =~ ^[a-z2-7]{52}$ && -n ${SOL_RECORD:-} ]] || fail 'missing publisher or signed record'
printf '%s' "$SOL_RECORD" | base64 -d >"$tmp/sol-channel.bin"
[[ -s $tmp/sol-channel.bin && $(wc -c <"$tmp/sol-channel.bin") -le 40960 ]] || fail 'bad release record size'
if [[ $prev == first ]]; then
  [[ $has_sdk == false ]] || fail 'cannot reset an existing channel'
  previous=--first
else
  [[ $has_sdk == true && $prev =~ ^[a-f0-9]{64}$ ]] || fail 'need the previous authenticated record digest'
  last=$(jq -r '.[].tag | select(test("^v[0-9]+\\.[0-9]+\\.[0-9]+$"))' <<<"$history" | sort -V | tail -1)
  [[ -n $last && $(gh api "repos/$repo/releases/latest" --jq .tag_name) == "$last" ]] || fail 'ambiguous previous release'
  previous="$tmp/previous.bin"
  gh release download "$last" --repo "$repo" --pattern sol-channel.bin --output "$previous"
  [[ $(sha256sum "$previous" | cut -d' ' -f1) == "$prev" ]] || fail 'previous release changed'
fi
scripts/sol-host-release.sh stage "$pin" "$tmp/rebuilt"
mv "$tmp/sol-channel.bin" "$tmp/rebuilt/"
scripts/sol-host-release.sh verify "$pin" "$tmp/rebuilt" "$previous"
for asset in raytube-sol-linux-{amd64,arm64}.tar sol-channel.bin; do
  [[ ! -e $out/$asset && ! -L $out/$asset ]] || fail 'unexpected existing asset'
  mv "$tmp/rebuilt/$asset" "$out/"
done
