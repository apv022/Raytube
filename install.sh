#!/bin/sh
# Download (but do not run) the release artifact before authenticating it.
# Bootstrap: curl -fsSLO https://raw.githubusercontent.com/apv022/Raytube/master/install.sh && sh install.sh
set -eu
umask 077
fail() { printf 'raytube install: %s\n' "$*" >&2; exit 1; }
for tool in curl gh tar install awk grep sort ffmpeg ffprobe; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is required"
done
gh attestation verify --help >/dev/null 2>&1 || fail 'a recent GitHub CLI with gh attestation verify is required'
gh auth status --hostname github.com >/dev/null 2>&1 || fail 'sign in to GitHub CLI first (gh auth login)'
sol=$(command -v sol || true)
if [ -z "$sol" ] && [ -x "$HOME/.local/bin/sol" ]; then sol=$HOME/.local/bin/sol; fi
[ -n "$sol" ] || fail 'install and start Sol first'
"$sol" apps --json >/dev/null || fail 'start Sol first, then rerun this installer'

case "$(uname -s)" in
  Linux) os=linux;;
  *) fail 'Linux required; media sandbox is Linux-only';;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64;;
  arm64|aarch64) arch=arm64;;
  *) fail 'unsupported processor';;
esac

repo=apv022/Raytube
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
tag=$(gh release view --repo "$repo" --json isDraft,isPrerelease,tagName --jq 'select(.isDraft == false and .isPrerelease == false).tagName')
printf '%s\n' "$tag" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' || fail 'no stable release found'
asset="$tmp/raytube-$os-$arch.tar.gz"
curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
  --output "$asset" "https://github.com/$repo/releases/download/$tag/${asset##*/}"
# Verify the signed bundle against GitHub's trust roots and this exact tag.
# Direct attestation storage may be unreachable even when releases are available.
commit=$(gh api "repos/$repo/commits/$tag" --jq .sha)
printf '%s\n' "$commit" | grep -Eq '^[0-9a-f]{40}$' || fail 'cannot resolve the release commit'
bundle="$tmp/raytube-linux.sigstore.json"
curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
  --output "$bundle" "https://github.com/$repo/releases/download/$tag/${bundle##*/}"
gh attestation verify "$asset" --bundle "$bundle" --source-digest "$commit" \
  --repo "$repo" --deny-self-hosted-runners \
  --cert-identity "https://github.com/$repo/.github/workflows/desktop-release.yml@refs/heads/master" \
  >/dev/null || fail 'release attestation did not match the official RayTube build'
[ "$(tar -tzf "$asset" | sort)" = "$(printf 'app.json\nicon.svg\nraytube\n')" ] || fail 'unexpected files in signed archive'
mkdir "$tmp/bundle"
tar -xzf "$asset" -C "$tmp/bundle"
for item in raytube app.json icon.svg; do
  [ -f "$tmp/bundle/$item" ] && [ ! -L "$tmp/bundle/$item" ] || fail 'invalid bundle'
done
[ -x "$tmp/bundle/raytube" ] || fail 'missing executable'
test "$("$tmp/bundle/raytube" version --json)" = "{\"version\":\"${tag#v}\"}" || fail 'binary version does not match its release tag'
"$sol" app install "$tmp/bundle"
# Sol's tabular listing is compatible with older releases; require active UI and version.
attempt=0
while ! "$sol" apps | awk -v v="${tag#v}" '$1=="raytube" && $2==v && $3=="true" && $4 ~ /^https?:\/\// {ok=1} END{exit !ok}'; do
  attempt=$((attempt+1))
  [ "$attempt" -lt 15 ] || fail 'Sol installed RayTube but did not report it running with a sidebar UI'
  sleep 1
done
mkdir -p "$HOME/.local/bin"
stage=$(mktemp "$HOME/.local/bin/.raytube.XXXXXX")
trap 'rm -rf "$tmp"; rm -f "$stage"' EXIT
install -m 0755 "$tmp/bundle/raytube" "$stage"
mv -f "$stage" "$HOME/.local/bin/raytube"
printf 'RayTube %s is installed and registered in Sol.\n' "$tag"
case ":${PATH:-}:" in
  *":$HOME/.local/bin:"*) printf 'Run raytube or open RayTube in the Sol sidebar.\n';;
  *) printf 'Open RayTube in the Sol sidebar. For raytube in your current terminal, run: export PATH="$HOME/.local/bin:$PATH"\n';;
esac
