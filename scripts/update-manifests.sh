#!/usr/bin/env bash
# Propagate wails.json's productVersion into the Homebrew / Scoop manifests.
#
# Called by scripts/bump-version.sh after the SSOT has moved, and runnable
# standalone (idempotent) to re-sync without a version change:
#
#   ./scripts/update-manifests.sh
#
# The sha256 fields are deliberately NOT touched: they are release-time facts
# that only exist once the release workflow has published the assets, and both
# Homebrew and Scoop hard-fail on a mismatch. They ship as __FILL_SHA256_*__
# placeholders and are filled in by hand after publishing.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

VERSION="$(grep -oE '"productVersion"[[:space:]]*:[[:space:]]*"[^"]+"' wails.json | head -1 | sed -E 's/.*"([^"]+)"$/\1/')"
if [[ -z "$VERSION" ]]; then
  echo "ERROR: could not read productVersion from wails.json" >&2
  exit 1
fi
echo "Syncing package manifests to $VERSION"

# Portable in-place edit, same technique (and same reason) as bump-version.sh:
# `sed -i` is not portable across BSD/GNU/toybox, so write to a temp file and
# rename. The quotes live on the replacement side — writing "\1$VERSION" would
# expand to e.g. "\11.7.9", which sed reads as back-reference 11.
update_file() {
  local file="$1" pattern="$2" replacement="$3"
  if [[ ! -f "$file" ]]; then
    echo "  WARN: $file not found, skipping" >&2
    return 0
  fi
  # mktemp creates 0600, so reset the mode on the replacement — otherwise every
  # run silently tightens the manifest's permissions. 0644 explicitly rather
  # than "copy the old mode via ls -l": manifest files are plain data, and
  # parsing `ls` output is not portable (toybox/busybox ls formats it
  # differently, which is the same trap that makes `sed -i` unusable here).
  local tmp
  tmp="$(mktemp "${file}.XXXXXX")"
  # `#` as the delimiter, not `|`: the asset-name rule below alternates
  # (`Cinder-|cinder-mcp-|cinder-capture-|cinder-server-`), and a `|` delimiter
  # ends the s command at the first alternation — sed then reports "parentheses
  # not balanced" and the file keeps the old version. No manifest contains `#`.
  if ! sed -E "s#$pattern#$replacement#" "$file" > "$tmp"; then
    echo "  ERROR: sed failed for $file" >&2
    rm -f "$tmp"
    return 1
  fi
  chmod 0644 "$tmp"
  mv "$tmp" "$file"
  echo "  updated $file"
}

