#!/usr/bin/env bash
# Two disposable signed releases through the real packaging scripts. gh is
# replaced before the first API call. Never read a profile or contact GitHub.
set -euo pipefail
umask 077
root=$(mktemp -d)
trap 'rm -rf -- "$root"' EXIT
export GITHUB_REPOSITORY=apv022/Raytube PATH="$root/bin:$PATH" SOL_DIR="$root/node"
unset GH_TOKEN GITHUB_TOKEN SOL_AGENT_KEY SOL_APP_TOKEN SOL_API
export PREV="$root/prev" LOG="$root/log"
mkdir "$root/bin" "$root/source" "$root/dist"
cat >"$root/bin/gh" <<'MOCK'
#!/usr/bin/env bash
set -eu
case "$1 $2" in
  'api repos/apv022/Raytube/commits/master') echo "${MASTER:-$GITHUB_SHA}";;
  'api repos/apv022/Raytube/contents/.github/sol-channel.json?ref='*) base64 .github/sol-channel.json;;
  'api repos/apv022/Raytube/contents/app.json?ref='*) base64 app.json;;
  'api --paginate')
    if [[ -f SHA256SUMS ]]; then
      for f in raytube-linux-*.tar.gz raytube-sol-linux-*.tar sol-channel.bin SHA256SUMS raytube-linux.sigstore.json; do
        hash=$(sha256sum "$f" | cut -d' ' -f1)
        if [[ $f == "${CORRUPT:-}" ]]; then hash=bad; fi
        jq -n --arg name "$f" --arg digest "sha256:$hash" '{name:$name,state:"uploaded",digest:$digest}'
      done | jq -s --arg tag "v$VERSION" --arg sha "$GITHUB_SHA" '[{draft:true,target_commitish:$sha,tag_name:$tag,assets:.}]'
    elif [[ -f $PREV ]]; then
      printf '%s\n' '[{"draft":false,"prerelease":false,"tag_name":"v0.2.0","assets":[{"name":"sol-channel.bin"}]}]'
    else echo '[]'; fi;;
  'api repos/apv022/Raytube/releases/latest') echo v0.2.0;;
  'release download') [[ $3 == v0.2.0 ]]; cp "$PREV" "${!#}";;
  'api repos/apv022/Raytube/releases?per_page=100') echo v0.2.0;;
  'api repos/apv022/Raytube/git/matching-refs/tags/'*) ;;
  'api repos/apv022/Raytube/attestations/sha256:'*) echo '{}';;
  'attestation verify')
    [[ "$*" == *"--source-digest $GITHUB_SHA --deny-self-hosted-runners --bundle raytube-linux.sigstore.json --cert-identity https://github.com/apv022/Raytube/.github/workflows/desktop-release.yml@refs/heads/master" ]]
    [[ $3 != "${UNATTESTED:-}" ]];;
  'release create') [[ "$*" == *"--target $GITHUB_SHA "*" --draft" ]];;
  'release view') echo 7;;
  'release edit') echo "$*" >> "$LOG";;
  *) echo "unexpected gh operation" >&2;exit 1;;
esac
MOCK
chmod +x "$root/bin/gh"
refuse() {
  if "$@" >/dev/null 2>&1; then echo "unexpected success: $1" >&2; exit 1; fi
  [[ ! -s $LOG ]]
}
git ls-files -z | tar -c --null -T - | tar -xf - -C "$root/source"
cd "$root/source"
# The disposable repository rehearses both pre-enrollment and enrolled history.
rm -f .github/sol-channel.json
git init -qb master
commit() {
  git add app.json .github
  git -c user.name=Fixture -c user.email=fixture@example.invalid commit -qm fixture
  GITHUB_SHA=$(git rev-parse HEAD)
  export GITHUB_SHA
}
pin=$("${SOL:-sol}" channel new disposable --out "$root/key" | awk '/^Channel / {print $3}')
enroll() {
  jq -n --arg publisher "$pin" --arg previous "$1" '{publisher:$publisher,previous:$previous}' >.github/sol-channel.json
}
sign() {
  scripts/sol-host-release.sh stage "$pin" "$root/$VERSION"
  scripts/sol-host-release.sh sign "$pin" "$root/$VERSION" "$1" "$root/key" >/dev/null
  SOL_RECORD=$(base64 -w0 "$root/$VERSION/sol-channel.bin")
  export SOL_RECORD
}
draft() { scripts/sol-draft.sh "$root/dist" >/dev/null; }
# Exercise the exact secret-bearing shell step without a GitHub session.
# Only synthetic data enters this subprocess. No key ever enters an argument.
awk '/^      - name: Sign the approved release only/ {found=1}
  found && /^        run: \|/ {emit=1;next}
  emit && /^      - / {exit}
  emit {sub(/^          /,"");print}' .github/workflows/desktop-release.yml >"$root/sign"
test -s "$root/sign"
awk '/^      - name: Recheck the approved source/ {found=1}
  found && /^        run: \|/ {emit=1;next}
  emit && /^      - / {exit}
  emit {sub(/^          /,"");print}' .github/workflows/desktop-release.yml >"$root/review"
