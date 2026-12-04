# Einfach Mail (Pure Go + MyGo Desktop Port)

Einfach Mail is a native Linux desktop mail and calendar client written in pure Go (`CGO_ENABLED=0`) using [`github.com/egoist/mygo`](https://github.com/egoist/mygo) (`package ui`). It supports Microsoft 365 via Microsoft Graph v1.0 and on-premises Exchange Server via clean-room Exchange Web Services (EWS), backed by an Adiantum-encrypted local SQLite cache (`ncruces/go-sqlite3`).

See [docs/port-architecture.md](docs/port-architecture.md), [docs/ews-design.md](docs/ews-design.md), and [docs/port-progress.md](docs/port-progress.md) for package ownership, protocol design, and port status.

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
- `internal/providers`: hardened Microsoft Graph v1.0 OAuth PKCE client and clean-room Exchange EWS SOAP/Autodiscover/NTLMv2+EPA client behind `AccountProviderRouter`.
- `internal/ui`: Fluent-inspired native MyGo views and `ui.NewTester` suites.

## Running on Linux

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

For Microsoft 365 OAuth sign-in, set a registered public client app ID and fixed loopback redirect port (`http://127.0.0.1:<port>/callback`):

```sh
EINFACH_MAIL_ENTRA_CLIENT_ID=<your-entra-client-uuid> \
EINFACH_MAIL_ENTRA_CALLBACK_PORT=<port> \
CGO_ENABLED=0 go run .
```

Exchange Server accounts can be configured from the **Accounts** view using HTTPS Autodiscover or a manual HTTPS endpoint without Entra configuration.

## Verification & Packaging

- **Full local Linux gate** (pure-Go build/vet/tests, race detector tests, `go tool mygo vet`, import-boundary audit, and formal TLA+ sync check):

  ```sh
  bash scripts/check-linux-local.sh
  ```

- **Headless & live Hyprland AT-SPI verification:**

  ```sh
  .agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh headless
  ```

  See [.agents/skills/verify-einfach-mail/SKILL.md](.agents/skills/verify-einfach-mail/SKILL.md) for isolated live AT-SPI capture and teardown workflows.

- **TLA+ cache lifecycle formal check:**

  ```sh
  .agents/skills/formal-verify-cache-lifecycle/scripts/check-cache-lifecycle.sh --all
  ```

- **Linux desktop package build:**

  ```sh
  go tool mygo build
  ```
