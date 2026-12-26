# Linux update releases

## Before enabling releases

- Implement migrated-cache rollback and synchronize the TLA+ models with the cache lifecycle changes.
- Address MyGo's internal install and rollback diagnostics before enabling the updater. The adapter redacts returned errors, but the pinned library can log local paths or URLs itself.
- Demonstrate a signed upgrade and rollback between two versions in isolated installations. Verify cache compatibility and rollback notice behavior there.
- Enable **immutable releases** in the GitHub repository settings before enabling the workflow. The release workflow verifies the setting through the GitHub repository API in preflight and again before upload. Both checks stop the job if immutability is disabled or cannot be verified. Immutability prevents uploads from changing a release if someone publishes it during the build. Wait for the upload to finish before publishing so the release includes both architectures. [GitHub immutable releases](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases)

## In-app update behavior

**Settings → Updates** shows the installed version. Eligible Linux installs check when the app opens if the last successful check was at least a day ago, and continue to check while the app runs. Automatic checks start enabled. The switch, the last successful check time, and skipped versions are saved in `einfach-mail/updates.json` in the XDG config directory. **Check for updates** also works with automatic checks off. Package-managed, development, and unconfigured builds hide the update controls. Offline preview omits the Updates section and uses no updater.

A new release opens the **Einfach Mail Update** window. Release notes are plain text. **Remind me later** defers that release for the current process. **Skip this version** suppresses it and earlier versions during automatic checks across launches. A manual check can still show a deferred or skipped version.

**Install update** shows download progress and offers **Restart now** after installation. Restart reserves the shared account, mail, calendar, and local signature operations before asking MyGo to relaunch. Active operations block it. An unsaved mail composer, including a pop-out or a composer kept behind another pane, requires confirmation. A canceled relaunch releases the reservation. MyGo starts the replacement after its quit hooks, and the replacement waits for the old process to release its single-instance lock. MyGo's rollback notice appears once and can be dismissed.

## Owner setup

1. Run `go tool mygo keygen` using the pinned MyGo tool. By default it writes the keys to `$XDG_CONFIG_HOME/mygo/update-keys` or `~/.config/mygo/update-keys`. Keep `mygo-update.key` outside the repository and make an encrypted offline backup. Installed clients trust the corresponding public key.
2. Add the public key from `mygo-update.pub` to `mygo.json` once the release blockers are closed.

   ```json
   {
     "updates": {
       "publicKey": "<contents of mygo-update.pub>",
       "github": "1fach/einfach-mail"
     }
   }
   ```

3. In repository **Settings → Environments**, create `release`. Restrict deployments to selected tags matching `v*`, add required reviewers, and disable administrator bypass. Enable prevention of self-review when a separate reviewer is available. Restrict creation and updates of `v*` tags to release owners through a tag ruleset. Store the contents of `mygo-update.key` in the `MYGO_UPDATER_PRIVATE_KEY` secret scoped to the `release` environment. [GitHub environment protection rules](https://docs.github.com/en/actions/reference/workflows-and-actions/deployments-and-environments)
4. Configure the repository Actions secret `RELEASE_IMMUTABILITY_TOKEN` with a fine-grained token scoped to this repository with **Administration: read**. GitHub requires that permission for the immutability check. [GitHub repository API](https://docs.github.com/en/rest/repos/repos#check-if-immutable-releases-are-enabled-for-a-repository)
5. For AppImage distribution, add `appimage` to `linux.formats` alongside the package formats you want to ship. Keep shipping signed AppImages for installed AppImage clients. [MyGo Linux distribution guide](https://github.com/egoist/mygo/blob/v1.0.0-beta.15/docs/distribution.md#appimage)

## Release checklist

- Match the version in `mygo.json` to the version heading in `CHANGELOG.md` and run `scripts/check-linux-local.sh --all`.
- Tag the reviewed commit with `v<version>` and push the tag. Approve the protected `release` job once after verifying the tag and commit. It builds both Linux targets sequentially and uploads one combined checksum file.
- Wait for that job to finish, then verify the draft has these assets. Match the manifest versions and release notes to the tagged source and verify the checksums for both archives.

  - `update-linux-amd64.json`
  - `update-linux-arm64.json`
  - `einfach-mail-<version>-linux-amd64.tar.gz`
  - `einfach-mail-<version>-linux-arm64.tar.gz`
  - `install.sh`
  - `SHA256SUMS`

- The public `/releases/latest/download/` feed does not serve draft assets. Download the draft assets with authorized GitHub access. In an isolated installation of an older build with the same updater public key, point a test-only `mygo.Updater.SetSource` at the downloaded files or serve them over a loopback HTTP feed. Return the target manifest from that source and resolve the artifact URLs it names to the downloaded copies. Run the signed upgrade and rollback against this installation.
- Publish the draft manually after reviewing the artifacts. For a prerelease, mark it as a prerelease before publishing. The Phase 1 adapter leaves MyGo's `SetPrereleases(false)` default in effect, so the standard feed skips prereleases.

On Linux, the updater treats executables under `/usr/` or `/opt/` as package-managed unless they run from an AppImage. These paths cover common package installs. Package ownership at other paths depends on how the app was installed.
