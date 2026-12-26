# Changelog

## [0.3.0](https://github.com/1fach/einfach-mail/compare/v0.2.0...v0.3.0) (2026-12-26)


### Features

* **updates:** render release notes as Markdown ([06b5c35](https://github.com/1fach/einfach-mail/commit/06b5c354fb8dd7650b436ceb4e2e7118a9cd186f))
* **updates:** render release notes as Markdown ([20c48b8](https://github.com/1fach/einfach-mail/commit/20c48b8d15c1c3f31fd615635bad4659e808bffe))


### Bug Fixes

* **updates:** cap paragraph size and decide the notes path once per text ([8f7170c](https://github.com/1fach/einfach-mail/commit/8f7170c1f16a83d8c5d0ec2f5abf00140e1b5d86))
* **updates:** fall back to plain text for notes nested past four levels ([c95c125](https://github.com/1fach/einfach-mail/commit/c95c125eb1e4fc9aa4c680bda8fb01ff7ecb502d))
* **updates:** show notes that would freeze Markdown layout as plain text ([fd1bb87](https://github.com/1fach/einfach-mail/commit/fd1bb8744d9a5a9ffb966f2e15881461470fa9b0))

## [0.2.0](https://github.com/1fach/einfach-mail/compare/v0.1.0...v0.2.0) (2026-12-26)


### Features

* **calendar:** float the event editor inside the Calendar instead of over the window ([aef7580](https://github.com/1fach/einfach-mail/commit/aef7580e7950d8b8c7592219c7da2084cb914726)), refs [#784](https://github.com/1fach/einfach-mail/issues/784)
* **calendar:** keep the event editor across destinations as a floating panel ([9eb8590](https://github.com/1fach/einfach-mail/commit/9eb859041f2cdf0f32e80bb06437ee5898f96e27))
* **calendar:** keep the event editor while another destination shows ([3094d74](https://github.com/1fach/einfach-mail/commit/3094d7411e11394792b0310c021cdc10770e83cd)), refs [#784](https://github.com/1fach/einfach-mail/issues/784)
* **mail:** attach files to replies and forwards ([8a82796](https://github.com/1fach/einfach-mail/commit/8a82796d2087d206a3220fb70ad5f7d865ecfa0c)), refs [#795](https://github.com/1fach/einfach-mail/issues/795)
* **mail:** recover the open composer from the encrypted cache after logout or crash ([62e5ea5](https://github.com/1fach/einfach-mail/commit/62e5ea5b5ebcce13e0e9f4969306e95e96c44b85))
* **mail:** restore the message that was open at a logout or crash ([b72a0d5](https://github.com/1fach/einfach-mail/commit/b72a0d586ddc794cc406e1600e43474baf753cf9))
* **mail:** save drafts with attachments ([2beb07a](https://github.com/1fach/einfach-mail/commit/2beb07a2b9f74212385ea1d8dbb4f702a6b2d20b)), refs [#746](https://github.com/1fach/einfach-mail/issues/746)
* **mail:** save drafts with attachments and attach files to replies and forwards ([c73248d](https://github.com/1fach/einfach-mail/commit/c73248d90d24de8241373d36feda19568f49ac28))
* **store:** keep the message being written in the encrypted cache ([6fc9880](https://github.com/1fach/einfach-mail/commit/6fc98806bbe039d0bb335d52fb03cad7e088a15a))


### Bug Fixes

* **calendar:** clear a held first weekday on revert and hide the scrim from assistive technology ([728484b](https://github.com/1fach/einfach-mail/commit/728484bf4885152e3c73ab73a12deaeedb32a0f5)), refs [#784](https://github.com/1fach/einfach-mail/issues/784)
* **calendar:** keep the unsaved-input baseline from sharing the attendee list ([5a73605](https://github.com/1fach/einfach-mail/commit/5a7360586e6e78c588bf84799f074d4cacfad426)), refs [#784](https://github.com/1fach/einfach-mail/issues/784)
* **calendar:** stop saved or untouched events from warning as unsaved ([93100e3](https://github.com/1fach/einfach-mail/commit/93100e3ca84d6f6ebfdde2430114499e3ca69896)), refs [#784](https://github.com/1fach/einfach-mail/issues/784)
* **mail:** address non-blocking nits from PRs [#806](https://github.com/1fach/einfach-mail/issues/806), [#808](https://github.com/1fach/einfach-mail/issues/808), and [#809](https://github.com/1fach/einfach-mail/issues/809) ([e3f8a45](https://github.com/1fach/einfach-mail/commit/e3f8a4545d184f77b57e06717046ac7850516871))
* **mail:** confirm draft files by the size the server reports ([df5c776](https://github.com/1fach/einfach-mail/commit/df5c776d46865bacd11634ebb2aaea5138adcba4))
* **mail:** count landed files after a stopped save that removed one ([0c9b155](https://github.com/1fach/einfach-mail/commit/0c9b155569820c9ce08f93fb1174f3acff63ca72))
* **mail:** guard the composer recovery caption ([c49bc2f](https://github.com/1fach/einfach-mail/commit/c49bc2fdfc0fceb713a48fa792323dc30f5573c0))
* **mail:** say only what recovery does in the close and offer copy ([f3bff68](https://github.com/1fach/einfach-mail/commit/f3bff68f84659149fac23bf2ab7f146efed1e266))
* **workspace:** say what a quit keeps beside an unsaved event, and forget every hidden pane on sign-out ([a333f95](https://github.com/1fach/einfach-mail/commit/a333f95e3c4f1bf74be93cbdfa51f95e22155acf))

## [Unreleased]

## [0.1.0]

### Added

- Native Linux mail and calendar client for Microsoft 365 and Exchange Server.
- Encrypted local cache with a backup before each migration and a safe rollback if a migration fails.
- Signed in-app updates for Linux. Updates ask before restarting and diagnostics are redacted.
