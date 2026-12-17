# packaging/

Homebrew and Scoop manifests for Cinder release artifacts.

## Layout

```
packaging/
  homebrew/            shared: the tap's own README and CI
  scoop/               shared: the bucket's own README and CI
  <project>/homebrew/  one project's casks and formulas
  <project>/scoop/     one project's scoop manifests
```

The tap (`sky-jiangcheng/homebrew-repo`) and the bucket
(`sky-jiangcheng/scoop-repo`) are **shared** by every project that has a
namespace here. A project joins by adding `packaging/<project>/homebrew/` and
`packaging/<project>/scoop/` — the scripts and the guards discover the
namespaces, so nothing has to be edited to register a new one.

Each namespace may also carry an `aliases.conf`: the deprecated tokens of that
project (the pre-rename `reponest` / `reponest-mcp` names), pointing at the
current manifests so a command saved before the rename keeps working — and
installs the current build instead of a fossil.

The release workflow (`.github/workflows/release.yml`) publishes these assets per
tag, and the manifests below point at them:

| Asset | Platform | Consumers |
|-------|----------|-----------|
| `Cinder-<version>-darwin-arm64.dmg` / `Cinder-<version>-darwin-amd64.dmg` | macOS desktop app | Homebrew Cask |
| `Cinder-<version>-linux-amd64.tar.gz` | Linux desktop app | manual |
| `Cinder-<version>-windows-amd64.zip` | Windows desktop app | Scoop |
| `cinder-mcp-<version>-darwin-arm64.tar.gz` / `cinder-mcp-<version>-darwin-amd64.tar.gz` | macOS MCP server | Homebrew Cask |
| `cinder-mcp-<version>-linux-amd64.tar.gz` | Linux MCP server | Homebrew Formula |
| `cinder-mcp-<version>-windows-amd64.zip` | Windows MCP server | Scoop |
| `cinder-capture-<version>-darwin-arm64.tar.gz` / `cinder-capture-<version>-darwin-amd64.tar.gz` | macOS capture CLI | Homebrew Cask |
| `cinder-capture-<version>-linux-amd64.tar.gz` | Linux capture CLI | Homebrew Formula |
| `cinder-capture-<version>-windows-amd64.zip` | Windows capture CLI | Scoop |
| `cinder-server-<version>-darwin-arm64.tar.gz` / `cinder-server-<version>-darwin-amd64.tar.gz` | macOS headless server + web UI | manual — the plugin needs it only for human-only writes (`MoveNote`, filing a workspace; see ADR-0063) |
| `cinder-server-<version>-linux-amd64.tar.gz` | Linux headless server + web UI | manual — the plugin needs it only for human-only writes (`MoveNote`, filing a workspace; see ADR-0063) |
| `cinder-server-<version>-windows-amd64.zip` | Windows headless server + web UI | manual — the plugin needs it only for human-only writes (`MoveNote`, filing a workspace; see ADR-0063) |

The desktop app is macOS/Windows/Linux, but only macOS has a real installer
artifact (`.dmg`); Linux ships a bare tarball and Windows a zip. The MCP server
is a pure Go / zero-CGO binary, so it installs cleanly everywhere via a Formula
or Cask `binary` stanza. The `cinder-server-*` bundles carry the binary plus its `web/` directory.
Neither plugin passes `--web-dist` when it starts one: since the card's deep link
became "ask in place", the panels never link into the web UI (ADR-0044, third
revision), and the only consumer of a service they start is the human-only
`MoveNote`. Pass the flag yourself if you want the knowledge UI in a browser.

## Version is never edited by hand

`wails.json` → `info.productVersion` is the single source of truth. After
`scripts/bump-version.sh` bumps it, run:

```bash
./scripts/update-manifests.sh
```

which stamps the new version into every manifest below. `scripts/bump-version.sh`
should call it automatically — see the note in that script.

## sha256 fields are automated

No release artifact exists for a given tag until the release workflow runs, so
the `sha256` fields ship as explicit `__FILL_SHA256_*__` placeholders. Homebrew
and Scoop both hard-fail on a mismatch, which is the behaviour we want: a
placeholder must never be mistaken for a verified hash.

The **fill-sha256 job in `.github/workflows/release.yml`** closes the loop
automatically: after the release is published it reads the per-asset digest the
GitHub Release API reports for the tag, writes
`assets/releases/v<ver>/SHA256SUMS`, runs `scripts/update-manifests.sh
--fill-sha256`, verifies that no placeholder survived **and that every digest
in packaging/ belongs to this release** (a stale digest from the previous
version fails the job), then commits the result back to master as
`chore(packaging): fill sha256 for v<ver>`.

That job cannot be trusted to have run just because the release succeeded — it
was silently **skipped** on v2.52.0 through v2.55.0 (0 steps, `create-release`
green), which left the tap and the bucket pinned to an older release's digests
and was repaired by hand twice. Two things now make that visible instead of
silent: both `fill-sha256` and `sync-packaging` opt out of GitHub's skip
cascade explicitly (`if: ${{ !cancelled() && … }}` — a bare tag check is not
enough), and a `release-audit` job checks out master afterwards, re-runs the
same fill with the same API, and **fails the run** if it would have changed
anything. A green release run therefore means "the manifests on master carry
this release", not merely "the artifacts were uploaded".

