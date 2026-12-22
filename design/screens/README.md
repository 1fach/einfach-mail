# Screens

All screens are 1440×900.

- `mail.elyx`: `mailWorkspace`, and `mailComposerOpen` with the composer over
  the dimmed workspace.
- `calendar.elyx`: `calendarWorkspace`, a work week with the details panel.
- `settings-accounts.elyx`: `settingsAccounts`, adding an Exchange Server
  account with the simplified #705 form.
- `overview.elyx`: the three workspaces side by side, linked by connections
  from the destination tabs.

The week grid and mini month in `calendar.elyx` were generated from a list of
events and dates, so edit them as data: an event's `top` is
`13 + (start hour − 8) × 72` px and its height is `duration × 72 − 3` px.
