# Development

Package ownership and protocol design are in [architecture.md](architecture.md) and [ews-design.md](ews-design.md). Releases are in [release-updates.md](release-updates.md).

## Architecture

```text
main (composition root)
  ├── internal/ui/{theme,components,settings,account,workspace,mail,calendar}
  ├── internal/providers/{runtime,router,msgraph,ews}
  ├── internal/persistence/{crypto,store,account,mail,calendar,settings}
  └── internal/application/{shared,account,mail,calendar}
        └── internal/domain/{shared,account,mail,calendar}
```

- `internal/domain`: pure Go standard library only.
- `internal/application`: domain workflows, reservations, recovery markers, and `bluemonday` HTML sanitization (no persistence, provider, or UI dependencies).
- `internal/persistence`: `ncruces/go-sqlite3` Adiantum-encrypted SQLite stores, OS Secret Service key storage (`mygo.Secrets`), lifecycle locking, and private `0700`/`0600` XDG settings stores.
- `internal/providers`: Microsoft Graph v1.0 OAuth PKCE client and Exchange EWS SOAP/Autodiscover/NTLMv2+EPA client behind `AccountProviderRouter`.
- `internal/ui`: Fluent-inspired native MyGo views and `ui.NewTester` suites.

## Running

The app needs GTK 4.14 or later. **Load HTML** on a message also needs WebKitGTK 6.0.

### Offline Preview Mode (No Account Required)

Run with synthetic `@example.test` mail and calendar fixtures:

```sh
EINFACH_MAIL_UI_PREVIEW_SCENARIO=full-access \
EINFACH_MAIL_UI_PREVIEW_DESTINATION=mail \
CGO_ENABLED=0 go run .
```

Supported preview environment variables:

- `EINFACH_MAIL_UI_PREVIEW_SCENARIO`: `standard`, `full-access`, `disconnected`, `exchange-form`, `mail-sync-recovery`
- `EINFACH_MAIL_UI_PREVIEW_DESTINATION`: `accounts`, `mail`, `calendar`, `settings`
- `EINFACH_MAIL_UI_PREVIEW_APPEARANCE`: `system`, `light`, `dark`
- `EINFACH_MAIL_UI_PREVIEW_NAV_SURFACE`: `opaque`, `translucent`
- `EINFACH_MAIL_UI_PREVIEW_WINDOW_SIZE`: `<width>x<height>` (e.g. `1280x800`)

### Production Mode

Microsoft 365 (work/school) and personal Microsoft account OAuth sign-in via Microsoft Graph works out of the box using the built-in public client (`1723f229-0817-4154-912b-f356a6f9b400`, loopback redirect `http://127.0.0.1:43123/callback`, `/common/` authority). Override the client ID or callback port with environment variables if needed:

```sh
EINFACH_MAIL_ENTRA_CLIENT_ID=<your-entra-client-uuid> \
EINFACH_MAIL_ENTRA_CALLBACK_PORT=<port> \
CGO_ENABLED=0 go run .
```

Exchange Server accounts can be configured from the **Accounts** view using HTTPS Autodiscover or a manual HTTPS endpoint without Entra configuration.

## Verification & Packaging

- **Local Linux gate** (pure-Go build/vet/tests, race detector tests, `go tool mygo vet`, import-boundary audit, formal TLA+ sync checks and models):

  ```sh
  bash scripts/check-linux-local.sh        # race tests and models only where the change matters
  bash scripts/check-linux-local.sh --all  # every stage in full, before a release
  ```

  The default run compares the working tree with the merge base of `HEAD` and `origin/main`. It runs race tests for the changed packages and their dependants. It runs the TLA+ models only when `formal/` or `scripts/check-everystate.sh` changed.

- **Headless tests and live Hyprland verification:**

  ```sh
  .agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh headless
  ```

  See [.agents/skills/verify-einfach-mail/SKILL.md](../.agents/skills/verify-einfach-mail/SKILL.md) for driving an isolated preview, capturing proof and teardown.

- **TLA+ formal models:** the specs live in `formal/`.

  ```sh
  scripts/check-cache-lifecycle.sh        # cache lifecycle, TLC
  scripts/check-everystate.sh --model all # cache, mail, calendar, account models
  ```

- **Linux desktop package build:**

  ```sh
  go tool mygo build
  ```

## Go conventions

These are the repo-specific Go standards. Generic style follows `gofmt` and the standard library docs.

- **Stdlib first, pure Go:** `CGO_ENABLED=0`, no `import "C"`. Wire dependencies with manual constructors. No DI frameworks, `testify` or `samber/*`.
- **Errors:** wrap with `%w`. Use sentinel or typed domain errors and inspect them with `errors.Is` or `errors.As`. Never swallow an error. UI messages and logs never carry provider details, tokens or PII.
- **Concurrency:** every goroutine has a clear exit through `ctx` or view close. No unbounded spawning. A view changes its state only in its `commit`, reached from background work through `postUI` or `c.Post`. Never mutate view fields from another goroutine.
- **Tests:** stdlib `testing` with hand-written fakes. Use table-driven subtests where they help. Parallel UI tests use `ui.NewTester` and call `ui.TakeTurn(t)` right after `t.Parallel()`. Keep `go test -race` clean. No `//go:build !race` tags, no wall-time assertions, no sleeps. Test data is synthetic and uses `@example.test` addresses.
- **Security and boundaries:** treat provider, cache, mail and calendar input as untrusted. Validate paths. Sanitize email HTML with `bluemonday` on render prep only and never persist it. Caches are Adiantum-encrypted SQLite with the key in `mygo.Secrets`. Respect the package dependency directions in [architecture.md](architecture.md).
