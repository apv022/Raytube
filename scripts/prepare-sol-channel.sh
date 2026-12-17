#!/usr/bin/env bash
# Prepare one offline release record from reviewed Linux host bundles.
# Does not create production keys, publish, or start Sol.
set -euo pipefail
if [[ $# != 4 ]]; then
  echo "usage: $0 VERSION EXISTING_CHANNEL_KEY BUILD_DIRECTORY NEW_RECORD_FILE" >&2
  exit 2
fi
fail() { echo "prepare-sol-channel: $*" >&2; exit 1; }
version=$1 key=$2 dir=$3 record=$4
[[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || fail "invalid release version"
[[ -f $key && ! -L $key ]] || fail "need an existing regular channel key file"
[[ ! -e $record && ! -L $record ]] || fail "output already exists"
tmp=$(mktemp "$(dirname -- "$record")/.raytube-record.XXXXXXXX")
trap 'rm -f -- "$tmp"' EXIT
args=()
for platform in linux-amd64 linux-arm64; do
  bundle="$dir/raytube-$platform.tar.gz"
  [[ -f $bundle && ! -L $bundle ]] || fail "missing $platform archive"
  [[ $(tar -tzf "$bundle" | LC_ALL=C sort) == "$(printf 'app.json\nicon.svg\nraytube\n')" ]] || fail "unexpected archive entry for $platform"
  manifest=$(tar -xOzf "$bundle" -- app.json)
  [[ $(sed -nE 's/^[[:space:]]*"id":[[:space:]]*"([^"]+)".*/\1/p' <<<"$manifest") == raytube ]] || fail "wrong app ID for $platform"
  [[ $(sed -nE 's/^[[:space:]]*"version":[[:space:]]*"([^"]+)".*/\1/p' <<<"$manifest") == "$version" ]] || fail "wrong manifest version for $platform"
  args+=(--artifact "$platform=$bundle")
done
"${SOL:-sol}" channel publish --key "$key" --app raytube --version "$version" "${args[@]}" --out "$tmp" >/dev/null
ln -T -- "$tmp" "$record" || fail "could not create new output"
printf 'Signed record saved at %s; not hosted or published.\n' "$record"