test -s "$root/review"
other=$("${SOL:-sol}" channel new other --out "$root/other" | awk '/^Channel / {print $3}')
protected() (
  unset SOL_RECORD
  export RUNNER_TEMP="$root/signer-$VERSION" RAYTUBE_PUBLISHER="$pin" PIN="$pin"
  mkdir "$RUNNER_TEMP"
  export GITHUB_OUTPUT="$RUNNER_TEMP/outputs"
  cp "$(command -v "${SOLPUBLISH:-solpublish}")" "$RUNNER_TEMP/solpublish"
  refuse env RAYTUBE_PUBLISHER="$other" scripts/sol-draft.sh "$RUNNER_TEMP/unsigned" --prepare
  refuse env SOL_RECORD=bogus scripts/sol-draft.sh "$RUNNER_TEMP/unsigned" --prepare
  scripts/sol-draft.sh "$RUNNER_TEMP/unsigned" --prepare
  PREVIOUS=$(jq -er .previous .github/sol-channel.json)
  export PREVIOUS
  printf 'publisher=%s\nprevious=%s\nversion=%s\n' "$pin" "$PREVIOUS" "$VERSION" | cmp - "$GITHUB_OUTPUT"
  MASTER=stale refuse bash "$root/review"
  PREVIOUS=changed refuse bash "$root/review"
  VERSION=wrong refuse bash "$root/review"
  bash "$root/review" >/dev/null
  refuse env -u SOL_CHANNEL_KEY_B64 bash "$root/sign"
  SOL_CHANNEL_KEY_B64=$(base64 -w0 "$root/other")
  export SOL_CHANNEL_KEY_B64
  refuse bash "$root/sign"
  SOL_CHANNEL_KEY_B64=$(base64 -w0 "$root/key")
  GITHUB_SHA=$(printf '%040d' 0) refuse bash "$root/sign"
  RAYTUBE_PUBLISHER="$other" refuse bash "$root/sign"
  [[ ! -e $RUNNER_TEMP/sol-channel.bin ]]
  bash "$root/sign" >"$RUNNER_TEMP/sign.log" 2>&1
  unset SOL_CHANNEL_KEY_B64
  if compgen -G "$RUNNER_TEMP/channel.*" >/dev/null || grep -Fqf <(base64 -w0 "$root/key") "$RUNNER_TEMP/sign.log"; then
    echo 'Signing step exposed key material' >&2; exit 1
  fi
  SOL_RECORD=$(base64 -w0 "$RUNNER_TEMP/sol-channel.bin")
  export SOL_RECORD
  mkdir "$RUNNER_TEMP/verified"
  scripts/sol-draft.sh "$RUNNER_TEMP/verified" >/dev/null
  cmp "$RUNNER_TEMP/sol-channel.bin" "$RUNNER_TEMP/verified/sol-channel.bin"
)
export VERSION=0.2.0
unset SOL_RECORD
sed -i 's/^ "version": "[^"]*",/ "version": "0.2.0",/' app.json
commit
draft
enroll first
commit
refuse draft
protected
sign --first
draft
cmp "$root/dist/sol-channel.bin" "$root/$VERSION/sol-channel.bin"
mv "$root/dist/sol-channel.bin" "$PREV"
rm "$root/dist/"*.tar
refuse draft # no second first release
mv .github/sol-channel.json "$root/enrollment"
refuse env -u SOL_RECORD scripts/sol-draft.sh "$root/dist"
enroll "$(sha256sum "$PREV" | cut -d' ' -f1)"
export VERSION=0.2.1
sed -i 's/^ "version": "[^"]*",/ "version": "0.2.1",/' app.json
commit
refuse draft # previous version's dispatch
echo notes >docs/releases/v0.2.1.md
protected
sign "$PREV"
cp "$PREV" "$root/original"
printf bad >"$PREV"
refuse draft
mv "$root/original" "$PREV"
draft
for arch in amd64 arm64; do
  cmp "$root/dist/raytube-sol-linux-$arch.tar" "$root/$VERSION/raytube-sol-linux-$arch.tar"
  scripts/package-desktop.sh "$VERSION" "$arch" "$root/dist"
done
echo notes >docs/releases/v0.2.1.md
publish() {
  mkdir "$root/draft"
  cp "$root/dist/"* "$root/draft/"
  scripts/publish-linux.sh "$root/draft" "$VERSION" "$GITHUB_SHA"
}
for item in raytube-sol-linux-{amd64,arm64}.tar sol-channel.bin; do
  UNATTESTED=$item refuse publish
  rm -rf "$root/draft"
done
CORRUPT=sol-channel.bin refuse publish
rm -rf "$root/draft"
publish
grep -q -- '--draft=false --latest' "$LOG"
: > "$LOG"
rm -rf "$root/dist";mkdir "$root/dist"
echo >>.github/sol-channel.json # valid unchanged JSON on a different commit
commit
if draft 2>"$root/mismatch"; then echo "accepted another commit" >&2; exit 1; fi
grep -Fq 'artifact identity, digest, size or mirror mismatch' "$root/mismatch"
echo 'PASS protected and offline signing, continuity, source SHA, SDK package reproducibility, draft provenance and digest gates'