# The manifests are discovered, not listed: every packaging/<project>/homebrew
# and packaging/<project>/scoop manifest takes part, so a new project joins
# without touching this script.
for cask in packaging/*/homebrew/Casks/*.rb \
            packaging/*/homebrew/Formula/*.rb; do
  [ -e "$cask" ] || continue
  # Ruby: `  version "1.7.9"`
  update_file "$cask" \
    '(version[[:space:]]+)"[^"]+"' \
    "\1\"$VERSION\""
done

for manifest in packaging/*/scoop/*.json; do
  [ -e "$manifest" ] || continue
  # JSON: the version is pinned in two places, and Scoop has no interpolation
  # in the top-level `url` — so both must move together or `scoop install`
  # silently resolves a 404.
  update_file "$manifest" \
    '("version"[[:space:]]*:[[:space:]]*)"[^"]+"' \
    "\1\"$VERSION\""
  update_file "$manifest" \
    '(releases/download/)v[0-9]+\.[0-9]+\.[0-9]+([+-][A-Za-z0-9.-]+)?' \
    "\1v$VERSION"
  # The asset name carries the version too (Cinder-<ver>-windows-amd64.zip),
  # and Scoop has no interpolation in the top-level url — so it is a THIRD
  # copy of the number that has to move with the other two. Missing it points
  # `scoop install` at an asset that no longer exists, which fails silently
  # until someone tries to install.
  #
  # Two steps, and the reason is the same \1-before-a-digit trap noted above:
  # a one-step `\1$VERSION` turns into `\12.33.0`, which sed reads as
  # back-reference 12. Park the number behind a token first, then fill it in.
  # Group 3 is the target suffix (-windows-amd64.zip) and must be re-emitted,
  # or the URL names an asset that does not exist.
  update_file "$manifest" \
    '((Cinder|cinder-mcp|cinder-capture|cinder-server)-)[0-9]+\.[0-9]+\.[0-9]+([+-][A-Za-z0-9.-]+)?' \
    '\1@VER@\3'
  update_file "$manifest" \
    '@VER@' \
    "$VERSION"
done

echo
echo "Done. Verify with:"
echo "  grep -rn '$VERSION' packaging/"
echo "  ruby -c packaging/cinder/homebrew/Casks/repotory.rb"
echo "  python3 -m json.tool packaging/cinder/scoop/repotory-mcp.json > /dev/null"
echo
echo "sha256 fields are filled automatically by release.yml (fill-sha256 job) after"
echo "each tag's release is published, or manually via:"
echo "  ./scripts/update-manifests.sh --fill-sha256 --from-api"

# --- sha256 filling -----------------------------------------------------------
#
# `--fill-sha256` replaces the __FILL_SHA256_*__ placeholders in packaging/ with
# the real digests of the published release. It only touches a manifest when
# the exact asset that manifest's URL points at has a digest available, so a
# partial release leaves the remaining placeholders in place instead of writing
# a digest that does not correspond to the download.
#
# Two digest sources:
#   --fill-sha256                reads assets/releases/v<version>/SHA256SUMS
#                                (offline path: build locally first, or use the
#                                file the release workflow already produced)
#   --fill-sha256 --from-api     reads the per-asset digest the GitHub Release
#                                API reports for the tag (recommended: matches
#                                what the release actually serves, no download;
#                                anonymous access, 60 req/h is ample for one run)
if [ "${1:-}" = "--fill-sha256" ]; then
  if [ "${2:-}" = "--from-api" ]; then
    SUMS="$ROOT/assets/releases/v$VERSION/SHA256SUMS.api"
    # GITHUB_TOKEN is optional but worth passing wherever the caller has one:
    # anonymous requests share the 60 req/hour budget of the source IP, and
    # GitHub's shared runner IPs exhaust it, at which point this answers 403
    # and the caller looks like it has a manifest problem rather than an auth
    # one. release.yml's release-audit job sets it for exactly that reason.
    #
    # The header lives in an array that is never EMPTY (the Accept header is
    # always there): `"${arr[@]}"` on an empty array is an unbound-variable
    # error under `set -u` in bash 3.2, which is what /usr/bin/env bash still
    # resolves to on macOS stock installs.
    API_HEADERS=(-H "Accept: application/vnd.github+json")
    if [ -n "${GITHUB_TOKEN:-}" ]; then
      API_HEADERS+=(-H "Authorization: Bearer ${GITHUB_TOKEN}")
      echo "Reading digests for v$VERSION from the GitHub Release API (authenticated)"
    else
      echo "Reading digests for v$VERSION from the GitHub Release API (anonymous)"
    fi
    mkdir -p "$(dirname "$SUMS")"
    curl -fsSL "${API_HEADERS[@]}" \
      "https://api.github.com/repos/sky-jiangcheng/cinder/releases/tags/v$VERSION" \
    | python3 -c "
import json, sys
rel = json.load(sys.stdin)
assets = rel.get('assets')
if assets is None:
    sys.exit('no release found (message: %s)' % rel.get('message', '?'))
for a in assets:
    name, digest = a.get('name', ''), a.get('digest', '')
    if name and digest.startswith('sha256:'):
        print('%s  assets/releases/v$VERSION/%s' % (digest[7:], name))
" > "$SUMS"
  else
    SUMS="$ROOT/assets/releases/v$VERSION/SHA256SUMS"
  fi
  if [ ! -f "$SUMS" ]; then
    echo "ERROR: $SUMS not found. Either fetch digests from the release API:" >&2
    echo "         ./scripts/update-manifests.sh --fill-sha256 --from-api" >&2
    echo "       or build the assets first:" >&2
    echo "         ./scripts/build-release-assets.sh" >&2
    exit 1
  fi

  sha_for() { awk -v want="$1" '$2 ~ ("(^|/)" want "$") { print $1 }' "$SUMS" | head -1; }

  # Replace the digest that belongs to a specific asset, wherever it currently
  # sits. Keying off the asset name in the URL rather than off the placeholder
  # string is deliberate: a manifest may already hold a digest from an earlier
  # build of the same version (a locally-compiled artifact, say) that differs
  # from what the release actually serves. Matching only __FILL_SHA256_*__ would
  # leave those stale values in place and every install would fail verification.
  #
  # All three manifest formats put the digest on the line after the one naming
  # the asset: Cask and Formula emit `url` then `sha256`, Scoop emits "url"
  # then "hash". So: find the asset's line, overwrite the digest on the next
  # non-blank line.
  # `fill` takes TWO names for the same asset, and the difference is the whole
  # point: `$2` is how the manifest SPELLS it (possibly with a version template
  # such as `Cinder-#{version}-darwin-arm64.dmg`), `$3` is the name the release
  # actually serves (`Cinder-2.33.0-darwin-arm64.dmg`). The first locates the
  # line to edit, the second looks up the digest. Passing the templated form to
  # both — which is what this did — silently matched nothing, left every
  # `__FILL_SHA256_*__` in place, and the v2.33.0 release went out with a tap
  # that could not install.
  fill() {
    local file="$1" asset="$2" served="${3:-$2}"
    local digest
    digest="$(sha_for "$served")"
    if [ -z "$digest" ]; then
      echo "  skip $file: $served not in SHA256SUMS (left untouched)"
      return 0
    fi
    if ! grep -qF "$asset" "$file"; then
      echo "  skip $file: no reference to $asset"
      return 0
    fi

    local tmp
    tmp="$(mktemp "${file}.XXXXXX")"
    trap 'rm -f "${tmp:-}"' RETURN
    awk -v asset="$asset" -v digest="$digest" '
      # Inside a block already matched for this asset, the digest is the next
      # non-blank line that mentions sha256.
      !inblk && index($0, asset) && /url/ { inblk = 1; print; next }
      inblk && /sha256/ {
        if (match($0, /"sha256:[^"]*"/))   sub(/"sha256:[^"]*"/, "\"sha256:" digest "\"")
        else if (match($0, /sha256 "[^"]*"/)) sub(/sha256 "[^"]*"/, "sha256 \"" digest "\"")
        inblk = 0; print; next
      }
      # Scoop accepts the digest with or without a "sha256:" prefix, and a
      # manifest edited by hand (or by an older revision of this script) may
      # carry the bare form. Match it too, or the substitution silently no-ops.
      inblk && /"hash"[[:space:]]*:/ {
        sub(/"hash"[[:space:]]*:[[:space:]]*"[^"]*"/, "\"hash\": \"sha256:" digest "\"")
        inblk = 0; print; next
      }
      inblk && NF == 0 { print; next }
      inblk { inblk = 0 }   # blank-tolerant, but do not run away on prose
      { print }
    ' "$file" > "$tmp"

    if cmp -s "$tmp" "$file"; then
      rm -f "$tmp"; trap - RETURN
      echo "  unchanged $file ($asset already current)"
      return 0
    fi
    chmod 0644 "$tmp"
    mv "$tmp" "$file"
    trap - RETURN
    echo "  set $file <- $served (${digest:0:12}…)"
  }

  echo "Filling sha256 from $SUMS"
  # The asset list is derived from the manifests: each one names its download
  # asset in the release URL, so a new project — or a new artifact in an
  # existing one — needs no change here. The URL is the only place an asset
  # name appears, and the digest always sits on the line below it.
  # The two versions of the asset name, one per line, tab separated. The
  # templates are the three the manifests actually use: Ruby's `#{version}`
  # (Cask, Formula), PowerShell's `$version` (Scoop's autoupdate block) and
  # `${version}` for whichever format reaches for braces.
  while IFS= read -r file; do
    while IFS=$'\t' read -r asset served; do
      [ -n "$asset" ] || continue
      fill "$file" "$asset" "$served"
    done < <(grep -hoE 'releases/download/[^/]+/[^"[:space:]]+' "$file" \
             | sed -E 's#^releases/download/[^/]+/##' \
             | awk -v ver="$VERSION" '
                { asset = $0
                  served = $0
                  gsub(/#\{version\}/, ver, served)
                  gsub(/\$\{version\}/, ver, served)
                  gsub(/\$version/, ver, served)
                  printf "%s\t%s\n", asset, served }
              ' | sort -u)
  done < <(find packaging -type f \( -name '*.rb' -o -name '*.json' \) | sort)

  echo
  echo "Any manifest still holding a __FILL_SHA256_*__ placeholder needs a"
  echo "release asset that was not published - fetch it from the release page."
  exit 0
fi
