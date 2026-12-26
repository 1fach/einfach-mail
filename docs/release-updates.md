# Linux update releases

## Publishing a draft

Releases are immutable, so assets cannot change after publishing. Wait for the upload job to finish before publishing the draft, so it includes both architectures. [GitHub immutable releases](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases)

## In-app update behavior

**Settings → Updates** shows the installed version. Eligible Linux installs check when the app opens if the last successful check was at least a day ago, and continue to check while the app runs. Automatic checks start enabled. The switch, the last successful check time, and skipped versions are saved in `einfach-mail/updates.json` in the XDG config directory. **Check for updates** also works with automatic checks off. Package-managed, development, and unconfigured builds hide the update controls. Offline preview omits the Updates section and uses no updater.

A new release opens the **Einfach Mail Update** window. Release notes render as Markdown. Headings, lists, emphasis and links show, HTML and images do not, and only `https` links open, in the browser. Notes show as plain text when a line has more than 500 bytes, when they hold more than 2500 backticks, brackets, ampersands and table bars, or when a block sits in more than 4 quotes and list items. MyGo lays a Markdown document out in the first frame and at each width, and such notes would freeze the window. **Remind me later** defers that release for the current process. **Skip this version** suppresses it and earlier versions during automatic checks across launches. A manual check can still show a deferred or skipped version.

**Install update** shows download progress and offers **Restart now** after installation. Restart reserves the shared account, mail, calendar, and local signature operations before asking MyGo to relaunch. Active operations block it. An unsaved mail composer, including a pop-out or a composer kept behind another pane, requires confirmation. A canceled relaunch releases the reservation. MyGo starts the replacement after its quit hooks, and the replacement waits for the old process to release its single-instance lock. MyGo's rollback notice appears once and can be dismissed.

## Owner setup

1. `mygo.json` already sets `updates.publicKey` and `updates.github` (`1fach/einfach-mail`), `"license": "Apache-2.0"` and `linux.formats` of `deb`, `rpm`, `pkgbuild` and `appimage`. Installed clients trust the public key. Keep the matching `mygo-update.key` outside the repository with an encrypted offline backup. `go tool mygo keygen` writes new keys to `$XDG_CONFIG_HOME/mygo/update-keys` or `~/.config/mygo/update-keys`.
2. In repository **Settings → Environments**, create `release`. Restrict deployments to selected tags matching `v*`, add required reviewers, and disable administrator bypass. Enable prevention of self-review when a separate reviewer is available. Restrict creation and updates of `v*` tags to release owners through a tag ruleset. Store the contents of `mygo-update.key` in the `MYGO_UPDATER_PRIVATE_KEY` secret scoped to the `release` environment. [GitHub environment protection rules](https://docs.github.com/en/actions/reference/workflows-and-actions/deployments-and-environments)
3. `.github/release.yml` groups the generated GitHub Release notes into Features, Bug Fixes, Maintenance and Other Changes by label. `.github/workflows/release.yml` creates the draft with `gh release create --generate-notes`.
4. `.github/workflows/release-please.yml` runs on pushes to `main` and manually. It uses `release-please-config.json` and `.release-please-manifest.json` to open a Release PR that updates `CHANGELOG.md` and the `version` in `mygo.json`. It sets `skip-github-release: true`, so it never creates tags or releases and cannot reach the `release` environment or `MYGO_UPDATER_PRIVATE_KEY`. Enable **Allow GitHub Actions to create and approve pull requests** in **Settings → Actions → General → Workflow permissions** so it can open the PR. Merging the Release PR does not start a release. Push the `v<version>` tag as described in the checklist.

## Release checklist

- Merge the Release PR from Release Please, or match the version in `mygo.json` to the version heading in `CHANGELOG.md` by hand. Run `scripts/check-linux-local.sh --all`.
- Tag the reviewed commit with `v<version>` and push the tag. The preflight job requires the tag to equal `v` plus the `mygo.json` version, then runs `go vet ./...` and `go test -count=1 ./...`. Approve the protected `release` job once after verifying the tag and commit. It builds both Linux targets sequentially and uploads one combined checksum file.
- Wait for that job to finish, then verify the draft has these assets. Match the manifest versions and release notes to the tagged source and verify the checksums for both archives.

  - `update-linux-amd64.json`
  - `update-linux-arm64.json`
  - `einfach-mail-<version>-linux-amd64.tar.gz`
  - `einfach-mail-<version>-linux-arm64.tar.gz`
  - `einfach-mail-<version>-linux-x86_64.AppImage`
  - `einfach-mail-<version>-linux-arm64.AppImage`
  - the `.deb` and `.rpm` packages for both architectures
  - `install.sh`
  - `SHA256SUMS`

- The public `/releases/latest/download/` feed does not serve draft assets. Download the draft assets with authorized GitHub access. In an isolated installation of an older build with the same updater public key, point a test-only `mygo.Updater.SetSource` at the downloaded files or serve them over a loopback HTTP feed. Return the target manifest from that source and resolve the artifact URLs it names to the downloaded copies. Run the signed upgrade and rollback against this installation.
- Publish the draft manually after reviewing the artifacts. For a prerelease, mark it as a prerelease before publishing. The Phase 1 adapter leaves MyGo's `SetPrereleases(false)` default in effect, so the standard feed skips prereleases.

On Linux, the updater treats executables under `/usr/` or `/opt/` as package-managed unless they run from an AppImage. These paths cover common package installs. Package ownership at other paths depends on how the app was installed.
