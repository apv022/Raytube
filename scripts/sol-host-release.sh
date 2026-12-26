#!/usr/bin/env bash
# Detached Linux host packages. Never edits a service install or starts a release.
set -euo pipefail
umask 077
fail() { echo "sol-host-release: $*" >&2; exit 1; }
[[ $# -ge 3 ]] || fail 'usage: stage PUBLISHER NEW_DIR | {sign|verify} PUBLISHER DIR {--first|PREVIOUS_RECORD} [KEY_FILE for sign]'
op=$1 pin=$2 out=$3
[[ $pin =~ ^[a-z2-7]{52}$ ]] || fail 'need the independently confirmed public channel ID'
tool=${SOLPUBLISH:-solpublish}
version=$(jq -er 'select(.id=="raytube" and .exec=="raytube" and .ui=="/" and
  (.paired_ui != true) and (has("updates")|not)) | .version' app.json)
[[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || fail 'expected stable app version'
repo=apv022/Raytube
# Bind even a source-only change to the owner's signature. CI independently
# rebuilds both packages at this exact revision before attesting them.
source_sha=$(git rev-parse --verify HEAD)
[[ $source_sha =~ ^[0-9a-f]{40}$ ]] || fail 'need a Git checkout'

if [[ $op == stage ]]; then
  [[ $# == 3 ]] || fail 'stage takes only PUBLISHER NEW_DIR'
  mkdir -- "$out"
fi
[[ -d $out && ! -L $out ]] || fail 'expected a regular output directory'
tmp=$(mktemp -d -- "$out/.prepare.XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
# No service configuration, library, launcher, or existing build directory
# enters the staging tree. Keep the packaged and embedded version identical.
jq --arg publisher "$pin" --arg repo "$repo" \
  '. + {updates:{method:"github-channel",format:"sol-app",repository:$repo,publisher:$publisher}}' app.json >"$tmp/app.json"
if [[ $op == stage ]]; then
  mkdir "$tmp/bundle"
  cp "$tmp/app.json" icon.svg "$tmp/bundle/"
  printf '%s\n' "$source_sha" >"$tmp/bundle/source-commit.txt"
  for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS=linux GOARCH=$arch "${GO:-go}" build -mod=readonly -trimpath -buildvcs=false \
      -ldflags "-X main.buildVersion=$version" -o "$tmp/bundle/raytube" ./cmd/raytube
    "$tool" pack --dir "$tmp/bundle" --out "$out/raytube-sol-linux-$arch.tar"
  done
  exit 0
fi
args=(--app raytube --version "$version" --publisher "$pin" --repository "$repo")
case $op:$# in sign:5|verify:4) ;; *) fail 'expected sign or verify with explicit history' ;; esac
if [[ $4 == --first ]]; then args+=(--first); else args+=(--previous "$4"); fi
for arch in amd64 arm64; do
  artifact="$out/raytube-sol-linux-$arch.tar"
  [[ -f $artifact && ! -L $artifact ]] || fail 'expected regular package'
  [[ $(tar -tf "$artifact") == $'app.json\nicon.svg\nraytube\nsource-commit.txt' ]] || fail 'unexpected package contents'
  tar -xOf "$artifact" app.json | cmp - "$tmp/app.json" || fail 'unexpected manifest'
  tar -xOf "$artifact" icon.svg | cmp - icon.svg || fail 'unexpected icon'
  tar -xOf "$artifact" source-commit.txt | cmp - <(printf '%s\n' "$source_sha") || fail 'unexpected source revision'
  args+=(--artifact "linux-$arch=$artifact")
done
record="$out/sol-channel.bin"
if [[ $op == sign ]]; then
  [[ ! -e $record && ! -L $record ]] || fail "record already exists"
  "$tool" sign "${args[@]}" --key "$5" --out "$tmp/record"
  "$tool" verify "${args[@]}" --record "$tmp/record"
  ln -T -- "$tmp/record" "$record" || fail 'could not create new record'
else
  "$tool" verify "${args[@]}" --record "$record"
fi
