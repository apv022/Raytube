#!/bin/bash
# Test publish-linux.sh with a stand-in gh: no network, no release.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
export GITHUB_REPOSITORY=apv022/Raytube LOG="$t/log" SHA=1234567890123456789012345678901234567890
mkdir -p "$t/bin" "$t/src/docs/releases" "$t/bundle"
export PATH="$t/bin:$PATH"
cat > "$t/bin/gh" <<'MOCK'
#!/bin/bash
case "$1 $2" in
  'api repos/apv022/Raytube/releases?per_page=100') printf '%b' "${RELEASES-v0.1.1\nv0.1.0\n}";;
  'api repos/apv022/Raytube/git/matching-refs/tags/v0.2.0') printf '%b' "${REFS-}";;
  'api repos/apv022/Raytube/attestations/sha256:'*) printf '%s' "${BUNDLE-{\}}";;
  'attestation verify')
    [[ "$*" == *"--source-digest $SHA --deny-self-hosted-runners --bundle raytube-linux.sigstore.json --cert-identity https://github.com/apv022/Raytube/.github/workflows/desktop-release.yml@refs/heads/master" ]] || exit 1
    [[ $3 != "${UNATTESTED-}" ]];;
  'release create') echo "$*" >> "$LOG";;
  'release view') echo "${COUNT-4}";;
  'release edit') echo "$*" >> "$LOG";;
  *) echo "unexpected gh $*" >&2; exit 1;;
esac
MOCK
chmod +x "$t/bin/gh"
echo notes > "$t/src/docs/releases/v0.2.0.md"
pack() { # VERSION-IN-APP VERSION-OF-BINARY [EXTRA-FILE]
  rm -rf "$t/bundle" "$t/dist"; mkdir "$t/bundle" "$t/dist"
  printf '{"id":"raytube","version":"%s","exec":"raytube"}\n' "$1" > "$t/bundle/app.json"
  printf '#!/bin/sh\necho '\''{"version":"%s"}'\''\n' "$2" > "$t/bundle/raytube"
  chmod +x "$t/bundle/raytube"; echo '<svg/>' > "$t/bundle/icon.svg"
  [ -z "${3-}" ] || echo x > "$t/bundle/$3"
  for a in amd64 arm64; do tar -czf "$t/dist/raytube-linux-$a.tar.gz" -C "$t/bundle" $(ls "$t/bundle"); done
  : > "$LOG"
}
run() { (cd "$t/src" && "$repo/scripts/publish-linux.sh" "$t/dist" "${1-0.2.0}" "$SHA") > "$t/out" 2>&1; }
refuse() { # NAME ENV...: must fail, and must not make anything public
  local name=$1; shift
  if (export "$@"; run "${V-0.2.0}"); then echo "published although: $name" >&2; exit 1; fi
  if grep -q 'draft=false' "$LOG"; then echo "went public although: $name" >&2; exit 1; fi
}
pack 0.2.0 0.2.0; run || { cat "$t/out" >&2; exit 1; }
grep -q -- "release create v0.2.0 raytube-linux-amd64.tar.gz raytube-linux-arm64.tar.gz SHA256SUMS raytube-linux.sigstore.json .*--target $SHA .*--draft" "$LOG"
tail -1 "$LOG" | grep -q -- 'release edit v0.2.0 .*--draft=false'
(cd "$t/dist" && sha256sum -c --quiet SHA256SUMS)
pack 0.2.0 0.2.0; refuse 'the release exists' 'RELEASES=v0.2.0\nv0.1.1\n'
pack 0.2.0 0.2.0; refuse 'the tag exists' 'REFS=refs/tags/v0.2.0\n'
pack 0.2.0 0.2.0; refuse 'a newer release is out' 'RELEASES=v0.10.0\n'
pack 0.2.0 0.2.0; refuse 'there is no attestation' BUNDLE=
pack 0.2.0 0.2.0; refuse 'arm64 is not attested' UNATTESTED=raytube-linux-arm64.tar.gz
pack 0.2.0 0.2.0; refuse 'the draft lost a file' COUNT=3
pack 0.1.0 0.2.0; refuse 'app.json names another version' A=1
pack 0.2.0 0.1.0; refuse 'the binary is another version' A=1
pack 0.2.0 0.2.0 extra; refuse 'an archive holds more files' A=1
pack 0.2.0 0.2.0; echo x > "$t/dist/more"; refuse 'the build has more files' A=1
pack 0.2.0 0.2.0; V=0.3.0 refuse 'there are no notes' A=1
echo 'publish checks: ok'
