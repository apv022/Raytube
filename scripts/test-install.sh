#!/bin/sh
# Test the installer boundary without network, user files, or account credentials.
set -eu
repo=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
export HOME="$t/home" MOCK="$t"
mkdir -p "$HOME" "$t/bin" "$t/bundle"
export PATH="$t/bin:$PATH"
cat > "$t/bin/gh" <<'MOCK'
#!/bin/sh
case "$1 $2" in
  'auth status') exit 0;;
  'api repos/apv022/Raytube/commits/v0.1.0') printf '%s\n' 1234567890123456789012345678901234567890;;
  'release view') printf 'v0.1.0\n';;
  'attestation verify')
    [ "${3:-}" = --help ] && exit 0
    test "$4" = --bundle && test -s "$5" || exit 1
    test "$6" = --source-digest && test "$7" = 1234567890123456789012345678901234567890 || exit 1
    case "$*" in *'--cert-identity https://github.com/apv022/Raytube/.github/workflows/desktop-release.yml@refs/heads/master'*) ;; *) exit 1;; esac
    [ "${MOCK_ATTEST:-}" = pass ];;
  *) exit 1;;
esac
MOCK
cat > "$t/bin/curl" <<'MOCK'
#!/bin/sh
while [ "$#" -gt 0 ]; do
  if [ "$1" = --output ]; then cp "$MOCK/asset.tar.gz" "$2"; exit 0; fi
  shift
done
exit 1
MOCK
cat > "$t/bin/sol" <<'MOCK'
#!/bin/sh
case "$*" in
  'apps --json') printf '[]\n';;
  'apps') printf 'ID VERSION RUNNING UI\nraytube 0.1.0 true http://raytube.localhost/\n';;
  'app install '*)
    [ -x "$3/raytube" ] && [ -f "$3/app.json" ] && [ -f "$3/icon.svg" ] || exit 1
    printf '%s\n' registered >> "$MOCK/registrations";;
  *) exit 1;;
esac
MOCK
cat > "$t/bundle/raytube" <<'MOCK'
#!/bin/sh
printf '{"version":"0.1.0"}\n'
MOCK
printf '%s\n' '{}' > "$t/bundle/app.json"
printf '%s\n' '<svg/>' > "$t/bundle/icon.svg"
chmod +x "$t/bin/"* "$t/bundle/raytube"
tar -czf "$t/asset.tar.gz" -C "$t/bundle" raytube app.json icon.svg
if MOCK_ATTEST=fail sh "$repo/install.sh" >/dev/null 2>&1; then
  echo "installer accepted an unattested archive" >&2; exit 1
fi
test ! -e "$t/registrations"
test ! -e "$HOME/.local/bin/raytube"
MOCK_ATTEST=pass sh "$repo/install.sh"
MOCK_ATTEST=pass sh "$repo/install.sh"
test -x "$HOME/.local/bin/raytube"
test "$(wc -l < "$t/registrations" | tr -d ' ')" = 2
