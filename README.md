# Einfach Mail

Einfach Mail is a Rust desktop mail and calendar client with Microsoft 365 integration. The native UI uses GPUI Kit. Linux is the sole development and validation target for the current milestones; Windows and macOS support follow later. `main` contains read-only mail sync, encrypted offline browsing, safe native message rendering, and a cached Linux weekly calendar agenda. Calendar sync implements bounded recovery for expired delta cursors; live Graph reset behavior remains unverified. M4 adds mail and timed-appointment actions with recoverable confirmation. Microsoft 365 users can mark a message as junk or restore it with a Graph v1.0 folder move; the app sends no sender report or explicit filter-training instruction, and passive server-side learning remains unverified. On-premises Exchange users can use EWS `MarkAsJunk` at or above build `15.0.847.32`. It moves the message. Mark as junk adds its sender to the Blocked Senders List; Not junk removes it. Synthetic checks pass, but live Exchange behavior is unverified and the #498 host checklist remains open. Manual Linux accessibility review and live Microsoft 365 tenant verification remain open. See [project status](docs/project/status.md) and the [roadmap](docs/project/roadmap.md) for current review state.

The Microsoft 365 provider target is Exchange Online through Microsoft Graph. Milestone M7 adds a separate Linux path for mail from Exchange Server installed on premises through EWS. EWS message read state, the follow-up flag, message move, delete to Deleted Items, archive, and junk status are checked only against synthetic fixtures. EWS folder Create, Rename, and Move are also covered by synthetic fixtures. The folder Move command is available only when the authenticated Exchange build meets `15.0.847.32`. Live Exchange behavior remains unverified. EWS `SetJunkStatus` uses `MarkAsJunk`; Mark as junk adds the sender to the Blocked Senders List, and Not junk removes it. [ADR 0068](docs/decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md) allows more under one safety contract. See the [product brief](docs/product/brief.md), [Microsoft Graph research](docs/research/microsoft-graph.md), and [issue #257](https://github.com/1fach/einfach-mail/issues/257).

## Run the Linux desktop app

Install Rust stable with `rustfmt` and `clippy`. Einfach Mail's locked GPUI Kit dependency graph requires Rust 1.95 or newer; see the [MSRV evidence](docs/research/gpui-kit.md#minimum-rust-version). Install the Linux native build tools described in [development setup](docs/project/setup.md).

Set `EINFACH_MAIL_ENTRA_CLIENT_ID` to the public client ID from an Entra app registration to enable sign-in. Then start the app from the repository root:

```sh
export EINFACH_MAIL_ENTRA_CLIENT_ID='<public-app-client-guid>'
export EINFACH_MAIL_ENTRA_CALLBACK_PORT='<registered-loopback-port>'
cargo run --locked --package einfach-mail-desktop --bin einfach-mail
```

`Cargo.lock` pins GPUI Kit and its transitive dependencies. Keep it under version control and do not edit it by hand. When intentionally changing dependencies, update and review the lockfile before committing it. The native window opens to the account view. See [development setup](docs/project/setup.md) for sign-in requirements and limits on live testing.

## Check changes locally

Run the Linux project gate from the repository root before updating a branch:

```sh
bash scripts/check-linux-local.sh
```

The script runs the source-map and module-layout unit tests. It rejects `#[path]` attributes and `mod.rs` files under `apps/` and `crates/`.

It then checks dependency boundaries and bans, the Linux target graph, Rust 1.95 compilation, formatting, Clippy, documentation, RustSec, and workspace tests. It checks for pinned tools first and prints install commands when any are missing. It does not invoke `gh` or start GitHub Actions.

The GitHub workflow runs the module-layout checker before its dependency checks.

Run `python3 scripts/untangle-code-map.py` for a compact Rust source inventory and recent cross-component change map. Recent-change counts use current tracked paths and omit history under older paths after renames. Use `--declarations crates/application/src/calendar.rs` to print item declaration lines from one tracked Rust file.

Run `python3 -B -m unittest discover -s scripts/tests` to check the source-map inventory and Rust module-layout rules.

`cargo audit` uses its standard advisory database at `~/.cargo/advisory-db` and may fetch updates. For an offline audit, set `EINFACH_RUSTSEC_DB` to an existing advisory database path. The script passes `--no-fetch` when you set this variable, so refresh the database while online before relying on offline results. If Perl lacks `FindBin.pm`, the script reports when it uses system OpenSSL. Workspace tests skip ignored live Secret Service checks; see [development setup](docs/project/setup.md) to run them separately.

The repository defines build, dependency, and test gates in [its Linux workflow](.github/workflows/ci.yml), with RustSec in [a separate workflow](.github/workflows/rustsec-audit.yml).

## Project map

- `apps/desktop/` contains the GPUI application and native views.
- `crates/domain/` contains provider-independent account, folder, message, calendar occurrence, and sync values.
- `crates/application/` contains account, mail, and calendar workflows; cache/provider ports; cancellation ordering; and the application-owned email sanitizer.
- `crates/providers/microsoft-graph/` contains Linux OAuth, Graph profile, mail and calendar reads, explicit plain-text sends and replies, the v1.0 junk-status folder move, response mapping, and Secret Service refresh-token storage.
  Its tests exercise the production Graph adapter with synthetic HTTP fixtures; live Graph behavior and passive filter learning remain unverified.
- `crates/persistence/` owns the Linux XDG cache, SQLCipher schema and migrations, and atomic mail and calendar page commits.
- `docs/product/` contains product scope.
- `docs/architecture/` describes module ownership and data flow.
- `docs/decisions/` contains accepted and proposed architecture decisions plus the ADR template.
- `docs/project/` contains setup, workflow, roadmap, and current status.
- `docs/project/workflow.md` defines how issues, implementation, verification, and decisions are handled.
- `docs/research/` records source material and integration findings.
- `docs/research/microsoft-identity.md` records Microsoft Entra desktop sign-in and broker constraints.
- `docs/project/dependency-review.md` records dependency choices and their review evidence.
- `docs/research/gpui-kit.md` records the UI toolkit version, platform requirements, and optional email renderer limits.
- `.agents/skills/` contains pinned rust and GPUI Kit coding and design guidance; `skills-lock.json` records the upstream repository and content hashes.
- `AGENTS.md` is the required workflow and code guidance for contributors and coding agents.
- `depgraph-rules.toml` lists the allowed direct dependencies between workspace crates; CI checks it with `cargo-depgraph-check`.
- `deny.toml` blocks Wry and `gpui-webview` until the optional message-body renderer passes the security review in ADR 0007.
- `.github/` contains issue and pull request templates, Linux Rust CI, RustSec auditing, and Dependabot configuration.

## Current project state

Read [project status](docs/project/status.md) before planning work. Use the [roadmap](docs/project/roadmap.md) to choose the next milestone. Record lasting architecture choices as numbered ADRs, not as chat-only notes.