The same fill is available locally against an already-published release:

```bash
# digests straight from the release API (recommended; no download).
# Set GITHUB_TOKEN if you have one: anonymous reads share 60 req/hour per IP.
./scripts/update-manifests.sh --fill-sha256 --from-api

# or from a locally produced checksum file
./scripts/build-release-assets.sh
./scripts/update-manifests.sh --fill-sha256
```

The two paths write different cache files (`SHA256SUMS.api` vs `SHA256SUMS`),
so they never clobber each other. Digests must come from the **published
release**, not from a local build of the same version: a binary compiled on a
different host (or with different flags) is a different file, and a manifest
carrying its digest would reject every real download.

## Where these are published

| | Repository | User command |
|---|---|---|
| Homebrew | [sky-jiangcheng/homebrew-repo](https://github.com/sky-jiangcheng/homebrew-repo) | `brew tap sky-jiangcheng/homebrew-repo` |
| Scoop | [sky-jiangcheng/scoop-repo](https://github.com/sky-jiangcheng/scoop-repo) | `scoop bucket add repo https://github.com/sky-jiangcheng/scoop-repo` |

The tap keeps its own CI (`brew tap` → `brew install` → verify the installed
layout) so a broken manifest fails there rather than in a user's terminal. The
bucket validates each manifest's `hash` against the digest GitHub reports for
the release asset.

**This directory is the source of truth for both repositories, and the copy is
automated.** `scripts/sync-packaging.sh` pushes every namespace's manifests —
and the tap's and the bucket's own CI definitions, kept under
`packaging/homebrew/` and `packaging/scoop/` — to the two repositories;
`release.yml`'s `sync-packaging` job runs it after every release. Do not edit
the tap or the bucket by hand: the next release overwrites them.

That automation is recent. Until it existed, this paragraph claimed the copy
happened "on every release" and nothing did it — the tap served the pre-rename
RepoNest v1.8.0 manifests while the product shipped v2.14.0, so
`brew install --cask repotory` did not exist at all. Two defects were sitting
in these files the whole time, and only the tap's CI surfaced them once the
manifests actually reached it:

- the casks carried a `license "MIT"` stanza, which is a **Formula** method —
  `brew install --cask` rejects the whole definition;
- the Scoop alias manifests carried `#` comment lines, which JSON cannot parse.

`scripts/check-packaging-manifests.sh` guards both classes here, before
anything is pushed.

## Trying a manifest before publishing

```bash
# Ruby syntax only (no Homebrew needed)
ruby -c cinder/homebrew/Casks/repotory.rb

# JSON syntax only
python3 -m json.tool cinder/scoop/repotory-mcp.json > /dev/null
```

Both are safe to run in CI on every change.

## Cutting a release

```bash
# 1. Bump the version (SSOT is wails.json; this syncs package.json,
#    package-lock.json, version.go and every manifest below).
./scripts/bump-version.sh 1.8.0

# 2. Build what this host can build — the MCP server for all four targets.
#    The Wails desktop shell is skipped with a printed reason: it needs GTK on
#    Linux, Xcode on macOS and MSVC on Windows, so it comes from CI instead.
./scripts/build-release-assets.sh

# 3. sha256 is filled automatically: after CI publishes the release, the
#    fill-sha256 job commits `chore(packaging): fill sha256 for v1.8.0` to
#    master. To fill locally instead:
#      ./scripts/update-manifests.sh --fill-sha256 --from-api

# 4. Commit, tag, push. The tag is what makes release.yml run on the native
#    runners and produce the desktop artifacts.
git add -A && git commit -m "chore: release 1.8.0"
git tag -a v1.8.0 -m "Release v1.8.0"
git push github master --tags

# 5. After CI publishes the desktop artifacts, the fill-sha256 job closes the
#    loop automatically and release-audit proves it did (see "sha256 fields are
#    automated" above). Nothing to do by hand unless the run goes red - it
#    fails loudly on a missing asset, a stale digest, or a manifest that master
#    never picked up.
```

For v1.8.0 all eight digests are filled in and match what the release
actually serves. A manifest still holding `__FILL_SHA256_*__` is one Homebrew
and Scoop will refuse to install from — deliberate, since a missing digest
should fail loudly rather than silently install an unverified binary.

Digests must come from the **published release**, not from a local build of
the same version: a binary compiled on a different host (or with different
flags) is a different file, and a manifest carrying its digest would reject
every real download. Use the `digest` field the GitHub API returns for each
release asset, or download the assets and run `sha256sum` on them.

## Pruning old releases

`scripts/prune-releases.sh` removes historical releases and their assets
(~40 releases, >1 GB as of 1.8.0). It is dry-run by default, always keeps the
newest `--keep` releases, and leaves git tags alone unless `--delete-tags` is
passed. It needs `gh` and an authenticated session.

```bash
./scripts/prune-releases.sh --list              # inventory
./scripts/prune-releases.sh --keep 3            # show what would go
./scripts/prune-releases.sh --keep 3 --yes      # do it
```
