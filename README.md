# Einfach Mail

A simple mail and calendar app for Linux. It works with Outlook.com, Microsoft 365 and Exchange Server.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/mail-dark.png">
  <img alt="The inbox with an open message" src="docs/images/mail-light.png">
</picture>

## Features

- **Mail:** folders, search, Focused inbox, flags, categories and attachment previews
- **Writing:** a clean editor with formatting, drafts, a signature and address suggestions
- **Calendar:** day, week and month views, repeating events and invitations
- **Address Book:** find people and write to them
- **Private:** scripts and remote images are blocked, and mail on your computer is encrypted
- **Native:** a real desktop app, not a web page in a window, in light and dark

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/compose-dark.png">
  <img alt="Writing a new message" src="docs/images/compose-light.png">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/calendar-dark.png">
  <img alt="The calendar in week view" src="docs/images/calendar-light.png">
</picture>

The pictures show sample data.

## Try it

There is no release yet. You need [Go](https://go.dev/dl/) and GTK 4.14 or later. WebKitGTK 6.0 is only needed to show messages as HTML.

```sh
git clone https://github.com/1fach/einfach-mail.git
cd einfach-mail
CGO_ENABLED=0 go run .
```

To look around with sample data and no account:

```sh
EINFACH_MAIL_UI_PREVIEW_SCENARIO=full-access EINFACH_MAIL_UI_PREVIEW_DESTINATION=mail CGO_ENABLED=0 go run .
```

Built in Go with [MyGo](https://github.com/egoist/mygo). See [Development](docs/development.md) for the code, tests and packages.
