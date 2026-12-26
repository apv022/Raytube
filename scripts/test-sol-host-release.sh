#!/usr/bin/env bash
# Disposable Linux channel key and daemon. No publisher service or live profile.
set -euo pipefail
umask 077
root=$(mktemp -d)
cleanup() {
  if [[ -n ${pid:-} ]]; then kill -INT "$pid" || true; wait "$pid" || true; fi
  rm -rf -- "$root"
}
trap cleanup EXIT
refuse() { if "$@" >/dev/null 2>&1; then echo 'unexpected success' >&2; exit 1; fi; }
unset SOL_API SOL_AGENT_KEY SOL_APP_TOKEN
export SOL_DIR="$root/host" SOL_NOTIFY=off SOL_NO_BROWSER=1
sol=${SOL:-sol}
pub=scripts/sol-host-release.sh
pin=$("$sol" channel new fixture --out "$root/key" | awk '/^Channel / {print $3}')
other=$("$sol" channel new other --out "$root/other" | awk '/^Channel / {print $3}')
out="$root/packages"
version=$(jq -er .version app.json)
"$pub" stage "$pin" "$out"
refuse "$pub" stage "$pin" "$out"
refuse "$pub" sign "$pin" "$out" --first "$root/other"
[[ ! -e $out/sol-channel.bin ]]
"$pub" sign "$pin" "$out" --first "$root/key" >/dev/null
refuse "$pub" sign "$pin" "$out" --first "$root/key"
refuse "$pub" verify "$other" "$out" --first
refuse "$pub" verify "$pin" "$out" "$out/sol-channel.bin"
"$pub" verify "$pin" "$out" --first > "$root/verified"
for arch in amd64 arm64; do
  tarball="$out/raytube-sol-linux-$arch.tar"
  grep -Fxq "sol app bootstrap raytube apv022/Raytube $pin $(sha256sum "$tarball" | cut -d' ' -f1)" "$root/verified"
done
mkdir "$root/app"
tar -xf "$out/raytube-sol-linux-$(go env GOARCH).tar" -C "$root/app"
"$root/app/raytube" version --json | jq -e --arg v "$version" '.version==$v' >/dev/null
printf x >>"$tarball"
refuse "$pub" verify "$pin" "$out" --first
"$sol" init --name Owner --device Test --transport clearnet --listen 127.0.0.1:0 --ui 127.0.0.1:0 --files "$root/files" >/dev/null
"$sol" run >"$root/daemon.log" 2>&1 & pid=$!
for i in {1..100}; do "$sol" status >/dev/null 2>&1 && break; sleep .2; done
"$sol" app install "$root/app"
"$sol" app trust-updates raytube "$version" apv022/Raytube "$pin"
for i in {1..100}; do "$sol" do raytube.status --json >"$root/status" 2>/dev/null && break; sleep .2; done
jq -e --arg dir "$SOL_DIR/appdata/raytube" '.in_sol and (.public.open==false) and .storage.data_dir==$dir' "$root/status" >/dev/null
"$sol" do raytube.channel.create --handle fixture --name Test --json > /dev/null
# Exercise the managed-bundle exclusion without touching any existing service.
printf '{}\n' >"$SOL_DIR/apps/raytube/studio-config.json"
if "$sol" update --apps --check >"$root/check" 2>&1; then exit 1; fi
grep -Fq "raytube $version: skipped: managed RayTube Studio" "$root/check"
"$sol" app revoke-updates raytube "$version"
"$sol" do raytube.status --json | jq -e '.channels==1' >/dev/null
echo 'PASS both signed host packages, publisher and artifact checks, local host, private library and managed exclusion'
